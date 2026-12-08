#!/usr/bin/env python3
"""Hydra RF (CC1101 + nRF24L01+) probe for the CardputerZero.

Read-only by default: identifies both radios without transmitting. With --rx,
puts the CC1101 into RX at 433.5 MHz and samples nRF24 RPD at 2412 MHz (still
receive-only). With --nrf-tx, performs an explicit minimal nRF24 TX test at
PA_MIN (-18 dBm) on channel 75 (2475 MHz) with antennas attached.

Wiring (docs/hydra-rf/README.md §3.2):
    SPI0  SCLK=GPIO11  MOSI=GPIO10  MISO=GPIO9   (shared, spidev + SPI_NO_CS)
    CC1101_CS   = GPIO14     nRF24_CS = GPIO22
    nRF24_CE    = GPIO23     CC1101_GDO0 = GPIO7
    rail enable = PYG13_HAT_EN, exposed as the `ext_5v_out` LED

The single most important detail: every transaction must assert the chip select,
shift the header plus its bytes, and then *deassert* it. Both radios only finish
an access when CSn rises.

Requires root, python3-spidev, and pinctrl.

    sudo ./probe.py            # identify both radios (no TX)
    sudo ./probe.py --rx       # also enter RX on both radios (still no TX)
    sudo ./probe.py --tx       # minimal low-power TX test on both radios
    sudo ./probe.py --nrf-tx   # transmit two 16 B nRF24 test frames at PA_MIN ch 75
    sudo ./probe.py --cc1101-tx # transmit one 16 B CC1101 frame at -30 dBm 433.5 MHz
"""

import argparse
import fcntl
import os
import struct
import subprocess
import sys
import time

SPI_DEV = "/dev/spidev0.1"
SPI_IOC_WR_MODE = 0x40016B01
SPI_NO_CS = 0x40

HAT_EN_LED = "/sys/class/leds/ext_5v_out/brightness"
HAT_MUX_LED = "/sys/class/leds/ext_usb_gpio_fun/brightness"
GPIO_BASE = 512            # bcm2835 sysfs GPIO base on this board
CC1101_CS = 14
NRF24_CS = 22
NRF24_CE = 23
GDO0 = 7

# Pins that must never be reconfigured: I2C1 SDA/SCL carries the keyboard, RTC,
# fuel gauge, codec and the expander that gates the HAT rail.
DO_NOT_TOUCH = {2, 3}

CC1101_DEFAULTS = {
    0x00: 0x29, 0x01: 0x2E, 0x02: 0x3F, 0x03: 0x07, 0x04: 0xD3, 0x05: 0x91,
    0x06: 0xFF, 0x07: 0x04, 0x08: 0x45, 0x09: 0x00, 0x0A: 0x00, 0x0B: 0x0F,
    0x0C: 0x00, 0x0D: 0x1E, 0x0E: 0xC4, 0x0F: 0xEC,
    0x10: 0x8C, 0x11: 0x22, 0x12: 0x02, 0x13: 0x22, 0x14: 0xF8, 0x15: 0x47,
}

MARCSTATE = {
    0x00: "SLEEP", 0x01: "IDLE", 0x02: "XOFF", 0x05: "MANCAL", 0x06: "VCOON",
    0x0D: "RX", 0x0E: "RX_END", 0x13: "TX", 0x14: "TX_END", 0x16: "TXFIFO_UNDERFLOW",
}


def log(msg):
    print(f"[hydra-rf] {msg}")


def rail(on):
    if not os.path.exists(HAT_EN_LED):
        sys.exit(f"missing {HAT_EN_LED}: is this a CardputerZero with the "
                 "m5stack dtoverlays applied?")
    with open(HAT_EN_LED, "w") as fh:
        fh.write("255" if on else "0")
    time.sleep(0.6 if on else 0.3)


class Line:
    """A GPIO driven through sysfs, so it can be toggled per transaction."""

    def __init__(self, pin):
        self.pin = pin
        self.sysfs = GPIO_BASE + pin
        self.path = f"/sys/class/gpio/gpio{self.sysfs}"
        if not os.path.isdir(self.path):
            with open("/sys/class/gpio/export", "w") as fh:
                fh.write(str(GPIO_BASE + pin))
            time.sleep(0.1)
        with open(f"{self.path}/direction", "w") as fh:
            fh.write("out")
        self.fh = open(f"{self.path}/value", "w")
        self.set(True)          # chip selects are active low

    def set(self, level):
        self.fh.write("1" if level else "0")
        self.fh.flush()
        time.sleep(0.0002)

    def release(self):
        # leave the pin as a plain input, then drop the sysfs export
        self.fh.close()
        subprocess.run(["pinctrl", "set", str(self.pin), "ip"],
                       check=False, capture_output=True)
        try:
            with open("/sys/class/gpio/unexport", "w") as fh:
                fh.write(str(self.sysfs))
        except OSError:
            pass


