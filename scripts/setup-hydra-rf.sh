#!/usr/bin/env bash
# ==============================================================================
# CZHax — Hydra RF cap (CC1101 + nRF24L01+) setup & self-check
# ==============================================================================
# Configures SPI/GPIO permissions for the PINGEQUA Hydra RF cap on the M5Stack
# CardputerZero, installs the udev rule for non-root HAT rail control, and runs
# a staged hardware self-check:
#
#   1. Receive-only probe (probe.py --rx): identifies CC1101 + nRF24L01+, reads
#      CC1101 RX noise floor at 433.5 MHz and nRF24 RPD at 2412 MHz.
#   2. Optional low-power TX self-check (probe.py --tx): runs ONLY after
#      warning the user to attach both antennas and ensure no nearby radios
#      will be disrupted, and receiving explicit confirmation.
# ==============================================================================

set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd || echo "")"
PROBE_PY="${HERE}/hydra-rf/probe.py"
UDEV_FILE="/etc/udev/rules.d/99-czhax-hydra-rf.rules"
CONFIG_TXT="/boot/firmware/config.txt"

DRY_RUN=0
SKIP_CHECK=0
TX_MODE="ask"   # ask | never | explicit
TARGET_USER=""

log()  { printf '[cz-hydra] %s\n' "$*"; }
warn() { printf '[cz-hydra] WARNING: %s\n' "$*" >&2; }
die()  { printf '[cz-hydra] ERROR: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Usage: setup-hydra-rf.sh [options]

Options:
  --user <name>   Add this user to spi and gpio groups (default: $SUDO_USER or pi)
  --no-check      Configure permissions/udev only; skip hardware self-check
  --no-tx         Run receive-only self-check without prompting for TX
  --tx            Prompt/run low-power TX self-check (requires antennas attached)
  --dry-run       Print planned changes and exit without modifying the system
  -h, --help      This help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --user) TARGET_USER="${2:-}"; [[ -n "$TARGET_USER" ]] || die "--user needs a username"; shift 2 ;;
    --no-check) SKIP_CHECK=1; shift ;;
    --no-tx) TX_MODE="never"; shift ;;
    --tx) TX_MODE="explicit"; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1 (try --help)" ;;
  esac
done

if [[ "$DRY_RUN" -eq 0 ]]; then
  [[ "$(id -u)" -eq 0 ]] || die "run this as root (sudo $0)"
fi

have() { command -v "$1" >/dev/null 2>&1; }

resolve_user() {
  if [[ -n "$TARGET_USER" ]]; then
    printf '%s' "$TARGET_USER"
  elif [[ -n "${SUDO_USER:-}" && "${SUDO_USER}" != "root" ]]; then
    printf '%s' "$SUDO_USER"
  elif id pi >/dev/null 2>&1; then
    printf 'pi'
  fi
}

# ----------------------------------------------------------------- setup ---
UDEV_CONTENT='# Managed by CZHax (scripts/setup-hydra-rf.sh).
# Allow members of gpio/spi to power the Cap-Bus HAT rail and access SPI/GPIO.
SUBSYSTEM=="leds", KERNEL=="ext_5v_out|ext_usb_gpio_fun|grove_5v_out|grove_fun", ACTION=="add|change", RUN+="/bin/chgrp gpio /sys%p/brightness", RUN+="/bin/chmod 0664 /sys%p/brightness"
SUBSYSTEM=="spidev", GROUP="spi", MODE="0660"
SUBSYSTEM=="gpio", KERNEL=="gpiochip*", GROUP="gpio", MODE="0660"
'

if [[ "$DRY_RUN" -eq 1 ]]; then
  log "(dry run) would ensure dtparam=spi=on in $CONFIG_TXT (if present)"
  printf '\n--- %s (0644) ---\n%s' "$UDEV_FILE" "$UDEV_CONTENT"
  u="$(resolve_user || true)"
  [[ -n "$u" ]] && log "(dry run) would add user '$u' to groups: spi, gpio"
  [[ "$SKIP_CHECK" -eq 0 ]] && log "(dry run) would run $PROBE_PY --rx and ask before --tx"
  exit 0
fi

# 1. Ensure SPI is enabled in config.txt and spidev module is loaded.
if [[ -f "$CONFIG_TXT" ]]; then
  if grep -Eq '^[[:space:]]*dtparam=spi=on' "$CONFIG_TXT"; then
    log "SPI already enabled in $CONFIG_TXT"
  elif grep -Eq '^[[:space:]]*#?[[:space:]]*dtparam=spi=' "$CONFIG_TXT"; then
    sed -i -E 's/^[[:space:]]*#?[[:space:]]*dtparam=spi=.*/dtparam=spi=on/' "$CONFIG_TXT"
    log "enabled dtparam=spi=on in $CONFIG_TXT (reboot required if spidev is absent)"
  else
    printf '\ndtparam=spi=on\n' >> "$CONFIG_TXT"
    log "appended dtparam=spi=on to $CONFIG_TXT (reboot required if spidev is absent)"
  fi

  HYDRA_DTS="${HERE}/hydra-rf/czhax-hydra-rf.dts"
  HYDRA_DTBO="/boot/firmware/overlays/czhax-hydra-rf.dtbo"
  if [[ -f "$HYDRA_DTS" && -d /boot/firmware/overlays ]] && have dtc; then
    dtc -@ -I dts -O dtb -o "$HYDRA_DTBO" "$HYDRA_DTS" 2>/dev/null || true
    if ! grep -Eq '^[[:space:]]*dtoverlay=czhax-hydra-rf' "$CONFIG_TXT"; then
      printf 'dtoverlay=czhax-hydra-rf\n' >> "$CONFIG_TXT"
      log "enabled dtoverlay=czhax-hydra-rf in $CONFIG_TXT (reboot required for kernel CS)"
    fi
  fi
