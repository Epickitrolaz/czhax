# AGENTS.md — CZHax Development Guide

This guide tells coding agents how to build, style, and extend **CZHax**, a cybersecurity and utility TUI built in Go (`bubbletea` + `lipgloss`) for the **M5Stack Cardputer Zero** (Raspberry Pi CM0 Linux).

---

## 1. Target Hardware & Display Constraints

Never design for a desktop monitor first. Every screen must remain clean and legible on the physical handheld:

- **SoC / OS**: Raspberry Pi Compute Module 0 (ARM64 Linux, 512 MB RAM). Keep dependencies minimal and compile static binaries with `CGO_ENABLED=0`.
- **Display**: 1.9" ST7789V3 IPS, `320×170` pixels.
  - The Cardputer setup now runs a **KMS terminal** (`cage` + `foot`) on the internal panel: `53×14` cells at `6×12 px`, Sixel + 24-bit TrueColor.
  - Plain `tty1` (fbcon) still works at **`40×10`**, **`45×10`**, or **`53×14`**; every view MUST fit all of them with zero wrapping and exact row counts (`len(lines) == h`).
  - Pixel/Sixel rendering is optional: use `TermCaps` (`Sixel`, `TrueColor`, `CellW`, `CellH`) and always provide a cell-based fallback.
- **IR**: GPIO13 receiver (`dtoverlay=gpio-ir,gpio_pin=13,gpio_pull=up`), GPIO12 transmitter (`dtoverlay=gpio-ir-tx,gpio_pin=12`); exposed as `/dev/lirc*` (LIRC_MODE2 capture, LIRC_MODE_PULSE send).
- **Keyboard**: 46-key TCA8418 matrix keyboard.
  - `Fn + F/X/Z/C` send `Up/Down/Left/Right` arrows.
  - `Fn + 4..8` send `F4..F8`.
  - Avoid requiring awkward modifier combos (`Ctrl+Alt+...`, `PgUp/PgDn`, `Home/End`) as the only way to do an action.

---

## 2. Project Structure

