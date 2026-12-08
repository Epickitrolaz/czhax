# RTL8811AU USB adapter — monitor mode, injection and stability

Bench notes for the TP-Link Archer T2U Nano (`2357:011e`) on the CardputerZero,
taken on a CardputerZero (CM0, Raspberry Pi OS, kernel
`6.18.60+rpt-rpi-v8`). Everything marked **measured** was run on that machine;
everything marked **inferred** is reasoning, not a test result.

```
Bus 001 Device 004: ID 2357:011e TP-Link AC600 wireless Realtek RTL8811AU [Archer T2U Nano]
  hub 1-1: 05e3:0610 Genesys Logic 4-port  (dwc2 host controller on the CM0)
```

## TL;DR

The "unstable, no monitor mode, no injection" reputation is **out of date for
this kernel**. On 6.18 the in-tree `rtw88` stack does monitor mode *and* injects
frames. What is actually broken is narrower:

| Claim | Reality on this unit |
| --- | --- |
| "No monitor mode" | **False.** `monitor` is advertised and works on 2.4 and 5 GHz. |
| "No injection" | **False.** `aireplay-ng --test` reports `Injection is working!` repeatedly, 2.4 GHz ch1 and 5 GHz ch36. |
| "Unstable" | **Partly true.** `failed to get tx report from firmware` storms appear under monitor-mode TX; station mode was clean (0/6500 packets lost). |
| "Can't change channel while capturing" | **True, and this is the real blocker** — see below. |

The single defect that actually breaks a CZHax-style workflow is that a monitor
interface **cannot change channel while the same PHY has an associated managed
interface**:

```
$ iw dev wlan1 interface add mon0 type monitor
$ iw dev mon0 set channel 6
command failed: Device or resource busy (-16)
```

`wlan1` stays associated, so `mon0` is pinned to the AP's channel and a channel
hop is silently impossible. Bring the managed link down first and it hops fine.

## What was measured

Injection (monitor vif, managed vif down):

```
$ iw dev wlan1 interface add mon0 type monitor && ip link set mon0 up
$ iw dev mon0 set channel 1
$ aireplay-ng --test mon0
  Injection is working!
  Found 2 APs
  5C:7B:5C:46:E7:A8 - channel: 1 - 'M&P24'   30/30 100%
  5C:7B:5C:46:E7:AB - channel: 1 - ''        29/30  96%

$ iw dev mon0 set channel 36
$ aireplay-ng --test mon0
  Injection is working!
```

Note the second run reported `Injection is working!` but `Found 0 APs` — the
frame went out, nothing was listening on that channel. `ch149` gave `No Answer`
because `cfg80211.ieee80211_regdom=PL` does not permit it; that is regulatory,
not a driver fault.

Receive (hopped `airodump-ng --band abg` for 75 s): APs seen on channels 1, 13,
36 and 50, including 80 MHz VHT beacons. RX is healthy.

Station mode, 1500 ICMP at 50 Hz, `wlan1` associated:

```
1500 packets transmitted, 1500 received, 0% packet loss
rtt min/avg/max/mdev = 1.096/10.429/138.621/22.903 ms
```

Repeat runs with the same AP gave 2.7–2.9 ms average. The 138 ms outlier is the
AP, not the adapter. Power save on vs off made no measurable difference at this
distance (2.83 vs 2.75 ms average) — it is still worth disabling, but it is not
the cause of the instability.

Log noise under sustained monitor TX:

```
rtw88_8821au 1-1.2:1.0: failed to get tx report from firmware
```

Rate is workload dependent: 2 warnings in 36 s of `aireplay-ng --test`, but 23
during a 5-round test that included 5 GHz channel changes. `disable_lps_deep=1`
did not change it (1 vs 2 warnings in 36 s — noise). TX still succeeds while
the message is being printed, so it is **cosmetic but real**: it means the
firmware did not hand back a TX report for a frame that was injected, which is
expected because injected frames are not tracked by the driver's rate-control
bookkeeping.