fi

if [[ ! -e /dev/spidev0.1 ]] && have modprobe; then
  modprobe spidev 2>/dev/null || true
fi

# 2. Install udev rule and fix live permissions on the HAT rail LEDs.
if [[ -f "$UDEV_FILE" ]] && diff -q <(printf '%s' "$UDEV_CONTENT") "$UDEV_FILE" >/dev/null 2>&1; then
  log "unchanged: $UDEV_FILE"
else
  printf '%s' "$UDEV_CONTENT" > "$UDEV_FILE"
  chmod 0644 "$UDEV_FILE"
  log "wrote: $UDEV_FILE"
fi

if have udevadm; then
  udevadm control --reload-rules || true
  udevadm trigger --subsystem-match=leds --subsystem-match=spidev --subsystem-match=gpio || true
fi

for led in /sys/class/leds/ext_5v_out/brightness /sys/class/leds/ext_usb_gpio_fun/brightness; do
  if [[ -e "$led" ]]; then
    chgrp gpio "$led" 2>/dev/null || true
    chmod 0664 "$led" 2>/dev/null || true
  fi
done

# 3. Ensure target user is in spi + gpio groups.
u="$(resolve_user || true)"
if [[ -n "$u" ]] && id "$u" >/dev/null 2>&1; then
  usermod -aG spi,gpio "$u" 2>/dev/null || true
  log "ensured '$u' is in groups: spi, gpio"
fi

# 4. Ensure python3-spidev and gpiod are present for probe.py.
if ! python3 -c 'import spidev' >/dev/null 2>&1; then
  if have apt-get; then
    log "installing python3-spidev and gpiod"
    apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends python3-spidev gpiod
  else
    warn "python3-spidev missing; probe self-check may fail"
  fi
fi

if [[ "$SKIP_CHECK" -eq 1 ]]; then
  log "setup complete (--no-check)"
  exit 0
fi

# ------------------------------------------------------------- self-check ---
[[ -f "$PROBE_PY" ]] || die "probe.py not found at $PROBE_PY"

if [[ ! -e /dev/spidev0.1 ]]; then
  warn "/dev/spidev0.1 is missing — reboot if SPI was just enabled, then run:"
  warn "  sudo python3 $PROBE_PY --rx"
  exit 0
fi

if [[ ! -e /sys/class/leds/ext_5v_out/brightness ]]; then
  warn "ext_5v_out LED not found — apply CardputerZero dtoverlays first (install.sh --cardputer)"
  exit 0
fi

if [[ -r /sys/class/leds/ext_usb_gpio_fun/brightness ]]; then
  mux="$(cat /sys/class/leds/ext_usb_gpio_fun/brightness 2>/dev/null || echo 0)"
  if [[ "$mux" != "0" ]]; then
    log "switching ext_usb_gpio_fun=0 (GPIO mode) before probing"
    echo 0 > /sys/class/leds/ext_usb_gpio_fun/brightness
  fi
fi

log "running receive-only Hydra RF self-check (CC1101 + nRF24L01+)"
python3 "$PROBE_PY" --rx

if [[ "$TX_MODE" == "never" ]]; then
  log "receive-only self-check passed (--no-tx)"
  exit 0
fi

cat <<'EOF'

==============================================================================
WARNING: RADIO TRANSMIT SELF-CHECK
==============================================================================
The next check transmits minimal low-power test packets:
  - CC1101:   1x 16-byte frame at ~ -30 dBm on 433.500 MHz
  - nRF24L01+: 2x 16-byte frames at PA_MIN (-18 dBm) on ch 75 (2475 MHz)

Before continuing:
  1. Screw BOTH antennas onto the Hydra RF cap (sub-GHz + 2.4 GHz). Never
     transmit into an open/unloaded PA output.
  2. Move to an area with no nearby 433 MHz or 2.4 GHz radios you could
     disrupt, and confirm operation is permitted in your region.
==============================================================================
EOF

do_tx=0
if [[ -r /dev/tty && -w /dev/tty ]]; then
  printf 'Run the low-power TX self-check now? [y/N] ' >/dev/tty
  read -r ans </dev/tty || ans=""
  if [[ "${ans,,}" == "y" ]]; then
    do_tx=1
  fi
elif [[ "$TX_MODE" == "explicit" ]]; then
  do_tx=1
fi

if [[ "$do_tx" -eq 1 ]]; then
  log "running low-power TX self-check (antennas confirmed)"
  python3 "$PROBE_PY" --tx
  log "Hydra RF setup and full RX/TX self-check passed"
else
  log "TX self-check skipped; RX-only check passed"
  log "Run later (with antennas attached): sudo python3 $PROBE_PY --tx"
fi
