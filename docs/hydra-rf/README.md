# Hydra RF cap (CC1101 + nRF24L01+) on the CardputerZero

Bench record for the PINGEQUA *Hydra RF* dual-radio cap on the CardputerZero
(CM0, Raspberry Pi OS, kernel `6.18.60+rpt-rpi-v8`).

Everything under **Measured** was executed on that unit. Everything under
**Derived** comes from the two vendor schematics (M5Stack Cardputer-Adv P3,
M5Stack CardputerZero C154 JP3) and the module's published pin map.

State of play: **both radios are identified and the CC1101 is verified in RX.**
No transmission has been performed — the module is on the bench without
antennas, so every measurement below is read-only or receive-only. See
[§7](#7-status) for what remains.

---

## 1. What the board is

| | |
| --- | --- |
| Product | PINGEQUA **Hydra RF** (424 / 824 / 924 SKUs; the 424 is the "Cap") |
| Radios | TI **CC1101** sub-GHz transceiver + Nordic **nRF24L01+** with PA/LNA |
| Bands | one Sub-GHz band per SKU: 424 = 433 MHz, 824 = 868 MHz, 924 = 915 MHz; nRF24 is 2.4 GHz on all three |
| Host interface | the M5Stack **Cap-Bus**: 2×7, 2.54 mm, SPI + 4 control GPIOs + 5 V |
| Power | ME6211 low-noise LDO, 100 µF tantalum bank behind it |
| Notable design | "hardware mutual exclusion" between the two radios — no jumper, no manual switch |
| Firmware target | Bruce (`brucepins.conf`); nothing exists for Linux |

The SKU is not software-detectable: the Sub-GHz matching network and antenna are
per-band, so a 424 can never become a 924. Identify the board by the silkscreen
before touching the CC1101 frequency registers.

### Control lines (as published for the Cardputer ADV)

```
CC1101_CS   = G13      CC1101_GDO0 = G5
NRF24_CS    = G6       NRF24_CE    = G4
SPI         = G40 (SCK) / G14 (MOSI) / G39 (MISO)
```

Those are ESP32-S3 GPIO numbers on the ADV. They are **positions on the
Cap-Bus**, not numbers that mean anything on the Zero — see §3.

---

## 2. Hardware design notes

- **CC1101**: 300–348 / 387–464 / 779–928 MHz, up to **+10 dBm**, 2-FSK, 4-FSK,
  GFSK, MSK, ASK, OOK, 64-byte TX and RX FIFOs, 26 MHz reference crystal.
  Programmable output power in ~1 dB steps through `PATABLE`.
- **nRF24L01+**: 2.400–2.525 GHz in 1 MHz channels, GFSK, Enhanced ShockBurst,
  up to **+20 dBm** with the PA. Lowest setting is **−18 dBm** (`PA_MIN`).
- **Mutual exclusion**: one radio is electrically isolated while the other is
  addressed. It is driven from the two chip selects, which is why `CE` and both
  `CS` lines must always be driven to a defined level — never left floating.
- **No identity register on either radio.** The CC1101 reports `PARTNUM`/`VERSION`
  (`0x00`/`0x14`); the nRF24 has no ID at all, so it is detected by writing
  `CONFIG` (0x00) and reading it back.

---

## 3. Pinout

### 3.1 The Cap-Bus is position-compatible between ADV and Zero

M5Stack's own documentation warns that three different numbering schemes
describe this one connector. **Work from physical position, never from a bare
pin number.**

| Position | Cardputer-Adv (P3) | GPIO | CardputerZero (JP3) | GPIO |
| --- | --- | --- | --- | --- |
| L1 | `RESET` | G3 | `HAT_P0` (USB/GPIO) | **GPIO26** |
| L2 | `INT` | G4 | `HAT_P1` (USB/GPIO) | **GPIO23** |
| L3 | `BUSY` | G6 | — | **GPIO22** |
| L4 | `SCK` | G40 | `SPI0_CLK` | **GPIO11** |
| L5 | `MOSI` | G14 | `SPI0_MOSI` | **GPIO10** |
| L6 | `MISO` | G39 | `SPI0_MISO` | **GPIO9** |
| L7 | `CS` | G5 | `SPI0_CS1` | **GPIO7** |
| R1 | `5VIN` | — | `EXT_5VIN` (input) | — |
| R2 | `GND` | — | `GND` | — |
| R3 | `5VOUT` | — | `EXT_5VOUT` | — |
| R4 | `SDA` | G8 | `HAT_I2C1_SDA` | **GPIO2** |
| R5 | `SCL` | G9 | `HAT_I2C1_SCL` | **GPIO3** |
| R6 | `UART_TX` | G13 | `HAT_UART_TXD` | **GPIO14** |
| R7 | `UART_RX` | G15 | `HAT_UART_RXD` | **GPIO15** |

The right-hand column of the Zero is line-compatible with the ADV (5VIN, GND,
5VOUT, I2C, UART), and the SPI trio + CS are in the same positions. Only L1–L3
change meaning — which is exactly the row this module uses.

CardputerZero JP3 pin numbers, for reference only (they run 1–7 down the left
and 14–8 down the right, the mirror of the ADV's host numbering):

```
1  GPIO26      14 EXT_5VIN
2  GPIO23      13 GND
3  GPIO22      12 EXT_5VOUT
4  GPIO11 SCK  11 GPIO2  SDA
5  GPIO10 MOSI 10 GPIO3  SCL
6  GPIO9  MISO  9 GPIO14 TXD
7  GPIO7  CS1   8 GPIO15 RXD
```

### 3.2 Resulting map for the Hydra RF on a CardputerZero

| Signal | ADV position | GPIO | Zero position | **Zero GPIO** | Note |
| --- | --- | --- | --- | --- | --- |
| `CC1101_CS` | R6 | G13 | R6 | **GPIO14** | 33 Ω series, otherwise direct |
| `CC1101_GDO0` | L7 | G5 | L7 | **GPIO7** | module **output** → host |
| `NRF24_CS` | L3 | G6 | L3 | **GPIO22** | direct, 33 Ω |
| `NRF24_CE` | L2 | G4 | L2 | **GPIO23** | via the FSW7227 USB/GPIO switch |
| `SPI_SCLK` | L4 | G40 | L4 | **GPIO11** | through TXB0104 level shifter |
| `SPI_MOSI` | L5 | G14 | L5 | **GPIO10** | through TXB0104 level shifter |
| `SPI_MISO` | L6 | G39 | L6 | **GPIO9** | through TXB0104 level shifter |
| `5V` | R3 | — | R3 | `EXT_5VOUT` | gated by `PYG13_HAT_EN` |
| `GND` | R2 | — | R2 | `GND` | |

Consequences that shape the software:

1. **The SPI hardware chip-select is unusable.** On the Zero, `SPI0_CS1`
   (GPIO7) is wired to the module's `GDO0` — an *output from the module*. The
   chip select must therefore be a plain GPIO (GPIO14) toggled by software, and
   GPIO7 must be left as an input.
2. **`EXT_5VOUT` is off until `PYG13_HAT_EN` is high.** The module is dead on a
   cold boot with the default state.
3. **`EXT_3V3` powers the level shifters, not the module.** It is derived from
   `EXT_5VOUT` by U25 (`SSP7615-33DFR`, `EN` tied to `VIN` through 100 kΩ), so
   the header's SPI lines only work once the HAT rail is up. Header logic is
   3.3 V, not 5 V.

### 3.3 The Zero already reserves GPIO22 as "SPI CS2"

The vendor device-tree overlay (`cardputerzero-v5-overlay`) carries:

```
spi0: num-cs = <3>;
      cs-gpios = <&gpio 8 1>, <&gpio 7 1>, <&gpiospi 0 1>;

gpio-spi-cs {
        compatible = "m5stack,gpio-forwarder";
        backing-gpios = <&gpio 22 0>;
        spi-bus-num  = <0>;
        spi-chip-select = <2>;
};
```

i.e. the Zero's authors expected a cap to need a **second** SPI chip select and
parked it on GPIO22 — which is exactly where the Hydra RF's `nRF24_CS` lands.
That is a strong independent confirmation of the map in §3.2.

---

## 4. Bench results (measured)

**Both radios work.** The CC1101 identifies itself correctly and enters RX;
the nRF24L01+ reports its factory register defaults. Nothing was transmitted —
the module is on the bench without antennas or a case, so every test below is
read-only or RX-only.

### 4.1 The module powers up

`PYG13_HAT_EN` is exposed as the `ext_5v_out` LED-class device. The expander's
line numbering is offset by one (`line n` = `PYGn+1`), so HAT_EN is **line 12**
of `gpiochip2`, not line 13:

```
# echo 255 > /sys/class/leds/ext_5v_out/brightness
```

GPIO7 is `SPI0_CS1` to the SPI controller, which drives it high and hides the
module. Release it with `pinctrl set 7 ip pn` and sample it repeatedly:

| Pin | Rail off | Rail on |
| --- | --- | --- |
| GPIO7 (`GDO0`) | static (pull-up wins: `hi`) | **toggling hi/lo** |
| GPIO22 (`nRF24_CS`) | static `lo` | static `hi` |
| GPIO23 (`nRF24_CE`) | static `lo` | static `lo` |
| GPIO14 (`CC1101_CS`) | static `hi` | static `hi` |

That toggling is a clock. After a power-on reset the CC1101 drives its default
GDO signal out of `GDO0`, which is `CLK_XOSC/192` — **≈ 135 kHz from the 26 MHz
reference**. It proves the module is powered, the CC1101 booted out of reset,
and the TXB0104 level shifter passes module→host data (GPIO7 is behind U24).

### 4.2 CC1101 identification

With `CC1101_CS` on GPIO14 **and the chip select deasserted between every
transaction**:

```
PARTNUM 0x30 = 0x00    expect 0x00     <- it is a CC1101
VERSION 0x31 = 0x14    expect 0x14
IOCFG2  0x00 = 0x29    factory default
SYNC1   0x04 = 0xD3    factory default
FREQ2/1/0    = 1E C4 EC   factory default (433.92 MHz)
```

Status registers (`0x30`–`0x3D`) only answer when read with the **burst**
header `0xC0 | addr`; with `0x80 | addr` they return garbage. Config registers
(`0x00`–`0x2F`) answer to either header.

One trap for the next person: `PKTCTRL1` (0x07) resets to **0x04** and
`PKTCTRL0` (0x08) to **0x45**, not `0x00`/`0x0F`. Those two are the usual
reason a correctly working chip looks "misconfigured" — they cost a debugging
round here.

### 4.3 CC1101 receive path

Reset (`SRES`), point the synthesiser at 433.5 MHz, strobe `SRX`, read back:

```
FREQ2/1/0 -> 0x10 0xAC 0x4F      433.500 MHz (writes are accepted)
MARCSTATE -> 0x0D                RX
RSSI      -> -113.0 -110.5 -110.0 -108.5 -107.0 -105.5 dBm
```

`MARCSTATE = RX` proves the strobe path and the PLL lock. The RSSI figures are
the noise floor of a board with only a short whip on it.

**Frequency-word trap.** `f = (f_xosc / 2^16) × FREQ`, where `FREQ` is the
24-bit `FREQ2:FREQ1:FREQ0` value — *not* a 16-bit word. Writing `0x0444CC`
because "433.5 × 65536 / 26 ≈ 1092" lands on **111 MHz**, not 433.5 MHz. The
correct value is `0x10AC4F`; sanity-check any value against the documented reset
default, which is `0x1EC4EC` = 800 MHz.

### 4.4 nRF24L01+ identification

`NRF24_CS` on GPIO22, `CE` held low, `PWR_UP = 0`, CSN framed per command:

```
CONFIG     0x00 -> 0x08     factory default (EN_CRC, 1 byte CRC, power down)
EN_AA      0x01 -> 0x3F     factory default (auto-ack on all pipes)
RF_CH      0x05 -> 0x02     factory default (2402 MHz)
STATUS     0x07 -> 0x0E     factory default
RX_ADDR_P0 0x0A -> E7 E7 E7 E7 E7   factory default pipe address
RF_SETUP   0x06 -> 0x0F     expected 0x0E (only bit 0 differs; that bit is
                            "obsolete" on the + variant)
```

Returning all six of those defaults, including the `E7E7E7E7E7` address, cannot
be an accident — that is a genuine nRF24L01+.

### 4.5 Transmit

Antennas fitted. One 16-byte packet per attempt, lowest power available, and a
frequency chosen to sit away from the busy centres.

**CC1101 — transmit works, repeatably.**

```
FREQ2/1/0  = 10 AC 4F   -> 433.500 MHz
PATABLE[0] = 0x03       -> ~-30 dBm, the lowest setting that still drives the PA
FREND0     = 0x10       -> PA_POWER index 0, so PATABLE[0] is what is used

packet 1: queued 16 B, MARCSTATE 13(TX) -> 01(IDLE), TXBYTES after 0
packet 2: queued 16 B, MARCSTATE 13(TX) -> 01(IDLE), TXBYTES after 0
```

`MARCSTATE` reaching `TX` means the PLL locked and the PA was driven; `TXBYTES`
falling to 0 means the FIFO was shifted out. 433.5 MHz was chosen because it is
inside the 433 ISM band but 0.42 MHz away from the 433.92 MHz centre that every
keyfob and weather station uses.

**nRF24L01+ — cannot be made to transmit; blocked on CE.**

Registers work perfectly (`CONFIG`, `RF_CH = 75`, `RF_SETUP = 0x00` = `PA_MIN`,
`EN_AA = 0`, `TX_ADDR` all write and read back), and a payload queues:

```
W_TX_PAYLOAD -> FIFO_STATUS = 0x01   (TX_EMPTY = 0, i.e. queued)
CE pulsed    -> FIFO_STATUS = 0x01   (still queued, never transmitted)
STATUS       -> 0x0E                (TX_DS never sets)
OBSERVE_TX   -> 0x00                (PLOS_CNT = 0: the PLL never even tries)
```

`CE` was tried on every drivable header pin — GPIO23 (the documented `G4`/L2),
GPIO26 (L1), GPIO15 (R7) — at 5 ms, 50 ms and 100 ms, in both `HAT_SW` mux
positions, with inverted polarity, with the CC1101 also selected, and with
`PWR_UP` written last. Nothing starts a transmission. So `CE` is either tied low
on this board or routed somewhere the published pin map does not describe. It
needs a continuity check on the module's `CE` pad; until then the 2.4 GHz side
is receive-capable but cannot transmit.

**No RF was emitted by the nRF24 at any point** — it never left standby, which
is the safest possible failure mode.

### 4.6 What Bruce firmware actually does, and what it says about CE

Upstream Bruce (`pr3y/Bruce`) supports this module entirely through pin
configuration — there is no Hydra-specific driver. Three files matter:

**`boards/m5stack-cardputer/interface.cpp`** — the Cardputer ADV defaults:

```c
bruceConfigPins.NRF24_bus = { 40, 39, 14, 6, 4 };   // sck, miso, mosi, cs, ce
bruceConfigPins.CC1101_bus = { 40, 39, 14, -1, 5, NC }; // cs deliberately unassigned:
                                                         // GPIO13 is the ADV's GPS TX
```

and, for the M5Stack Cap CC1101 only, a preset with `CAP_CC1101_SS_PIN` (5) and
`CAP_CC1101_GDO0_PIN` **(15)**. Note that Hydra RF's GDO0 sits on `5` in the
Bruce pin file — those two boards disagree about where GDO0 goes, which is a
useful reminder that the branding and the pin file are the only sources.

**`src/modules/NRF24/nrf_common.cpp`** — the whole nRF24 bring-up:

```c
// Always re-assert CE LOW and CS HIGH before begin() — these pins may have been
// left in an indeterminate state by the previous session, especially after
// stopConstCarrier() which can leave CE HIGH internally.
pinMode(cs, OUTPUT);  digitalWrite(cs, HIGH);
pinMode(ce, OUTPUT);  digitalWrite(ce, LOW);
delay(5);
NRFSPI = acquireSPIBus(sck, miso, mosi);
RF24 NRFradio(ce, cs);        // stock RF24 library
NRFradio.begin(NRFSPI, ce, cs);
```

**`src/core/bus_HAL.cpp`** — `acquireSPIBus()` only picks an SPI controller
(reuses the display's or SD card's). It does **not** sequence the two radios'
chip selects, and nothing anywhere touches a band-select line.

So Bruce treats this module as two ordinary SPI peripherals with ordinary
`CS`/`CE` lines. There is no software side to the "hardware mutual exclusion" —
it is supposed to be transparent. That is also why the module's `CE` should
work exactly as the ADV's `G4` does, and why the negative result below is
informative rather than confusing.

### 4.7 The nRF24 receives but cannot transmit (chip fault)

A long session went into this, and the answer is not a wiring or configuration
problem: **the nRF24's receiver works, its transmitter does not.**

Everything below is measured on the unit, with a payload queued and CE driven
high, unless stated otherwise.

**Working:**

```
SPI          CONFIG honours every bit (0x0C/0x0E/0x08/0x0A/0x00/0x02 all read back)
TX FIFO      0x11 -> 0x01 on W_TX_PAYLOAD -> 0x11 on FLUSH_TX (writes are real)
CE           gates the receiver: RPD 0.1% with CE low, 3.7-10% with CE high
PRIM_RX      honoured: RPD 3.7% in RX (0x0F), 0.0% in PTX (0x0C)
RX           receives the host's own Wi-Fi at point-blank range
```

The RPD test used the host's Wi-Fi on 2412 MHz (= nRF channel 12) while a ping
flood kept it transmitting, because the AP alone sits at −67 dBm — below the
nRF24's −64 dBm RPD threshold, which is why earlier RPD tests showed nothing.

**Not working — the transmitter never starts:**

| Attempt | Result |
| --- | --- |
| Minimal sequence, `CONFIG=0x0C`, 16-byte payload, CE high 20 ms | no `TX_DS`, FIFO stays `0x01` |
| `CONFIG` 0x08 / 0x0A / 0x0C / 0x0E | identical |
| `RF_SETUP` = PA_MIN / −12 / −6 / 0 dBm | identical |
| payload 1 / 16 / 32 bytes; channels 0, 12, 75 | identical |
| CE 5 / 20 / 50 / 100 / 200 ms, and held for 10 minutes | identical |
| `CE` on GPIO23, 22, 26, 15, 2, 3; both polarities | identical |
| CE high before payload, PWR_UP before/after payload, RF_CH last | identical |
| `W_TX_PAYLOAD_NOACK` (0xB0); auto-ACK with retries; `ACTIVATE` 0x50/0x73 | identical |
| CC1101 `SPWD`, `GDO0` forced high/low, `GDO2` swept, both `HAT_SW` mux positions | identical |
| `OBSERVE_TX` | stays `0x00` — no ARC, no PLOS |

**Header voltages measured with three left-column pins driven high** (5VOUT at
5.2 V confirms the rail is up):

```
L1 (GPIO26) = 3.35 V     L2 (GPIO23 / CE) = 3.33 V     L3 (GPIO22 / CS) = 3.35 V
```

So CE reaches the header at a clean 3.3 V, and the receiver responds to it. A
chip whose CE works, whose PRIM_RX works, whose FIFO accepts a payload, and
which then never starts a transmission has a dead transmit path. The most
likely cause is damage from the module being seated rotated at some point (the
2×7 header is not keyed), or a faulty part.

**Conclusion: replace the module.** Nothing on the host side can fix this, and
the software path is already proven correct up to the point where the chip
should transmit.

### 4.8 How the first pass got this wrong

The first attempt concluded "powered but SPI silent". Two bugs in the test
harness, both mine, produced that:

1. **Wrong chip select.** The first probes used `/dev/spidev0.1` with the
   default hardware CE1 — which is GPIO7, the module's `GDO0` output. Nothing
   was ever selected, so every byte read back `0x00`. The module's actual
   `CC1101_CS` is GPIO14.
2. **Chip select held low across transactions.** After switching to a
   software CS on GPIO14, the line was asserted once and left low for the whole
   probe. A CC1101 only leaves an access when `CSn` rises, so the second and
   later transactions were interpreted as data continuation, not as new
   instructions. Values came back as constant garbage (`0x0F`, `0x1E`).

The correct sequence is: assert `CSn`, shift one header plus its bytes,
**deassert `CSn`**, repeat. Done that way the chip is reliable at 100 kHz;
`scripts/hydra-rf/probe.py` reads the whole config space with zero mismatches
against the factory defaults.

One residual quirk: a single 47-byte burst read at 10 kHz returns the correct
values for a while and then shifts by a byte or two. Single-register reads are
consistent, so keep bursts short and re-check `VERSION` when a reading matters.

### 4.9 What was ruled out on the host side

- The same `spi0` controller runs the ST7789V display, so the controller works.
- `SPI_NO_CS` is honoured on this kernel (mode readback `0x40`), and reads
  complete without `EINVAL`.
- The level shifter demonstrably passes data: GPIO7 tracks the module's GDO0 as
  soon as the rail comes up, and that pin is behind the same TXB0104 (U24).
- HAT power switching works: `PYG13_HAT_EN` → U23 (`AW35112FDR`) → `EXT_5VOUT`
  → U25 (`SSP7615-33DFR`) → `EXT_3V3` (shifter OE).
- The synthesizer accepts writes: `FREQ2/1/0` reads back the value written.

---

## 5. Software design

Two radios, one SPI bus, two software chip selects, one power gate, one
interrupt line. That shapes the stack as follows.

### 5.1 Kernel: give spidev the right chip selects

The stock overlay hands `spidev0.1` the hardware CE1 on GPIO7, which on this
module is `GDO0`. Override it so the two radios own GPIO14 and GPIO22:

```dts
/dts-v1/;
/plugin/;

&spi0 {
        num-cs = <3>;
        cs-gpios = <&gpio 8 1>, <&gpio 14 1>, <&gpio 22 1>;

        /* reg = index into cs-gpios */
        nrf24: nrf24@2 {
                compatible = "rohm,dh2228fv";   /* generic spidev */
                reg = <2>;
                spi-max-frequency = <8000000>;
                status = "okay";
        };
};
```

`reg = <1>` (already present as `spidev@1`) then becomes the CC1101 on GPIO14,
and `reg = <2>` is the nRF24 on GPIO22. Both are plain `spidev`, because both
drivers live in userspace (see 5.2).

The overlay ships as `scripts/hydra-rf/czhax-hydra-rf.dts`; build and install:

```sh
dtc -@ -I dts -O dtb -o czhax-hydra-rf.dtbo czhax-hydra-rf.dts
sudo cp czhax-hydra-rf.dtbo /boot/firmware/overlays/
echo 'dtoverlay=czhax-hydra-rf' | sudo tee -a /boot/firmware/config.txt
```

It compiles cleanly with `dtc` but has **not** been booted on this unit, because
the module never answered SPI and there was nothing to validate against.

If you would rather not touch the device tree, the userspace path also works and
was verified here: open `/dev/spidev0.1`, set `SPI_NO_CS` (0x40) via
`SPI_IOC_WR_MODE`, and drive `CS` with libgpiod. The cost is one syscall per
transfer and no kernel-level serialisation.

### 5.2 Userspace driver layout

```
internal/subghz/
  bus.go        shared SPI mutex + chip-select helpers (libgpiod v2)
  power.go      PYG13_HAT_EN on/off, reset settle delay
  cc1101.go     register/strobe layer, PATABLE, FIFO, GDO0 IRQ, freq synth
  nrf24.go      banked register access, ESB TX/RX, PA_MIN..PA_MAX
  detect.go     probe CC1101 VERSION/PARTNUM, nRF24 CONFIG write/readback
```

This sits next to the existing `internal/sdr` package rather than replacing it:
`sdr` drives an RTL-SDR through `rtl_433` and owns the ISM protocol/decoder
knowledge (`ISMPacket`, `ParseRTL433Line`, `ISMFreqs`). A board-native CC1101
path should produce the same `ISMPacket` shape so the Files/SDR views can render
either source without branching.

Rules that come straight out of the bench work:

- **Frame every transaction with the chip select.** Assert `CSn`, shift the
  header plus its bytes, then **deassert `CSn`** before the next access. A
  CC1101 and an nRF24L01+ both only end an access when `CSn` rises; holding it
  low and issuing a second header silently continues the previous access, and
  the result is garbage. This one rule is the difference between "the module is
  dead" and a working radio.
- **Status registers need a burst header.** `0x30`–`0x3D` answer to `0xC0 | addr`
  only; with `0x80 | addr` they return nonsense. Config registers accept either.
- **`FIFO_STATUS` bit 4 is `TX_EMPTY` on the nRF24L01+**, bit 0 is `RX_EMPTY`.
  Testing `val & 1` tells you the *RX* FIFO is empty and makes a perfectly
  queued payload look like a failed write.
- **Never drive GPIO23/GPIO26 while `HAT_SW` selects USB.** Those two header
  pins go through the FSW7227 mux (U22). With `HAT_SW` high they are the hub's
  `D+`/`D-`; driving them wedges the USB bus and takes the Ethernet and Wi-Fi
  adapters down with it. They recover with
  `echo 0 > /sys/bus/usb/devices/1-1.2/authorized; echo 1 > ...` (or a replug),
  but it is an avoidable outage.
- **Never reconfigure GPIO2/GPIO3.** They are I2C1 SDA/SCL, and the keyboard,
  RTC, fuel gauge, audio codec and the I/O expander that gates the HAT rail all
  hang off that bus. Turning them into plain GPIOs (which a naive pin scan will
  do) wedges every device on the board until they are restored to ALT0 — this
  was learned the hard way while writing `probe.py`, which now refuses to touch
  them.
- **Serialise the bus.** Two chips, one MOSI/MISO/SCK. A mutex around every
  transaction, and one chip select asserted at a time. The mutual-exclusion
  circuit is a safety net, not an arbiter.
- **Never leave a control line floating.** Drive `CC1101_CS`, `NRF24_CS` and
  `NRF24_CE` explicitly before the first access.
- **Power on demand.** Assert HAT_EN, wait ≥ 5 ms for the LDO and the 26 MHz
  crystal, then probe. Drop it again when the tab is closed — the module has no
  sleep mode of its own.
- **GDO0 is the only interrupt.** Use a libgpiod edge event on GPIO7 for
  "packet received", with a polled `MARCSTATE` fallback, because a missed edge
  means a lost packet.
- **Probe, do not assume.** `VERSION == 0x14 && PARTNUM == 0x00` = CC1101. For
  the nRF24 there is no ID: write `CONFIG = 0x0E`, read it back, then restore
  `0x08`.
- **Keep the frequency in a config file per SKU.** The band is hardware.

### 5.3 Transmit policy for tests

The policy the bench runs used, and the numbers actually transmitted:

| Radio | Setting | Value | Used |
| --- | --- | --- | --- |
| CC1101 | `PATABLE[0]` | `0x03` ≈ **−30 dBm** (lowest that still drives the PA) | yes |
| CC1101 | `FREND0` | `0x10` → `PA_POWER = 0`, i.e. `PATABLE[0]` | yes |
| CC1101 | frequency | **433.5 MHz** — 0.42 MHz off the 433.92 MHz keyfob centre | yes |
| nRF24 | `RF_PWR` | `PA_MIN` = **−18 dBm** | n/a, no TX |
| nRF24 | channel | **75 (2475 MHz)** — between Wi-Fi ch11 and BLE adv 39, inside the 2400–2483.5 MHz EU ISM edge | n/a, no TX |
| nRF24 | `EN_AA` / `SETUP_RETR` | `0` / `0` — no auto-ack, no retries, so exactly one packet | n/a, no TX |
| both | packet size | 16 bytes, one packet per test | 3 CC1101 packets total |

Note the earlier draft of this document proposed nRF24 channel 100 (2500 MHz).
That is **outside** the EU ISM band (2400–2483.5 MHz) and must not be used here;
75 is the right choice.

Receive-only work (sniffing remotes, sweeping the nRF24 channels) is the default;
transmit is an explicit action with the antenna attached.

---

### 5.4 What is portable from Bruce, and what is not

The module was designed against Bruce, so the RF logic is worth reading even
though the target is an ESP32-S3. Bruce's own split:

| Layer | Where it lives | Portable to Linux? |
| --- | --- | --- |
| Pin map | `boards/*/interface.cpp`, `brucePins.conf` | **already done** — it is the map in §3.2 |
| nRF24 access | stock `RF24` library + `nrf_common.cpp` | yes in shape: it is plain SPI + a CE GPIO. Porting means replacing the Arduino `SPIClass`/`pinMode` calls, not the logic |
| CC1101 access | external CC1101 library (not vendored) | yes: register/strobe sequences are chip-level, not platform-level |
| Bus arbitration | `src/core/bus_HAL.cpp` | **not** portable — it exists to share one ESP32 SPI controller between display, SD and radios. On the Zero the kernel already arbitrates `spi0` |
| Protocol decoders | `src/modules/rf/protocols/decoders/` | **yes, and it is the valuable part** — ~60 decoders (Somfy, Came, Nice, Keeloq, SecPlus, dozens of car remotes and TPMS) are pure bit-level maths over an edge stream |
| Timing capture | `src/modules/rf/protocols/rf_stream*` | **not** portable — it leans on ESP32 RMT/peripheral interrupts for edge timing. On Linux this becomes `gpiod` edge events on `GDO0` (GPIO7) with `SO_TIMESTAMPNS`-grade timing, which is the one genuinely hard part of the port |

So the honest answer to "it was made for it, so it should be portable": the
*protocol knowledge* is directly reusable and is the majority of the value; the
*transport* (SPI + CE + edge timing) has to be rewritten, and on the Zero the
edge-timing path is the risk, because a userspace Linux process cannot measure
microsecond pulse widths from `sysfs`.

## 6. Test plan

1. Power the rail, confirm GPIO7 toggles with `PYG13_HAT_EN`. **Done.**
2. Identify both radios. **Done** — CC1101 `VERSION 0x14`, nRF24 `RX_ADDR_P0
   E7E7E7E7E7` (§4.2, §4.4).
3. CC1101 RX at 433.5 MHz. **Done** — `MARCSTATE = RX`, noise floor ≈ −110 dBm
   (§4.3).
4. CC1101 TX at ≈−30 dBm on 433.5 MHz. **Done**, repeatably (§4.5).
5. nRF24 TX at `PA_MIN` on 2475 MHz. **Blocked** — the payload queues but never
   leaves the FIFO and no `CE` drive changes that (§4.5, §4.7).
6. nRF24 RX. **Attempted, negative** — `RPD` never tripped with `CE` high on a
   busy channel (§4.7). A full channel sweep is pointless until `CE` works.

## 7. Status

**CC1101 transmit and receive are both verified. The nRF24 receiver works and
its transmitter is dead — a chip fault, not wiring or configuration.**

| | CC1101 | nRF24L01+ |
| --- | --- | --- |
| Identification | `VERSION 0x14`, `PARTNUM 0x00`, all defaults | `RX_ADDR_P0 = E7E7E7E7E7`, all defaults |
| Register reads | yes (100 kHz, CS framed per transaction) | yes (1 MHz) |
| Register writes | yes — `FREQ2/1/0`, `PATABLE`, `PKTCTRL0` verified | yes — `CONFIG`, `RF_CH`, `RF_SETUP`, `TX_ADDR` |
| State machine | `SRES` → IDLE, `SRX` → RX, `STX` → TX | `PRIM_RX` honoured: RPD 3.7% in RX, 0.0% in PTX |
| Receive | RX + RSSI ≈ −110 dBm | **works** — receives the host's Wi-Fi at close range |
| Transmit | **yes**, ≈−30 dBm on 433.5 MHz, `TXBYTES` 16→0 | **dead**: payload queues, FIFO never drains, `OBSERVE_TX` stays 0 |

Remaining work:

- **hardware:** replace the module. `CE` measures 3.33 V at the header, the
  receiver responds to it, and the transmitter still never starts (§4.7).
- **software:** a userspace driver honouring §5.2, reusing Bruce's protocol
  decoders (§5.4). The 2.4 GHz half should be written and left untested until a
  working module is available.

`scripts/hydra-rf/probe.py` reproduces every receive-side measurement above.