## Root causes, in order of what actually hurts

1. **PHY-wide channel context.** monitor + associated managed vif = channel
   locked. Any tool that hops channels must own the PHY (bring the managed link
   down, or use a second adapter).
2. **USB power management.** `usbcore.autosuspend=2` with per-device
   `power/control=on` — one autosuspend decision away from a mid-capture
   suspend. The adapter also shares a hub with the USB Ethernet chip.
3. **Deep LPS.** `rtw88_core.disable_lps_deep` defaults to `N`. Deep leisure
   power save parks the chip aggressively and is a known source of missed
   beacons/first-packet loss on `rtw88_usb`.
4. **Firmware TX-report starvation** in monitor mode (the log above). No
   parameter fixes it; it is a driver bookkeeping limitation.
5. **Out-of-tree driver is no longer the answer.** `morrownr/8821au-20210708`
   now opens with: *"An updated standards compliant (mac80211), in-kernel
   driver ... as of kernel 6.14 is of good quality. If your distro uses kernel
   6.14 or later, there is no need to install this driver."* On 6.18 the
   out-of-tree Realtek driver would be a downgrade: no mac80211, its own
   cfg80211 shim, and no API updates past 6.14.

## The fix that ships here

`scripts/setup-wifi-adapter.sh` (also `sudo ./install.sh --wifi`) applies the
parts that are actually worth changing:

| File | Effect |
| --- | --- |
| `/etc/modprobe.d/czhax-rtw88.conf` | `options rtw88_core disable_lps_deep=1` |
| `/etc/udev/rules.d/99-czhax-wifi-usb.rules` | `power/control=on`, `power/autosuspend=-1` for `2357:011e` (and `0bda:a811`) at hotplug |
| `/etc/NetworkManager/conf.d/99-czhax-wifi.conf` | `wifi.powersave = 2` (off) for every Wi-Fi profile |

`usbcore` is **built into** the Raspberry Pi kernel (`modules.builtin` matches
it), so an `options usbcore ...` line in `modprobe.d` is silently ignored. The
udev rule is what actually pins the adapter on. To change the *global* default
as well, add `usbcore.autosuspend=-1` to the kernel command line.

After applying on the unit: `disable_lps_deep=Y`, `power_save: off`,
`wlan1` re-associated by itself, and `aireplay-ng --test` still reported
`Injection is working!` on ch1 and ch36.

One false negative to know about: `aireplay-ng --test` broadcasts probe
requests and waits for *answers*. On a channel with no AP (ch6 here, ch149 in
`PL`) it prints `No Answer... Found 0 APs` even though the frame was
transmitted. Only treat that message as an injection failure when the channel
actually has an AP that should reply.

## Operational rules that matter more than the tuning, and that the UI code should
enforce:

- **A monitor run owns the adapter.** Take `wlan1` down before creating `mon0`,
  and put it back afterwards. `internal/wifi/pentest.go` already drops to a
  dedicated monitor path; keep it that way and never hop while associated.
- **Stay in the regulatory domain.** `ch149` legitimately refuses to transmit in
  `PL`. Treat `No Answer` on an out-of-domain channel as "not permitted", not
  "injection broken".
- **Expect the TX-report log.** Do not surface it as an error in the TUI; it is
  the normal signature of injecting on `rtw88`.

## If it still is not good enough

`rtw88` will not grow proper per-frame TX reporting for injected frames. If a
project needs guaranteed injection behaviour (retry control, tight deauth loops,
radiotap TX injection with `aireplay-ng -2` ARP replay), the reliable route is
the radio, not the driver:

- **MT7921AU** (`mt7921u`, in-tree `mt76`) — best supported 802.11ax USB option;
  monitor + injection fully in mac80211.
- **MT7612U** (`mt76x2u`) — 2-stream AC, well understood, in-tree.
- **AR9271** (`ath9k_htc`) — oldest, slowest, but the most predictable injector
  in existence; the reference device for `aireplay-ng`.

Keep the RTL8811AU for scanning and association; it is fine at that.