```text
cmd/czhax/main.go          # CLI entrypoint, flags (--cz, --cz45, --version, --update) & `czhax update`
internal/
  boot/boot.go             # Start-on-boot toggle (systemd tty1 service or ~/.bash_profile hook)
  config/config.go         # Persistent JSON config (~/.config/czhax/config.json)
  console/console.go       # Kernel printk console log suppression during TUI / sleep
  hwctl/hwctl.go           # Evdev + sysfs watcher for brightness (10 levels) and volume/mute
  hwctl/volume.go          # 20-level volume controller (wpctl/pactl/amixer/ES8389/soft fallback)
  power/power.go           # Power management (Sleep mode + evdev/GPIO/key wake, Reboot, Shutdown)
  sysinfo/sysinfo.go       # Linux /proc & /sys telemetry + battery time-to-empty estimation
  theme/theme.go           # High Contrast palette (4-role color hierarchy)
  updater/updater.go       # Self-updater (GitHub Releases API + SHA256 verification + atomic replace)
  wifi/wifi.go             # Interface telemetry collected from /sys, ip, iw and ethtool
  wifi/scan.go             # Network scan + connect via nmcli (iw scan fallback)
  wifi/pentest.go          # Monitor-mode handshake capture + raw deauth injection (AF_PACKET)
  wifi/oneshot.go          # OneShot-Extended discovery + WPS scan/vulnwsc DB + streaming runner
  wifi/beacon.go           # Beacon-flood frame builder + injector (SSID file / numbered / single)
  wifi/wardrive.go         # Per-frequency iw scan + iface prepare/release for wardriving
  gps/gps.go               # NMEA 0183 parser (GGA/RMC/GSA/GSV/VTG/GLL/ZDA/TXT) + Grove UART reader
  wardrive/wardrive.go     # Multi-adapter wardrive engine: channel workers, BSSID store, status
  wardrive/formats.go      # WiGLE CSV, GPX, KML and JSONL export writers
  wifi/evil.go             # Evil-twin orchestrator (hostapd, dnsmasq, NAT, captive portal, PMKID, deauth)
  oneshot/                 # Embedded OneShot-Extended snapshot (GPL-2.0, extracted to cache)
  localscan/ifaces.go      # WiFi, Ethernet, and USB tethering interface discovery
  localscan/nmap.go        # Nmap scan options, runner, and XML stream parser
  localscan/vuln.go        # Automatic discovery + NSE vuln audit, findings, text reports
  localscan/web.go         # Common HTTP service / default-path probe
  sdr/adsb.go              # Mode S CRC, ADS-B fields and global CPR position decode
  sdr/ais.go               # AIVDM/AIVDO sentence parser (position, static data)
  sdr/aprs.go              # Bell 202 AFSK demod, HDLC/AX.25 and APRS position parser
  sdr/worldmap.go          # Embedded 96x48 Natural Earth land mask + lat/lon projection
  sdr/decode.go            # rtl_adsb / rtl_ais / rtl_fm decoder runners
  bluetooth/bluetooth.go   # HCI adapter telemetry from sysfs, hciconfig and bluetoothctl
  bluetooth/scan.go        # BLE/Classic device scan (bluetoothctl, hcitool fallback) + Fast Pair parsing
  bluetooth/attack.go      # Carwhisperer / WhisperPair / l2ping flood action dispatch
  bluetooth/carwhisperer.go # Native RFCOMM + SCO audio injection/recording (WAV)
  bluetooth/exec.go        # Privileged streaming command helper (sudo -n)
  ethtap/tap.go            # Transparent two-port Ethernet bridge (inline tap): setup/teardown, DNS spoof, portal
  ethtap/capture.go        # AF_PACKET capture, protocol dissector, native pcap writer, live stats
  ethtap/dns.go            # DNS spoof reply builder, ARP probe frames, checksums
  audio/audio.go           # Mic recording (arecord/parecord), SCO conversion, media players
  files/files.go           # Working-directory browser, text/image/audio/video helpers
  workdir/workdir.go       # ~/czhax working directory + captures/temp/user paths
  ir/types.go              # IR signals, key bindings, persisted profiles (~/.config/czhax/ir.json)
  ir/protocol.go           # NEC/Samsung/RC5/RC6/SIRC/RCA/Kaseikyo timing encoders
  ir/lirc.go               # /dev/lirc* discovery, LIRC_MODE2 capture, LIRC_MODE_PULSE transmit
  ir/flipper.go            # Flipper .ir parser (raw + parsed entries)
  ir/miremote.go           # Xiaomi Mi Remote TVKILL JSON / exported .ir loader
  ir/library.go            # Provider directory index and remote metadata
  subghz/                  # Hydra RF pure-Go spidev + GPIO v2 drivers (CC1101, nRF24L01+)
  subghz/rolling/          # Decoders + frame generation for all 21 dynamic Flipper rolling protocols (official + custom firmware)
  ui/
    design.go              # Shared palette/style tokens, PaneHeader, PaneRow, SelectableRow, Badge
    layout.go              # TopViews registry, viewport/sidebar sizing, FitLine, SplitLinesPadded, MiniBar
    shell.go               # Top horizontal tab bar, left vertical sidebar, pane divider
    footer.go              # Context-sensitive bottom keyhint bar
    status.go              # Status -> Device view
    wifi.go                # Status -> WiFi interface detail
    wifi_scan.go           # WiFi -> Scan list/detail/interface picker/connect flow
    wifi_wps.go            # WiFi -> WPS/OneShot menu, runner output, color modes
    wifi_spam.go           # WiFi -> Spam: SSID source, channel/rate/BSSID options, live stats
    wifi_evil.go           # WiFi -> Evil: twin setup (AP/uplink/NAT/portal/PMKID/deauth) + log
    wifi_crack.go          # WiFi -> Crack: capture/wordlist/engine setup, live output, key result
    wifi_crack_ctrl.go     # Crack runner messages, key handling and hints
    wifi_wardrive.go       # WiFi -> Ward: multi-iface setup, live status, GPS tester
    wifi_wardrive_ctrl.go  # Ward commands, key handling and hints
    wifi_extra.go          # Spam/Evil key handling, privileged helper streaming
    local.go               # Local -> Scan interface picker, nmap options, live run, host details
    local_tap.go           # Local -> Tap: bridge two eth ports, record, DNS spoof portal
    local_audit.go         # Local -> Audit: vuln/web setup, results, detail, save report
    local_audit_ctrl.go    # Audit runners, key handling and hints
    sdr_decode.go          # SDR -> Dec: ADS-B/AIS/APRS setup, live log, message detail
    bluetooth.go           # Status -> Bluetooth view
    bluetooth_scan.go      # BT -> Scan list/actions/detail/live attack output (Carwhisperer, WhisperPair, l2ping)
    files.go               # Files -> working-directory browser, text editor, image viewer, mic recorder
    ir.go                  # IR -> Remote/Learn/Browse, probe + grid discovery modes
    subghz.go              # SubGHz -> Flipper-style Read/Raw/Saved/Freq (CC1101)
    subghz_ctrl.go         # SubGHz async capture/replay runners, key handlers, save
    rf24.go                # 2.4GHz -> spectrum, jam, sniff, MouseJack (nRF24)
    rf24_ctrl.go           # 2.4GHz async runners, key handlers, PA_MIN TX gate
    system.go              # System -> Tools view (Update, Terminal Shell, Start on Boot)
    sixel.go               # Pure-Go Sixel encoder + 64-color waterfall palette
    termcap.go             # Sixel/TrueColor/cell-size detection for KMS terminals
    osd.go                 # Centered Brightness (10-level) and Volume (20-level) OSD popups
    help.go                # Help overlay
    app.go                 # Root Bubble Tea model (FocusTabs <-> FocusContent)
    app_test.go            # Mandatory bounds & navigation tests across 40x10, 45x10, 53x14, 100x30
install.sh                 # Universal one-line curl installer/updater
.github/workflows/build.yml # CI tests + cross-builds + tag-triggered GitHub Releases
```