def open_spi(hz=100_000, mode=0):
    import spidev
    bus, cs = SPI_DEV.replace("/dev/spidev", "").split(".")
    spi = spidev.SpiDev()
    spi.open(int(bus), int(cs))
    # SPI_NO_CS: the kernel must not touch the hardware CE1, which on this
    # module is CC1101_GDO0. The real chip selects are driven by hand.
    fcntl.ioctl(spi.fileno(), SPI_IOC_WR_MODE, struct.pack("B", SPI_NO_CS | mode))
    spi.max_speed_hz = hz
    return spi


def xfer(spi, line, payload):
    line.set(False)                 # assert CSn
    try:
        return spi.xfer2(payload)
    finally:
        line.set(True)              # deassert CSn -> ends the access


def identify_cc1101(spi, cs):
    def rd(addr, burst=False):
        return xfer(spi, cs, [(0xC0 if burst else 0x80) | addr, 0x00])[1]

    part = rd(0x30, burst=True)
    ver = rd(0x31, burst=True)
    log(f"CC1101  PARTNUM=0x{part:02X} VERSION=0x{ver:02X}  "
        f"({'identified' if ver == 0x14 else 'NOT a CC1101'})")
    mismatched = []
    for addr, expect in CC1101_DEFAULTS.items():
        got = rd(addr)
        if got != expect:
            mismatched.append((addr, got, expect))
    if mismatched:
        log(f"  {len(mismatched)} register(s) differ from the factory defaults "
            "(expected if a driver already configured the chip):")
        for addr, got, expect in mismatched:
            log(f"    0x{addr:02X}: 0x{got:02X} (default 0x{expect:02X})")
    else:
        log("  config registers match the CC1101 factory defaults")
    return ver == 0x14


def identify_nrf24(spi, cs):
    # CE is held low and PWR_UP is never set, so the radio cannot transmit.
    def rd(cmd):
        return xfer(spi, cs, [cmd, 0x00])[1]

    addr = xfer(spi, cs, [0x0A] + [0x00] * 5)[1:]
    expect = [(0x00, "CONFIG", 0x08), (0x01, "EN_AA", 0x3F), (0x05, "RF_CH", 0x02),
              (0x07, "STATUS", 0x0E)]
    ok = True
    log(f"nRF24   RX_ADDR_P0={''.join('%02X' % b for b in addr)}  "
        f"({'identified' if list(addr) == [0xE7] * 5 else 'NOT an nRF24L01+'})")
    for cmd, name, want in expect:
        got = rd(cmd)
        ok &= got == want
        note = "" if got == want else f"  (default 0x{want:02X})"
        log(f"  {name:<8} = 0x{got:02X}{note}")
    return list(addr) == [0xE7] * 5


def nrf24_rx(spi, cs, ce):
    """Enter RX at 2412 MHz (ch 12) and sample RPD with CE low vs high."""
    def rd(reg):
        return xfer(spi, cs, [reg, 0x00])[1]

    def wr(reg, val):
        return xfer(spi, cs, [0x20 | reg, val])[0]

    wr(0x05, 12)       # RF_CH = 12 (2412 MHz)
    wr(0x06, 0x0F)     # 2 Mbps, 0 dBm, LNA_HCURR=1
    wr(0x00, 0x0F)     # PWR_UP=1, CRCO=1, PRIM_RX=1
    time.sleep(0.005)

    def sample(n=100):
        hits = 0
        for _ in range(n):
            if rd(0x09) & 1:
                hits += 1
            time.sleep(0.0005)
        return hits

    ce.set(False)
    low_hits = sample()
    ce.set(True)
    time.sleep(0.002)
    high_hits = sample()
    ce.set(False)
    wr(0x00, 0x08)     # PWR_UP=0
    log(f"  nRF24 RX ch12 RPD: CE=0 {low_hits}/100, CE=1 {high_hits}/100")
    return True


