#!/usr/bin/env bash
# ==============================================================================
# CZHax — Wi-Fi chipset profiles and fixes
# ==============================================================================
# One script, one menu, several tested chipsets. Each profile knows its driver,
# the USB vendor:product pairs worth pinning, and the chip-specific fix that
# makes captures stable.
#
#   rtl8811au   RTL8811AU / RTL8821AU on in-tree rtw88     (bench-verified)
#   rtl8812au   RTL8812AU / RTL8814AU on in-tree rtw88     (same rtw88 knobs)
#   mt7921au    MediaTek MT7921AU (mt7921u)                (in-tree)
#   ath9k_htc   Atheros AR9271 / AR7010 (ath9k_htc)        (in-tree)
#   rt2800usb   Ralink RT5370 / RT3070 (rt2800usb)         (in-tree)
#   bcm43439    onboard CYW43439; firmware is handled by install.sh --nexmon
#
# Options:
#   --powersave     disable NetworkManager/mac80211 power save (default on)
#   --no-powersave  leave power save alone
#   --autosuspend   pin USB power/control=on for the chipset's IDs (default on)
#   --no-autosuspend
#   --verify        print monitor-mode capability for the chipset (default on)
#   --injection     create a monitor interface and run aireplay-ng --test
#   --list          print the chipset table and exit
#   --now           reload the driver / udev / NetworkManager immediately
#   --dry-run       print the files that would be written
#
# See docs/wifi/rtl8811au.md for the bench measurements behind the rtw88 knobs.
# ==============================================================================

set -euo pipefail

CHIPSET="rtl8811au"
DO_POWERSAVE=1
DO_AUTOSUSPEND=1
DO_VERIFY=1
DO_INJECTION=0
APPLY_NOW=0
DRY_RUN=0

MODPROBE_FILE="/etc/modprobe.d/czhax-wifi.conf"
UDEV_FILE="/etc/udev/rules.d/99-czhax-wifi-usb.rules"
NM_FILE="/etc/NetworkManager/conf.d/99-czhax-wifi.conf"

log()  { printf '[cz-wifi] %s\n' "$*"; }
warn() { printf '[cz-wifi] WARNING: %s\n' "$*" >&2; }
die()  { printf '[cz-wifi] ERROR: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Usage: setup-wifi-adapter.sh [--chipset <id>] [options]

Chipsets:
  rtl8811au   RTL8811AU/8821AU (rtw88, bench-verified)
  rtl8812au   RTL8812AU/8814AU (rtw88)
  mt7921au    MediaTek MT7921AU (mt7921u)
  ath9k_htc   Atheros AR9271/AR7010 (ath9k_htc)
  rt2800usb   Ralink RT5370/RT3070 (rt2800usb)
  bcm43439    onboard CYW43439 (use install.sh --nexmon for firmware)

Options:
  --powersave / --no-powersave       disable mac80211 power save (default: on)
  --autosuspend / --no-autosuspend   pin USB power (default: on)
  --verify / --no-verify             report monitor-mode capability (default: on)
  --injection                        run aireplay-ng --test on a monitor iface
  --list                             show the chipset table
  --now                              apply without rebooting
  --dry-run                          print files instead of writing them
  -h, --help                         this help
EOF
}

have() { command -v "$1" >/dev/null 2>&1; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --chipset) CHIPSET="${2:-}"; [[ -n "$CHIPSET" ]] || die "--chipset needs an id"; shift 2 ;;
    --powersave) DO_POWERSAVE=1; shift ;;
    --no-powersave) DO_POWERSAVE=0; shift ;;
    --autosuspend) DO_AUTOSUSPEND=1; shift ;;
    --no-autosuspend) DO_AUTOSUSPEND=0; shift ;;
    --verify) DO_VERIFY=1; shift ;;
    --no-verify) DO_VERIFY=0; shift ;;
    --injection) DO_INJECTION=1; shift ;;
    --now) APPLY_NOW=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    --list) usage; exit 0 ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1 (try --help)" ;;
  esac
done

# ---------------------------------------------------------- chipset table ---
chip_label() {
  case "$1" in
    bcm43439)  echo "onboard CYW43439 (nexmon monitor+injection; bench-verified)" ;;
    rtl8811au) echo "RTL8811AU/RTL8821AU (rtw88; bench-verified)" ;;
    rtl8812au) echo "RTL8812AU/RTL8814AU (rtw88)" ;;
    mt7921au)  echo "MediaTek MT7921AU (mt7921u)" ;;
    ath9k_htc) echo "Atheros AR9271/AR7010 (ath9k_htc)" ;;
    rt2800usb) echo "Ralink RT5370/RT3070 (rt2800usb)" ;;
    *) return 1 ;;
  esac
}

