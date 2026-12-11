# GNSS + Wardriving on the CardputerZero

Bench record for the M5Stack Grove GNSS module (ATGM336H) on the CardputerZero
Grove port, and for the `WiFi → Ward` tab that stamps scan results with the
receiver position.

Everything here was measured on the unit at `pi@100.126.81.32` (kernel
`6.18.60+rpt-rpi-v8`, CardputerZero v5 overlay).

## 1. Wiring

The COM port is the 4-pin HY2.0-4P **Grove** port on the right side, the same
one used for the Grove NFC reader.

| Grove pin | Signal | CardputerZero |
| --- | --- | --- |
| 1 | GND | GND |
| 2 | VCC | `grove_5v_out` (LED-class GPIO, **off by default**) |
| 3 | SDA / **TX** | mini-UART RX → `/dev/ttyS0` |
| 4 | SCL / **RX** | mini-UART TX → `/dev/ttyS0` |

`GPIO4` (`grove_fun`, LED class) is the port function switch:

| `grove_fun` | Mode |
| --- | --- |
| `0` | **UART** (GNSS, NMEA) |
| `255` | I2C1 (NFC, other Grove I2C units) |

So a GNSS session is: `grove_fun=0`, `grove_5v_out=255`, read
`/dev/ttyS0` at **115200 8N1**. `internal/gps` does all three in `gps.Open`
and restores the rail on `Close`.

### The boot console must move off ttyS0

`/boot/firmware/cmdline.txt` ships with `console=serial0,115200`, which both
corrupts NMEA with printk and makes the official GPS app refuse to open the
port. Remove that token once (keep `console=tty1`) and drop the serial getty:

```sh
sudo cp /boot/firmware/cmdline.txt /boot/firmware/cmdline.txt.bak
sudo sed -i 's/console=serial0,115200 //' /boot/firmware/cmdline.txt
sudo systemctl disable --now serial-getty@ttyS0
sudo reboot
```

`gps.ConsoleConflict()` detects the old configuration and the GPS tester shows
the same instruction instead of failing silently.

### Verified on the bench

```
$ sudo czhax gps --seconds 4
  "Sentences": {"GGA":4,"GLL":4,"GSA":20,"GSV":20,"RMC":4,"TXT":4,"VTG":4,"ZDA":4}
  "Total": 64, "Bad": 0, "Bytes": 1872
  "Fix": {"Valid": false, "Quality": 0, "Sats": 0, "HDOP": 25.5, "Antenna": "ANTENNA OK"}
```

64 NMEA sentences in 4 s, **zero checksum errors**, `$GPTXT` reports
`ANTENNA OK`. No fix is expected indoors: `Sats 0/0`, `HDOP 25.5` is the
receiver's no-solution placeholder. A cold fix needs ~30 s of open sky.

## 2. CLI

```sh
czhax gps [--device /dev/ttyS0] [--baud 115200] [--seconds 5]
czhax wifi wardrive [--iface wlan0,wlan1] [--band 2.4|5|both]
                     [--dwell 1s] [--formats csv,gpx,kml,jsonl]
                     [--duration 60s] [--gps /dev/ttyS0] [--out-dir DIR]
```

`--duration 0` runs until `SIGINT`. Progress is printed every two seconds and
the final JSON carries the AP count, sighting count, scan count and every file
written.

Bench run, two adapters, 20 s:

```
ifaces=wlan0+wlan1 aps=9  hits=40  scans=14 errors=0 gps=no fix sats=0
ifaces=wlan0+wlan1 aps=16 hits=222 scans=38 errors=0 gps=no fix sats=0
{"APs":16,"Sightings":222,"Scans":38,"Errors":0, ... "Duration":20945940012}
```

Both adapters were handed back to NetworkManager afterwards and reconnected.

## 3. TUI: WiFi → Ward

The tab is 4 cells wide (`Ward`) so the five-tab bar still fits a 34-cell pane
at `40×10`.

Setup fields: **Ifaces** (multi-select picker, every adapter selected by
default), **Band**, **Dwell** (500 ms–3 s), **Out**, **GPS** (on/off with device
and baud), **Start survey**.

`Enter` on a selector opens its detailed picker, the same way it does for
**Ifaces**:

- **Ifaces** — `Space` toggles each adapter, `Enter` confirms.
- **Band** — the three channel plans (2.4 GHz 1–13, 5 GHz UNII, both) with their
  channel count; `↑↓` chooses, `Enter` applies.
- **Out** — one row per format (CSV/WiGLE, GPX, KML, JSONL); `Space` toggles
  the highlighted format, `Enter` closes. `←→` on the field still steps through
  the quick presets (all / all-but-JSONL / CSV+JSONL / single).

Keys: `↑↓` field, `←→` value, `Space` toggle, `Enter` start, `g` GPS tester,
`Esc` back. While running: `Esc`/`q` stop, `g` opens the tester on the live
session's fix. None of these collide with `w/a/s/d`, `h/j/k/l` or the global
`q`/`r`/`?` (`internal/ui/wifi_wardrive_test.go` proves it in both nav modes).

The GPS tester shows fix quality, satellites used/in view, lat/lon, altitude,
speed, HDOP/VDOP/PDOP, antenna text, sentence counts and checksum failures.

### Distributed scanning

Each selected interface gets its own worker and its own channel-plan loop:
`nmcli device set <if> managed no`, `ip link set <if> up`, then
`iw dev <if> scan freq <MHz>` with the configured dwell. Results are merged in
one store keyed by BSSID, so two adapters cover the plan twice as fast and the
same AP seen by both refreshes its position and best RSSI.

`wifi.PrepareScanIface` / `wifi.ReleaseScanIface` take the adapter away from
NetworkManager and give it back when the session ends (including on `Esc`).

### Output

`sessions land in ~/czhax/captures/wardrive-YYYYMMDD-HHMMSS.*`

| File | Contents |
| --- | --- |
| `.csv` | WiGLE 1.4 header + one row per positioned AP (unpositioned APs are skipped; WiGLE has no null-island convention) |
| `.jsonl` | every sighting, including `has_pos:false`, streamed live |
| `.gpx` | waypoints with SSID/BSSID/RSSI/channel/security description |
| `.kml` | the same waypoints for Google Earth |

CSV and JSONL are flushed per row so a power cut loses at most one sighting;
GPX/KML are rewritten periodically and at stop.

## 4. Limits

- The Grove port is single-purpose: GNSS needs `grove_fun=0`, so an I2C Grove
  unit (NFC) cannot be used at the same time.
- The GNSS UART is the same physical port as the kernel console, hence §1.
- 5 GHz DFS channels are scanned but may be skipped by the driver until it has
  seen a beacon on them.