def nrf24_tx(spi, cs, ce):
    """Transmit two minimal 16-byte test frames at PA_MIN (-18 dBm) on ch 75."""
    def rd(reg):
        return xfer(spi, cs, [reg, 0x00])[1]

    def wr(reg, val):
        return xfer(spi, cs, [0x20 | reg, val])[0]

    def run_case(label, en_aa, retr, rf_setup):
        ce.set(False)
        wr(0x00, 0x08)                         # power down
        time.sleep(0.002)
        xfer(spi, cs, [0xE1])                  # FLUSH_TX
        wr(0x07, 0x70)                         # clear RX_DR, TX_DS, MAX_RT
        wr(0x01, en_aa)
        wr(0x02, 0x3F)                         # EN_RXADDR
        wr(0x03, 0x03)                         # 5-byte address width
        wr(0x04, retr)
        wr(0x05, 75)                           # ch 75 = 2475 MHz
        wr(0x06, rf_setup)
        wr(0x00, 0x0E)                         # PWR_UP=1, CRCO=1, PRIM_RX=0 (PTX)
        time.sleep(0.005)                      # >= 1.5 ms Tpd2stby
        xfer(spi, cs, [0xA0] + [0xA5] * 16)    # W_TX_PAYLOAD
        fifo_pre = rd(0x17)
        ce.set(True)
        time.sleep(0.005)
        ce.set(False)
        time.sleep(0.001)
        st = rd(0x07)
        fifo_post = rd(0x17)
        obs = rd(0x08)
        log(f"  {label}: FIFO 0x{fifo_pre:02X}->0x{fifo_post:02X} "
            f"STATUS=0x{st:02X} OBSERVE_TX=0x{obs:02X}")
        return st, fifo_post, obs

    # 1) No-ACK TX at 1 Mbps, PA_MIN: expect TX_DS (0x20) and TX_EMPTY (0x11)
    st1, fifo1, _ = run_case("no-ack 1Mbps PA_MIN", 0x00, 0x00, 0x00)
    ok_noack = (st1 & 0x20) != 0 and (fifo1 & 0x10) != 0

    # 2) Auto-ACK TX at 2 Mbps, PA_MIN (no peer): expect MAX_RT (0x10) + ARC/PLOS
    st2, _, obs2 = run_case("auto-ack 2Mbps PA_MIN", 0x3F, 0x03, 0x08)
    ok_ack = (st2 & 0x10) != 0 and obs2 != 0

    # Clean up and restore power-down defaults
    ce.set(False)
    wr(0x07, 0x70)
    xfer(spi, cs, [0xE1])
    wr(0x01, 0x3F)
    wr(0x04, 0x03)
    wr(0x05, 0x02)
    wr(0x06, 0x0F)
    wr(0x00, 0x08)
    return ok_noack and ok_ack


def cc1101_rx(spi, cs):
    """Enter RX at 433.5 MHz and report the noise floor. No TX strobe."""
    def wr(addr, val):
        xfer(spi, cs, [addr & 0x3F, val])

    def rd(addr, burst=False):
        return xfer(spi, cs, [(0xC0 if burst else 0x80) | addr, 0x00])[1]

    xfer(spi, cs, [0x30])                  # SRES
    time.sleep(0.01)
    for addr, val in ((0x0D, 0x10), (0x0E, 0xAC), (0x0F, 0x4F)):   # 433.5 MHz
        wr(addr, val)
    wr(0x0B, 0x06)                         # FSCTRL1: ~152 kHz IF
    xfer(spi, cs, [0x34])                  # SRX
    time.sleep(0.05)

    state = rd(0x35, burst=True) & 0x1F
    log(f"  MARCSTATE = 0x{state:02X} ({MARCSTATE.get(state, 'other')})")
    samples = []
    for _ in range(8):
        v = rd(0x34, burst=True)
        d = v - 256 if v >= 128 else v
        samples.append(d / 2.0 - 74.0)
        time.sleep(0.02)
    log("  RSSI: " + " ".join(f"{s:.1f} dBm" for s in samples))
    xfer(spi, cs, [0x36])                  # SIDLE
    xfer(spi, cs, [0x30])                  # SRES: leave the chip at defaults
    return state == 0x0D


