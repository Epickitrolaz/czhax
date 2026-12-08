#!/usr/bin/env python3
"""Hydra RF (CC1101 + nRF24L01+) probe for the CardputerZero.

Read-only. Identifies both radios, then (optionally) puts the CC1101 into RX and
reports its state and noise floor. Nothing is ever transmitted: no STX/STX
strobe is issued and the nRF24 is only read, with PWR_UP left at 0 and CE low.

Wiring (docs/hydra-rf/README.md §3.2):
    SPI0  SCLK=GPIO11  MOSI=GPIO10  MISO=GPIO9   (shared, spidev + SPI_NO_CS)
    CC1101_CS   = GPIO14     nRF24_CS = GPIO22
    nRF24_CE    = GPIO23     CC1101_GDO0 = GPIO7
    rail enable = PYG13_HAT_EN, exposed as the `ext_5v_out` LED

The single most important detail: every transaction must assert the chip select,
shift the header plus its bytes, and then *deassert* it. Both radios only finish
an access when CSn rises.

Requires root, python3-spidev and gpiod (`gpioset`).

    sudo ./probe.py            # identify both radios
    sudo ./probe.py --rx       # additionally enter RX and read RSSI (no TX)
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


def cc1101_rx(spi, cs):
    """Enter RX at 433.5 MHz and report the noise floor. No TX strobe."""
    def wr(addr, val):
        xfer(spi, cs, [addr & 0x3F, val])

    def rd(addr, burst=False):
        return xfer(spi, cs, [(0xC0 if burst else 0x80) | addr, 0x00])[1]

    xfer(spi, cs, [0x30])                  # SRES
    time.sleep(0.01)
    for addr, val in ((0x0D, 0x04), (0x0E, 0x44), (0x0F, 0xCC)):   # 433.5 MHz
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


def main():
    ap = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--rx", action="store_true",
                    help="enter RX and read the noise floor (still no transmit)")
    ap.add_argument("--hz", type=int, default=100_000,
                    help="SPI clock for the CC1101 (default 100 kHz)")
    args = ap.parse_args()

    if os.geteuid() != 0:
        sys.exit("run as root (sudo)")

    for pin in (CC1101_CS, NRF24_CS):
        if pin in DO_NOT_TOUCH:
            sys.exit(f"refusing to drive GPIO{pin}: it is an I2C line")

    log("enabling the HAT rail (PYG13_HAT_EN)")
    rail(True)

    ce = Line(NRF24_CE)
    ce.set(False)                          # CE low: nRF24 stays in power-down
    cc = Line(CC1101_CS)
    nrf = Line(NRF24_CS)

    ok = False
    spi = open_spi(args.hz)
    try:
        log("reading the CC1101")
        ok = identify_cc1101(spi, cc)
        if args.rx and ok:
            log("entering RX at 433.5 MHz (receive only)")
            cc1101_rx(spi, cc)
    finally:
        spi.close()

    my_spi = open_spi(1_000_000)
    try:
        log("reading the nRF24L01+")
        ok = identify_nrf24(my_spi, nrf) and ok
    finally:
        my_spi.close()

    cc.release()
    nrf.release()
    ce.release()
    rail(False)

    print()
    if ok:
        log("both radios respond; no transmission was performed")
        return 0
    log("one or more radios did not identify")
    return 1


if __name__ == "__main__":
    sys.exit(main())