---

## 3. Layout & Navigation Contract

CZHax follows a **WiFi-Pineapple-inspired two-axis layout**:

1. **Left Vertical Sidebar**: Lists top-level views defined in `TopViews` (`internal/ui/layout.go`).
   - Uses `Name` when `sideW >= 8` (e.g., `Status`), and 3-character `Short3` when `sideW < 8` (e.g., `Sts`).
   - `Name` labels are capped at **6 visible characters** via `SidebarLabel` (`SidebarLabelMax`); longer names are truncated with `…`.
2. **Top Horizontal Bar**: Lists horizontal sub-tabs for the active top-level view (`TopViews[activeView].Tabs`), with compact status (`Bat%`, `W`/`N`) right-aligned.
3. **Right Content Pane**: Renders the active `(ViewID, TabIndex)` inside `(mainW, bodyH)`.

### Focus & Arrow Rules (Strict)

Maintain two explicit focus states in `AppModel`:

- **`FocusTabs` (default at startup)**:
  - `↑` / `↓` (and `k` / `j` when `NavArrowsVim`): cycle **vertical** views in the left sidebar.
  - `←` / `→` (and `h` / `l` when `NavArrowsVim`): cycle **horizontal** tabs in the top bar.
  - `Enter`: enters `FocusContent` for the active view + tab.
- **`FocusContent` (inside a tab)**:
  - All arrow keys (`↑`, `↓`, `←`, `→`) belong to **navigating/interacting with that tab's content**. Do **not** let `←` exit back to `FocusTabs`—use `Esc` for exiting!
  - `Esc`: closes any inner modal/input/preview inside the tab first; otherwise returns focus to `FocusTabs`.
- **No Navigation-Key Conflicts (Strict)**:
  - Never bind single-letter `FocusContent` shortcuts to **`w`, `a`, `s`, `d`** (`NavWASD`), **`h`, `j`, `k`, `l`** (`NavArrowsVim`), or global **`q`, `r`, `?`** (unless using a `NavMode`-aware helper like `rescanKey()`).
  - Always check every new view/tab across **all** `NavMode`s (`arrows_vim`, `wasd`, `arrows`, `fn_soft`) and add unit tests verifying that navigation keys navigate and action keys trigger their intended actions under both `NavWASD` and `NavArrowsVim`.

---