def cc1101_tx(spi, cs):
    """Transmit one minimal 16-byte packet at ~-30 dBm on 433.500 MHz."""
    def wr(addr, val):
        xfer(spi, cs, [addr & 0x3F, val])

    def rd(addr, burst=False):
        return xfer(spi, cs, [(0xC0 if burst else 0x80) | addr, 0x00])[1]

    xfer(spi, cs, [0x30])                  # SRES
    time.sleep(0.01)
    for addr, val in ((0x0D, 0x10), (0x0E, 0xAC), (0x0F, 0x4F)):   # 433.500 MHz
        wr(addr, val)
    wr(0x06, 16)                           # PKTLEN = 16
    wr(0x08, 0x04)                         # PKTCTRL0: fixed length + CRC
    wr(0x22, 0x10)                         # FREND0: PA_POWER index 0
    xfer(spi, cs, [0x3E, 0x03])            # PATABLE[0] = 0x03 (~ -30 dBm)
    xfer(spi, cs, [0x7F] + [0xA5] * 16)    # burst write TX FIFO
    pre_bytes = rd(0x3A, burst=True) & 0x7F
    xfer(spi, cs, [0x35])                  # STX
    time.sleep(0.04)
    state = rd(0x35, burst=True) & 0x1F
    post_bytes = rd(0x3A, burst=True) & 0x7F
    log(f"  CC1101 TX 433.5MHz (-30 dBm): TXBYTES {pre_bytes}->{post_bytes} "
        f"MARCSTATE=0x{state:02X} ({MARCSTATE.get(state, 'other')})")
    xfer(spi, cs, [0x36])                  # SIDLE
    xfer(spi, cs, [0x3B])                  # SFTX
    xfer(spi, cs, [0x30])                  # SRES
    return pre_bytes == 16 and post_bytes == 0


def main():
    ap = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--rx", action="store_true",
                    help="enter RX and read noise floor / RPD (still no transmit)")
    ap.add_argument("--tx", action="store_true",
                    help="run both minimal low-power TX checks (antennas required)")
    ap.add_argument("--nrf-tx", action="store_true",
                    help="transmit two 16 B nRF24 test frames at PA_MIN on ch 75")
    ap.add_argument("--cc1101-tx", action="store_true",
                    help="transmit one 16 B CC1101 frame at ~-30 dBm on 433.5 MHz")
    ap.add_argument("--hz", type=int, default=100_000,
                    help="SPI clock for the CC1101 (default 100 kHz)")
    args = ap.parse_args()
    if args.tx:
        args.nrf_tx = True
        args.cc1101_tx = True

    if os.geteuid() != 0:
        sys.exit("run as root (sudo)")

    for pin in (CC1101_CS, NRF24_CS, NRF24_CE):
        if pin in DO_NOT_TOUCH:
            sys.exit(f"refusing to drive GPIO{pin}: it is an I2C line")

    if os.path.exists(HAT_MUX_LED):
        with open(HAT_MUX_LED) as fh:
            if fh.read().strip() != "0":
                sys.exit("refusing to drive GPIO23: ext_usb_gpio_fun selects USB (expected 0)")

    log("enabling the HAT rail (PYG13_HAT_EN)")
    rail(True)
    # Release GPIO7 from spi0 CS1 so CC1101 GDO0 is not driven from the host.
    subprocess.run(["pinctrl", "set", str(GDO0), "ip", "pn"],
                   check=False, capture_output=True)

    ce = Line(NRF24_CE)
    ce.set(False)                          # CE low: nRF24 stays in power-down
    cc = Line(CC1101_CS)
    nrf = Line(NRF24_CS)

    ok = False
    tx_attempted = False
    spi = open_spi(args.hz)
    try:
        log("reading the CC1101")
        cc_ok = identify_cc1101(spi, cc)
        ok = cc_ok
        if args.rx and cc_ok:
            log("entering RX at 433.5 MHz (receive only)")
            ok = cc1101_rx(spi, cc) and ok
        if args.cc1101_tx and cc_ok:
            tx_attempted = True
            log("testing CC1101 TX at ~-30 dBm on 433.500 MHz")
            ok = cc1101_tx(spi, cc) and ok
    finally:
        spi.close()

    my_spi = open_spi(1_000_000)
    try:
        log("reading the nRF24L01+")
        nrf_ok = identify_nrf24(my_spi, nrf)
        ok = nrf_ok and ok
        if args.rx and nrf_ok:
            log("entering nRF24 RX at 2412 MHz (receive only)")
            nrf24_rx(my_spi, nrf, ce)
        if args.nrf_tx and nrf_ok:
            tx_attempted = True
            log("testing nRF24 TX at PA_MIN (-18 dBm) on ch 75 (2475 MHz)")
            ok = nrf24_tx(my_spi, nrf, ce) and ok
    finally:
        my_spi.close()

    cc.release()
    nrf.release()
    ce.release()
    rail(False)

    print()
    if ok:
        if tx_attempted:
            log("both radios respond; requested TX state-machine check(s) passed")
        else:
            log("both radios respond; no transmission was performed")
        return 0
    log("one or more checks failed")
    return 1


if __name__ == "__main__":
    sys.exit(main())