chip_drivers() {
  case "$1" in
    rtl8811au) echo "rtw88_8821au rtw88_core" ;;
    rtl8812au) echo "rtw88_8812au rtw88_core" ;;
    mt7921au)  echo "mt7921u mt7921_common mt76" ;;
    ath9k_htc) echo "ath9k_htc" ;;
    rt2800usb) echo "rt2800usb rt2800lib" ;;
    bcm43439)  echo "brcmfmac" ;;
  esac
}

chip_usb_ids() {
  case "$1" in
    rtl8811au) echo "2357:011e 0bda:a811 0bda:c811 0bda:8821" ;;
    rtl8812au) echo "0bda:8812 0bda:881a 0bda:8813 0bda:8814" ;;
    mt7921au)  echo "0e8d:7961 0e8d:0608" ;;
    ath9k_htc) echo "0cf3:9271 0409:0249 0cf3:9271" ;;
    rt2800usb) echo "148f:5370 148f:3070 148f:5572" ;;
    *) echo "" ;;
  esac
}

chip_modprobe() {
  case "$1" in
    rtl8811au|rtl8812au)
      echo "# rtw88: deep leisure power save parks the chip too aggressively on USB.
options rtw88_core disable_lps_deep=1"
      ;;
    mt7921au)
      echo "# mt7921u: keep runtime PM conservative; the udev rule pins power on.
# (no driver option is required on kernel >= 6.6)"
      ;;
    ath9k_htc|rt2800usb)
      echo "# $1: in-tree driver, no module option required."
      ;;
    *)
      echo "# no module option required"
      ;;
  esac
}

[[ -n "$(chip_label "$CHIPSET")" ]] || die "unknown chipset '$CHIPSET' (try --list)"

if [[ "$DO_INJECTION" -eq 1 ]]; then
  [[ "$(id -u)" -eq 0 ]] || die "injection test needs root"
  have aireplay-ng || die "aireplay-ng not installed (install aircrack-ng)"
fi
[[ "$(id -u)" -eq 0 || "$DRY_RUN" -eq 1 ]] || die "run this as root (sudo $0)"

log "chipset: $CHIPSET — $(chip_label "$CHIPSET")"

# -------------------------------------------------------------- detection ---
DRIVER=""
for m in $(chip_drivers "$CHIPSET"); do
  if [[ -d "/sys/module/$m" ]] || modinfo "$m" >/dev/null 2>&1; then
    DRIVER="$m"
    break
  fi
done
if [[ -z "$DRIVER" ]]; then
  warn "driver for $CHIPSET is not available on this kernel"
else
  log "driver: $DRIVER (kernel $(uname -r))"
fi

IFACE=""
if have iw; then
  IFACE="$(iw dev 2>/dev/null | awk '/Interface/{print $2}' | head -n1 || true)"
fi

# ------------------------------------------------------------------ files ---
write_file() { # write_file <path> <content> <perm>
  local path="$1" content="$2" perm="${3:-644}"
  if [[ "$DRY_RUN" -eq 1 ]]; then
    printf '\n--- %s (%s) ---\n%s\n' "$path" "$perm" "$content"
    return
  fi
  if [[ -f "$path" ]] && diff -q <(printf '%s\n' "$content") "$path" >/dev/null 2>&1; then
    log "unchanged: $path"
    return
  fi
  printf '%s\n' "$content" > "$path"
  chmod "$perm" "$path"
  log "wrote: $path"
}

if [[ "$CHIPSET" == "bcm43439" ]]; then
  log "onboard BCM43439 firmware is installed by 'install.sh --nexmon'"
else
  write_file "$MODPROBE_FILE" "# Managed by CZHax (scripts/setup-wifi-adapter.sh).
$(chip_modprobe "$CHIPSET")"
fi

