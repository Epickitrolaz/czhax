<img src="assets/icon.svg" width="64" height="64" alt="">

# CZHax

A minimal, high-contrast cybersecurity TUI in Go for the **M5Stack Cardputer Zero** (Raspberry Pi CM0, 1.9" 320×170 ST7789, 46-key keyboard). Built for `40×10`, `45×10` and `53×14` terminals.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/Epickitrolaz/czhax/main/install.sh | sudo bash
```

The installer is a menu:

| # | Component | What it does |
| --- | --- | --- |
| 1 | **Cardputer setup** | `m5stack-linux-dtoverlays` (LCD, keyboard, audio, battery, RTC), **KMS terminal** (`cage` + `foot`, Sixel/TrueColor, 53×14), `cma-64`, `en_US.UTF-8`, Terminus 6×12, keymap + brightness services, tty1 autologin |
| 2 | **Wi-Fi chipsets** | menu of tested chipsets, each with power-save / USB-autosuspend / monitor / injection fixes (see below) |
| 3 | **Wi-Fi monitor mode** | onboard CYW43439 nexmon firmware + patched `brcmfmac` (monitor + injection); builds on x86_64, applies the prebuilt patch bundle on the board |
| 4 | **Hydra RF cap** | CC1101 + nRF24L01+ SPI/GPIO setup, HAT rail permissions, staged RX/TX self-check |
| 5 | **CZHax TUI** | latest release binary, SHA256-verified, installed to `/usr/local/bin/czhax` |
| 6 | **Pentest packages** | `aircrack-ng`, `hcxtools`, `hcxdumptool`, `mdk4`, `pixiewps`, `reaver`, `tshark`, `nmap`, `hostapd`, `dnsmasq`, `bettercap`, `bluez`, `ffmpeg`, `mpv`, `rtl-sdr`, `rtl-433`, `gpiod`, … |

**Wi-Fi chipset menu** (option 2 or `--wifi`): onboard CYW43439 *(nexmon, verified)*, RTL8811AU/RTL8821AU *(rtw88, verified)*, RTL8812AU/RTL8814AU, MediaTek MT7921AU, Atheros AR9271/AR7010, Ralink RT5370/RT3070. For each you can toggle power-save/deep-LPS, USB `power/control=on`, monitor-mode verification and an optional `aireplay-ng --test` injection check.

```sh
sudo ./install.sh --all                    # cardputer + nexmon + rtw88 + hydra-rf + czhax + packages
sudo ./install.sh --wifi                   # chipset menu
sudo ./install.sh --wifi-chipset rtl8811au,mt7921au --no-wifi-verify
sudo ./install.sh --wifi --wifi-injection  # chipset menu + injection self-test
sudo ./install.sh --cardputer --no-autologin --disable-leds
sudo ./install.sh --nexmon --nexmon-host pi@100.64.0.1   # build here, finish on the board
sudo ./install.sh --czhax --version v0.2.0 --user
```

With no flags and no terminal (CI, `curl | bash`) it installs the TUI only.

**Update / launch**

```sh
sudo czhax update   # same for user installs, without sudo
czhax               # auto-fit Cardputer Zero
czhax --cz          # 53×14 bezel preview
czhax --cz45        # 45×10 preview
```

## Layout

Sidebar order: **Status, WiFi, Local, BT, IR, SubGHz, 2.4GHz, SDR, Files, System**.

- `↑↓` (`W/S`, `Fn+F/X`) move views; `←→` (`A/D`, `Fn+Z/C`) move tabs; `Enter` enters content; `Esc` backs out (all arrows stay inside content; `q` stops an active run before quitting).
- `r` refreshes/probes, `?` toggles help, `q`/`Ctrl+C` quits. Brightness (`Fn+U/I`) and volume (`Fn+S/D/A`) show auto-dismissing OSDs.
- Configure viewport preset, sidebar width, border style (`compact`/`minimal`/`ascii`), navigation key mode (`arrows_vim`/`wasd`/`arrows`/`fn_soft`), hints, refresh rate, working directory, Wi-Fi color mode, and Sub-GHz band live in **System → Config** (`~/.config/czhax/config.json`).
- **KMS display:** `--cardputer` installs `cage` + `foot` on the 1.9" panel with 6×12 px cells, Sixel and 24-bit color. CZHax detects Sixel/TrueColor at startup; plain `tty1`/`TERM=linux` keeps the high-contrast 16-color fallback.

## Features

### Status
- **Device**: host/hardware, IP & link, RAM/disk bars, battery % with **time-to-empty**, CPU temp, load, uptime.
- **WiFi**: per-interface MAC, PHY, mode, bands, channel/SSID, TX power, driver, monitor capability.
- **BT**: HCI adapters, address, bus, power/scan/RFKill state.

### WiFi
- **Scan**: `nmcli` (falls back to `iw`) on any interface; signal/security/channel/in-use; detail view; connect to open/WPA/WPA2/WPA3/hidden; optional passphrase visibility.
- **Pentest actions** on an AP: `w` handshake, `d` deauth, `b` both. EAPOL → radiotap pcap in `~/czhax/captures` (needs root + monitor adapter).
- **WPS / OneShot-Extended**: bundled pinned snapshot (extracted to `~/.cache/czhax/oneshot-<commit>`), presets for Pixie Dust, force, Null PIN, push-button, bruteforce and custom PIN; restores NetworkManager/interface/rfkill afterwards. `c` connects with a recovered PSK, `p` retries with a recovered PIN.
- **Colors**: `o` cycles SEC (red WPA3 → green open) or OneShot vulnerability coloring.
- **Spam**: beacon flood from one SSID, numbered prefix (up to 1000) or file, any 2.4 GHz channel, random BSSID, 0–200 ms delay.
- **Evil twin**: cloned SSID on an AP-capable adapter, optional NAT (WiFi/eth0/USB tether), pre-AP deauth + PMKID harvest, portal `off → login → custom`, DNS `host=ip` rules, submissions logged as JSONL. Headless: `czhax wifi spam|evil …`.
- **Crack**: pick a capture from `~/czhax/captures` (Enter on Capture/Wordlist opens the full list; `←→` still cycles quickly), auto-convert to hashcat 22000 with `hcxpcapngtool`, and run on-device with `hashcat` (falls back to `aircrack-ng`; on the 512 MB Cardputer `Auto` picks aircrack because hashcat's OpenCL compiler does not fit). Wordlists: a generated **Common 3k** list plus any `*.txt` dropped in `~/czhax/wordlists`; the recovered key and tool log stay on screen.

### Local
- **Scan**: WiFi/Ethernet/USB-tether interfaces; `nmap` presets (host discovery, quick, `-sV`, `-A`, top 1000, full `-p-`); live host/port/MAC/vendor/OS parsing; targeted host scan. `w` saves the host/port list as a text report in `~/czhax/reports`.
- **Audit**: `Vulnerability scan` auto-discovers live hosts then runs `nmap` NSE `vuln,http-title,http-enum,http-headers` (top 200 ports, 24-host cap) and lists CVEs/severity findings; `Web services` probes the common admin ports and default paths (`/admin`, `/login`, `/cgi-bin/luci`, `/phpmyadmin/`, `/manager/html`, `/wp-login.php`, `/server-status`, …) for installed panels. `w` saves the full report.
- **DHCP starvation**: raw `DHCPDISCOVER` with fresh random MACs, probe or flood, 1–250 req/s, live `sent/offers/unique/drops`; retries `EAGAIN/ENOBUFS` instead of aborting. `sudo czhax local dhcp …`
- **Ethernet tap**: transparent two-port bridge (STP off, no addresses), built-in pcap recording and decoded log, live counters/top talker, passive DNS/HTTP/TLS-SNI/Basic-auth/form recon, optional DNS-spoof captive portal (`login` or `~/czhax/user/portal.html`), restores `br_netfilter` on stop.

### Bluetooth
- **Scan**: `m` cycles BLE+Classic / BLE / Classic; interactive `bluetoothctl` session (PTY fallback), RSSI enrichment via `btmgmt`, Fast Pair Model IDs.
- **Carwhisperer**: RFCOMM + SCO, `RING` before SCO, native 8 kHz WAV recording; checklist for tap / play / record-then-play.
- **WhisperPair**: built-in invalid-curve Fast Pair test on `0xFE2C`.
- **l2ping flood**, `Esc` stops any action.
- **Emu**: HID/speaker/custom HID emulation.

### IR
- **Learn** any remote button on GPIO13 and bind it to a Cardputer key (profiles in `~/.config/czhax/ir.json`).
- **Remote** transmits mapped buttons on GPIO12.
- **Browse** Flipper `.ir` (`CZHAX_IR_FLIPPER`) and Xiaomi Mi Remote exports (`CZHAX_IR_MI`, Flipper or TVKILL JSON).
- **Probe** (`p`/`v`/`m` candidates, `a` accepts) and **grid** (`g`) modes.

### SubGHz — Flipper-style (CC1101)
- `Spec`: **entry tab** showing full-height Sub-GHz Bars or Waterfall (`m` view, `f` fullscreen, `z/x` zoom, `p` preset, `b` SKU band `424`/`824`/`924`, `Space` sweep/pause). Move the cursor with `←→`/`A,D` and press **`Enter`** on any frequency to jump straight to `Read` tuned there.
- `Read`: unified capture tab with **Classic read** ↔ **Raw read** (`m`), live **rolling-code decoding** for all 21 dynamic Flipper protocols (official set plus custom-firmware additions: `Somfy Telis/Keytis`, `Nice FloR-S/One`, `CAME Atomo`, `Alutech AT-4N`, `KingGates Stylo4k`, `FAAC SLH`, `iDo`, `Star Line`, `Hay21`, `KIA Seed`, `Scher-Khan`, `Security+ 1.0/2.0`, `Phoenix V2`, `Prastel`, `Ditec GOL4`, `Jarolift`, `Beninca ARC`, `BelKorn`, `KeeLoq`), plus inline `Freq` (preset step or manual MHz input), `Mod` (`OOK`/`2-FSK`/`GFSK`), `Band` (`424`/`824`/`924`) and a `Thr` noise-gate row (5 dBm steps) so distant noise does not trigger a capture. `Esc` clears the captured signal and returns to the read form without leaving the view.
- `Play`: browse saved `.sub` captures and key files, inspect rolling-code/encoding classification, decode serial/button/counter fields (`i` / `Enter` on key files), and **emulate** with `e` (counter advances for Somfy, Hay21, Scher-Khan, Security+ 1.0/2.0, Phoenix V2, Prastel and Ditec GOL4; other protocols replay the saved frame). TX power is shown as `Power` and selectable with `p`/`←→` (default `-30 dBm`, up to `+10 dBm`). `Enter` starts raw replay immediately, `b` switches band and `x` deletes. See [docs/rolling-codes.md](docs/rolling-codes.md).
- `Jam`: CC1101 continuous / hopping RF jammer using infinite TXFIFO streaming with **manual `Freq` (spot or exact MHz)**, configurable **`Hop` interval** (`10–500 ms`), **TX power defaulting to lowest (`-30 dBm`)** up to `+10 dBm`, SKU-safe frequency ranges, `Mod`/`Band` controls, and 4 modes (**CW carrier**, **Noise flood**, **Band sweep**, **Burst pulse**); `Space`/`Enter` starts immediately at the shown power.
- Capture uses the CC1101 GDO0 edge stream; replay quantises raw timings onto an OOK bit clock through the TX FIFO.
- **The Hydra RF Sub-GHz front-end is per-SKU**: 424 = 433 MHz, 824 = 868 MHz, 924 = 915 MHz (persisted to `~/.config/czhax/config.json`). Use the band setting matching the silkscreen.

### 2.4GHz — Bruce-style (nRF24)
- `Scan`: full-height RPD spectrum covering the **entire 0–125 band by default**, auto-sweeping on entry with peak hold/decay. Presets for WiFi (1–14, 1–11), BLE, Zigbee, HID, ISM and Full (`p`). RPD is a 1-bit “stronger than −64 dBm” flag, not an RSSI, so averaging/hold is what makes occupied channels readable.
- `Jam`: presets for **HID/mice-keyboards, WiFi, Bluetooth/BLE, Zigbee and Full**, each with carrier sweep, packet flood or single-carrier mode (`p`/`m`); always **PA_MIN (−18 dBm)**; `Space`/`Enter` starts immediately.
- `Sniff`: 2-byte-address promiscuous RX, dynamic payload length, CRC off; live packet list + JSONL log in `~/czhax/captures`.
- `Mouse`: MouseJack-style flow — `f` sweeps 2-byte address prefixes and reconstructs full 5-byte addresses, `c` captures HID frames, `↑↓` selects, `Enter` replays at PA_MIN immediately. HID mouse/keyboard reports are decoded inline.

### SDR (RTL-SDR)
- **Radio**: WBFM/NFM/AM/USB/LSB via `rtl_fm`, live S-meter, gain/squelch while listening, WAV recording with a filename prompt before recording starts, presets, bookmarks; bandwidth adjustable per mode.
- **Spec**: start/end frequency, 0.5 s sweeps, zoom up to 256×, contrast cycling; local FFT ≤3 MHz, `rtl_power` above.
- **Waterfall** (`m` cycles Bars → Top 50 → Waterfall, `f` fullscreen): paints the full KMS pixel surface (318×156 in 53×14 fullscreen) with a live spectrum trace, scrolling 64-color history and a pixel crosshair. A single Sixel DCS is emitted per frame; 24-bit half-block and ASCII fallbacks are automatic when Sixel is unavailable.
- **433**: `rtl_433` ISM decoder (433.92/315/868.3/915 MHz) with packet details and JSONL logging.
- **Srv**: `rtl_tcp` IQ server with bind/port/freq/rate/gain. `czhax sdr serve …`
- **Dec**: rtl_adsb Mode S/ADS-B (callsign, altitude, speed, CPR position) with `rtl_adsb`; AIS AIVDM (MMSI, vessel name, position, SOG/COG) through `rtl_ais`; APRS 1200 baud AX.25/AFSK decoded natively from `rtl_fm` audio (position, comment, digipeater path). `↑↓` browses messages, `Enter` opens details, `Esc`/`q` stops.

### Files
- Browse `~/czhax` (configurable `work_dir`), folders first, sizes, nested navigation.
- Create file/folder, rename, delete, in-TUI text editor (`Ctrl+S`), image viewer, `mpv`/`ffplay` playback, microphone WAV recording with a filename prompt before recording starts.
- Captures, recordings, BT audio and user files share the working directory.

### System
- **Tools**: update CZHax (SHA256-verified), restart in place, terminal shell, start-on-boot toggle (systemd tty1 or `~/.bash_profile`), sleep mode (backlight/framebuffer off, USB autosuspend, radios blocked, powersave governor, GPIO wake), reboot/shutdown.
- **Config**: interactive editor for `~/.config/czhax/config.json` (`Viewport`, `Sidebar`, `Borders`, `NavKeys`, `KeyHints`, `Refresh`, `AskQuit`, `WiFiClr`, `SubBand`, `WorkDir`, plus confirmation-gated `Reset defaults`).

## Build

```sh
make test        # unit + layout bounds tests
make run-cz      # 53×14 simulator
make build-all   # arm64, armv7, amd64 + SHA256
```

## Hardware notes

- [docs/wifi/rtl8811au.md](docs/wifi/rtl8811au.md) — RTL8811AU on in-tree rtw88: monitor + injection work on ≥6.14; the channel-change limitation and the hardening knobs.
- [docs/hydra-rf/README.md](docs/hydra-rf/README.md) — Hydra RF cap pinout, GPIO map, verified RX/TX states, SPI framing, and why GDO0 edge timing needs a direct GPIO read.
- [docs/nexmon/PORT-NOTES.md](docs/nexmon/PORT-NOTES.md) — BCM43439 nexmon firmware constants for the onboard radio.

## Third-party

- [OneShot-Extended](https://github.com/chkndrp/OneShot-Extended) is bundled as a pinned GPL-2.0 snapshot under `internal/oneshot/upstream` and run with `python3`; CZHax does not modify it.
- Bluetooth uses native Carwhisperer sockets plus BlueZ `l2ping`/`btmgmt`/`gatttool`. WhisperPair is implemented in CZHax; no extra toolkit is downloaded.
- ADS-B/AIS use the distro `rtl_adsb`/`rtl_ais` demodulators; APRS decoding is native CZHax code. WPA cracking uses distro `hashcat`/`aircrack-ng`; the built-in candidate list is generated locally.

See [DESIGN.md](DESIGN.md) for the design language and [AGENTS.md](AGENTS.md) for the tab/view conventions.

Created in [T3 Code](https://t3.codes).
