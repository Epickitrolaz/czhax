#!/usr/bin/env bash
# ==============================================================================
# CZHax — RTL8811AU / RTL8821AU USB adapter hardening
# ==============================================================================
# The in-tree rtw88 driver on kernel >= 6.14 already does monitor mode and frame
# injection, so there is no out-of-tree driver to install. What is left to fix
# is chip power management and the USB autosuspend policy, which is what makes
# long captures and injection bursts flaky.
#
#   1. rtw88_core: disable deep leisure power save (missed beacons, dead RX)
#   2. usbcore:    autosuspend off, so the adapter is never suspended mid-capture
#   3. udev:       pin the known adapter's power/control=on at every hotplug
#   4. NetworkManager: wifi.powersave=2 (off) for every wireless profile
#
# Takes effect at the next boot. Pass --now to unbind/rebind the adapter and
# reload NetworkManager immediately instead of rebooting.
#
# See docs/wifi/rtl8811au.md for the measurements behind each knob.
# ==============================================================================

set -euo pipefail

APPLY_NOW=0
DRY_RUN=0

MODPROBE_FILE="/etc/modprobe.d/czhax-rtw88.conf"
UDEV_FILE="/etc/udev/rules.d/99-czhax-wifi-usb.rules"
NM_FILE="/etc/NetworkManager/conf.d/99-czhax-wifi.conf"

log()  { printf '[cz-wifi] %s\n' "$*"; }
warn() { printf '[cz-wifi] WARNING: %s\n' "$*" >&2; }
die()  { printf '[cz-wifi] ERROR: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Usage: setup-wifi-adapter.sh [options]

Options:
  --now        reload the driver and NetworkManager instead of waiting for a reboot
  --dry-run    print the files that would be written and exit
  -h, --help   this help

No out-of-tree driver is installed. The in-tree rtw88 stack on kernel >= 6.14
supports monitor mode and injection; this script only fixes power management.
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --now) APPLY_NOW=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1 (try --help)" ;;
  esac
done

[[ "$(id -u)" -eq 0 ]] || die "run this as root (sudo $0)"

have() { command -v "$1" >/dev/null 2>&1; }

# ------------------------------------------------------------- detection ---
DRIVER=""
for m in rtw88_8821au rtw88_8822bu rtw88_8821cu rtw88_8812au rtw88_8814au rtw88_8703b; do
  if [[ -d "/sys/module/$m" ]] || modinfo "$m" >/dev/null 2>&1; then
    DRIVER="$m"
    break
  fi
done

if [[ -z "$DRIVER" ]]; then
  warn "no rtw88 USB driver found on this system"
  warn "this script is for Realtek RTL8811AU/RTL8821AU class adapters; nothing to tune"
else
  log "found $DRIVER"
fi

if have uname; then
  log "kernel $(uname -r)"
fi

# ------------------------------------------------------------------ files ---
MODPROBE_CONTENT='# Managed by CZHax (scripts/setup-wifi-adapter.sh).
#
# rtw88: deep leisure power save parks the chip too aggressively. On USB parts
# this shows up as missed beacons and long stalls after an idle period.
options rtw88_core disable_lps_deep=1

# NOTE: usbcore is built into the Raspberry Pi kernel, so a module option here
# is ignored. USB autosuspend is handled by the udev rule instead. If you want
# the global default changed as well, add this to the kernel command line:
#     usbcore.autosuspend=-1
'

UDEV_CONTENT='# Managed by CZHax (scripts/setup-wifi-adapter.sh).
# Keep Realtek USB Wi-Fi adapters powered across the whole capture session.
# 2357:011e = TP-Link Archer T2U Nano (RTL8811AU), the module the CardputerZero
# CZHax builds are validated with. Add more lines for other adapters.
ACTION=="add", SUBSYSTEM=="usb", ATTR{idVendor}=="2357", ATTR{idProduct}=="011e", TEST=="power/control", ATTR{power/control}="on", ATTR{power/autosuspend}="-1"
ACTION=="add", SUBSYSTEM=="usb", ATTR{idVendor}=="0bda", ATTR{idProduct}=="a811", TEST=="power/control", ATTR{power/control}="on", ATTR{power/autosuspend}="-1"
'

NM_CONTENT='# Managed by CZHax (scripts/setup-wifi-adapter.sh).
# Mac80211 power save is off for every wireless profile: it adds latency and
# drops the first packets of a burst on the RTL8811AU.
[connection]
wifi.powersave = 2
'

write_file() { # write_file <path> <content> <perm>
  local path="$1" content="$2" perm="${3:-644}"
  if [[ "$DRY_RUN" -eq 1 ]]; then
    printf '\n--- %s (%s) ---\n%s' "$path" "$perm" "$content"
    return
  fi
  if [[ -f "$path" ]] && diff -q <(printf '%s' "$content") "$path" >/dev/null 2>&1; then
    log "unchanged: $path"
    return
  fi
  printf '%s' "$content" > "$path"
  chmod "$perm" "$path"
  log "wrote: $path"
}

write_file "$MODPROBE_FILE" "$MODPROBE_CONTENT" 644
write_file "$UDEV_FILE" "$UDEV_CONTENT" 644

if [[ -d /etc/NetworkManager ]]; then
  install -d /etc/NetworkManager/conf.d
  write_file "$NM_FILE" "$NM_CONTENT" 644
else
  warn "NetworkManager not installed, skipping the powersave drop-in"
fi

[[ "$DRY_RUN" -eq 1 ]] && { printf '\n(dry run, nothing written)\n'; exit 0; }

# ----------------------------------------------------------------- reload ---
if [[ "$APPLY_NOW" -eq 1 ]]; then
  log "reloading udev rules"
  udevadm control --reload-rules || true
  udevadm trigger --subsystem-match=usb || true

  log "reloading rtw88"
  # Unbind every interface of every rtw88 adapter, then unload the whole stack.
  # modprobe -r on the leaf module alone leaves rtw88_core resident, and then
  # the new parameters are silently not applied.
  for dev in /sys/bus/usb/drivers/"$DRIVER"/*:*/; do
    [[ -e "$dev" ]] || continue
    iface="$(basename "$dev")"
    log "  unbinding $iface"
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
  sleep 2

  if [[ -r /sys/module/rtw88_core/parameters/disable_lps_deep ]]; then
    if [[ "$(cat /sys/module/rtw88_core/parameters/disable_lps_deep)" == "Y" ]]; then
      log "verified: rtw88_core.disable_lps_deep=Y"
    else
      warn "disable_lps_deep is still N — reboot to apply the new module options"
    fi
  fi

  if have nmcli; then
    log "reloading NetworkManager"
    nmcli general reload conf >/dev/null 2>&1 || systemctl reload NetworkManager || true
  fi

  log "done — verify with: iw dev; cat /sys/module/rtw88_core/parameters/disable_lps_deep"
else
  log "run with --now to apply without rebooting, or reboot to pick it up"
fi