## 4. Visual Styling & Palette Rules

**The design language is [DESIGN.md](DESIGN.md).** Use the helpers in
`internal/ui/design.go` (`PaneHeader`, `PaneRow`, `SelectableRow`, `RenderBadge`,
`styleAccent`, …) rather than constructing colours or selection blocks locally.
New tabs must follow the checklist in DESIGN.md.

- **Palette**: Always use `theme.HighContrast` from `internal/theme/theme.go`. Do not hardcode ANSI colors or introduce rainbow/per-button coloring.
- **4-Role Color Hierarchy**:
  1. `pal.Accent` / `pal.SelectBg` + `pal.SelectFg` (`#FFFFFF` / `#000000`): Active focus, active tab, active sidebar item, brand pill, and selected row.
  2. `pal.Secondary` (`#E5E7EB`): Field labels (`Host`, `IP`, `RAM`, etc.) and footer keycaps.
  3. `pal.Text` (`#FFFFFF`), `pal.Muted` (`#9CA3AF`), `pal.Border` (`#6B7280`): Primary values, secondary descriptions, and calm dividers (`│`, `─`).
  4. `pal.Success` (`#86EFAC`), `pal.Warning` (`#FEF08A`), `pal.Danger` (`#FCA5A5`): Reserved strictly for semantic status (`UP`/`RDY`, caution/pending, `DN`/alert, battery & thermal thresholds).
- **Formatting Discipline**:
  - Put **one primary fact/item per line** in content panes—avoid cramming multiple columns + tags onto 34-char panes.
  - Always pass output lines through `SplitLinesPadded(lines, w, h)` (which wraps `FitLine`) so lines never overflow `w` visible cells or alter `h`.
  - Keep `showDivider := h >= 12` so `10`-row screens (`40×10`, `45×10`) preserve vertical content space.

---

## 5. How to Add a New Feature or Tab

1. **Create a feature backend package** under `internal/<feature>/` (e.g., `internal/wifi/`, `internal/netscan/`, `internal/crypto/`):
   - Keep platform/Linux calls isolated behind clean Go functions and interfaces so unit tests run anywhere without root or hardware.
   - **Never block `Update()` or `View()`**: run scans, subprocesses, or network probes asynchronously in a `tea.Cmd` returning a typed result message.
   - **External software vs. OS packages**: All features built from external software (such as `OneShot-Extended` in `internal/oneshot/`) must be integrated/embedded directly into CZHax with **no external downloads** at runtime or install time. This does **not** apply to standard OS packages (such as `nmap`, `pixiewps`, `aircrack-ng`, etc.), which should **only** be added to `install.sh` (`setup_packages`).
2. **Create a UI view** under `internal/ui/<feature>.go`:
   - Implement `RenderLines(w, h int, pal theme.Palette, ..., focused bool) []string` returning `SplitLinesPadded(..., w, h)`.
   - When `focused == true`, render an inverse selection bar (`pal.SelectFg` on `pal.SelectBg`) on the active row; when `focused == false`, render passively without an active inverse block so focus is obvious.
3. **Register the view or horizontal tab** in `internal/ui/layout.go`:
   - Add a `ViewID` constant and entry in `TopViews` (give every view a 3-char `Short3` name and short `Tabs` labels that fit inside `34` cols!).
   - Or add a new horizontal tab to an existing `ViewDef.Tabs` slice.
4. **Wire routing in `internal/ui/app.go`**:
   - Handle `Update()` async messages from your `tea.Cmd`.
   - Handle `FocusContent` keys in `handleContentKey` (keeping `Esc` returning to `FocusTabs`).
   - Dispatch `RenderLines` in `View()` and return context hints in `currentHints()`.
5. **Write tests & verify**:
   - Add bounds tests at `40×10`, `45×10`, `53×14`, and `100×30` in `internal/ui/app_test.go` using `assertFitsBounds`.
   - Add navigation & backend unit tests, including explicit checks under `NavWASD` and `NavArrowsVim` proving no action key conflicts with `w/a/s/d` or `h/j/k/l`.
   - Run before committing:
     ```sh
     go vet ./...
     go test -count=1 ./...
     make build-all
     ```