if [[ "$DO_AUTOSUSPEND" -eq 1 ]]; then
  {
    echo "# Managed by CZHax (scripts/setup-wifi-adapter.sh)."
    echo "# Keep $CHIPSET adapters powered across the whole capture session."
    for id in $(chip_usb_ids "$CHIPSET"); do
      vendor="${id%%:*}"
      product="${id##*:}"
      echo "ACTION==\"add\", SUBSYSTEM==\"usb\", ATTR{idVendor}==\"$vendor\", ATTR{idProduct}==\"$product\", TEST==\"power/control\", ATTR{power/control}=\"on\", ATTR{power/autosuspend}=\"-1\""
    done
  } > /tmp/.czhax-udev.$$
  UDEV_CONTENT="$(cat /tmp/.czhax-udev.$$)"
  rm -f /tmp/.czhax-udev.$$
  write_file "$UDEV_FILE" "$UDEV_CONTENT"
else
  log "USB autosuspend pin skipped"
fi

if [[ "$DO_POWERSAVE" -eq 1 && -d /etc/NetworkManager ]]; then
  install -d /etc/NetworkManager/conf.d 2>/dev/null || true
  write_file "$NM_FILE" "# Managed by CZHax (scripts/setup-wifi-adapter.sh).
# mac80211 power save off: it adds latency and drops the first packets of a burst.
[connection]
wifi.powersave = 2"
else
  log "power-save drop-in skipped"
fi

[[ "$DRY_RUN" -eq 1 ]] && { printf '\n(dry run, nothing written)\n'; exit 0; }

# ----------------------------------------------------------------- verify ---
verify_monitor() {
  if ! have iw; then
    warn "iw not installed; cannot verify monitor mode"
    return
  fi
  local found=0
  while read -r phy; do
    [[ -n "$phy" ]] || continue
    found=1
    if iw phy "$phy" info | grep -q '\* monitor'; then
      log "verified: $phy advertises monitor mode"
    else
      warn "$phy does not advertise monitor mode (firmware/driver update needed)"
    fi
  done < <(iw dev 2>/dev/null | awk '/phy#/{print "phy"$2}' | sort -u)
  [[ "$found" -eq 1 ]] || warn "no wireless PHY found"
}

if [[ "$DO_VERIFY" -eq 1 ]]; then
  verify_monitor
fi

run_injection_test() {
  have iw && have ip || die "iw/ip required for the injection test"
  [[ -n "$IFACE" ]] || die "no wireless interface found"
  local mon="czmon0"
  log "creating $mon on $IFACE"
  iw dev "$IFACE" interface add "$mon" type monitor 2>/dev/null || die "could not create monitor interface"
  ip link set "$mon" up
  trap 'ip link set "'"$mon"'" down 2>/dev/null; iw dev "'"$mon"'" del 2>/dev/null; trap - EXIT' EXIT
  log "running 'aireplay-ng --test $mon' for 15s (normal driver TX power)"
  timeout 15 aireplay-ng --test "$mon" || true
}

if [[ "$DO_INJECTION" -eq 1 ]]; then
  run_injection_test
fi

# ----------------------------------------------------------------- reload ---
if [[ "$APPLY_NOW" -eq 1 ]]; then
  log "reloading udev rules"
  udevadm control --reload-rules || true
  udevadm trigger --subsystem-match=usb || true

  if [[ "$CHIPSET" == "rtl8811au" || "$CHIPSET" == "rtl8812au" ]]; then
    log "reloading $DRIVER"
    for dev in /sys/bus/usb/drivers/"$DRIVER"/*:*/; do
      [[ -e "$dev" ]] || continue
      iface="$(basename "$dev")"
      echo "$iface" > /sys/bus/usb/drivers/"$DRIVER"/unbind 2>/dev/null || true
    done
    sleep 1
    for _pass in 1 2 3; do
      loaded="$(lsmod | awk '$1 ~ /^rtw88_/ {print $1}')"
      [[ -z "$loaded" ]] && break
      for m in $loaded; do modprobe -r "$m" 2>/dev/null || true; done
      sleep 1
    done
    modprobe "$DRIVER" 2>/dev/null || warn "could not reload $DRIVER, a reboot will apply it"
    if [[ -r /sys/module/rtw88_core/parameters/disable_lps_deep ]]; then
      if [[ "$(cat /sys/module/rtw88_core/parameters/disable_lps_deep)" == "Y" ]]; then
        log "verified: rtw88_core.disable_lps_deep=Y"
      else
        warn "disable_lps_deep is still N — reboot to apply the new module options"
      fi
    fi
  fi

  if have nmcli; then
    log "reloading NetworkManager"
    nmcli general reload conf >/dev/null 2>&1 || systemctl reload NetworkManager || true
  fi
else
  log "run with --now to apply without rebooting, or reboot to pick it up"
fi
