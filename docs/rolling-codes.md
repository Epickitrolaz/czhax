# Rolling-code protocols

CZHax decodes and re-transmits the dynamic Sub-GHz protocols that Flipper Zero
supports through its official protocol registry plus the extra dynamic protocols
shipped by custom firmware distributions (Unleashed/Momentum lineage). The
registry currently contains 21 protocols. The implementation lives in
[`internal/subghz/rolling`](../internal/subghz/rolling) and is wired into the
`Play` tab through the decode inspector.

## Supported protocols

| Protocol | Bits | Modulation | Read fields | Emulation |
| --- | --- | --- | --- | --- |
| Somfy Telis | 56 | OOK 433.92 | serial, button, counter, CRC | **roll** |
| Somfy Keytis | 80 | OOK 433.92 | serial, button, counter, press-duration counter | **roll** |
| Nice FloR-S / Nice One | 52 (+20) | OOK 433.92 | parcel key (payload encrypted) | replay |
| CAME Atomo | 62 | OOK 433.92 | parcel counter, payload (rainbow table) | replay |
| Alutech AT-4N | 64 + 8 CRC | OOK 433.92 | payload + CRC (rainbow table) | replay |
| KingGates Stylo4k | 89 | OOK 433.92 | serial, button, fix/hop | replay |
| FAAC SLH | 64 | OOK 433.92 | serial, button, fix/hop | replay |
| iDo 117/111 | 48 | OOK 433.92 | serial, button, fix/hop | replay |
| Star Line | 64 | OOK 433.92 | serial, button, fix/hop | replay |
| Hay21 | 21 | OOK 433.92 | button, serial, 4-bit counter | **roll** |
| KIA Seed | 61 | 2-FSK 433.92 | serial, button, counter | replay |
| Scher-Khan (MAGIC CODE) | 35 / 51 / … | 2-FSK 433.92 | serial, button, counter (51-bit) | **roll** |
| Security+ 1.0 | 42 | OOK 315 | fixed, rolling counter, id/button | **roll** |
| Security+ 2.0 | 62 | OOK 315 | fixed, 28-bit rolling counter | **roll** |
| KeeLoq (HCS) | 64 (+2 status) | OOK 315/433/868 | serial, button, fix/hop | replay |
| Phoenix V2 | 52 | OOK 433.92 | serial, button, encrypted counter | **roll** |
| Prastel | 42 | OOK 433.92 | serial, button, counter | **roll** |
| Ditec GOL4 | 54 | OOK 433.92 | serial, button, counter | **roll** |
| Jarolift | 72 | OOK 433.92 | serial, button, KeeLoq fix/hop | replay |
| Beninca ARC | 128 | OOK 433.92 | encrypted payload | replay |
| BelKorn | 118 | OOK 433.92 | serial, button, counter | replay |

`roll` means CZHax can build a new valid frame from a saved key and advance the
counter. `replay` means the frame is rebuilt bit-for-bit: that is what the
handheld itself does for protocols whose counter is encrypted without the
manufacturer material.

## Decoding

Each decoder is a Go port of the Flipper protocol state machine (timing
tolerance, sync/preamble handling, Manchester/ternary symbols and bounds), not
a heuristic classifier. The regression suite runs the decoders against excerpts
of the Flipper firmware decoder test captures in
[`internal/subghz/testdata/rolling`](../internal/subghz/testdata/rolling), as
well as self-generated round trips.

Raw captures and saved Flipper key files both feed the same path:

- `Protocol: RAW` files are auto-detected by trying the dynamic decoders.
- `Protocol: <name>` key files restore the frame from `Key`, plus `Data`,
  `CRC` and `Secplus_packet_1` where the protocol writes them.

## Emulating

In `Play` → open a `.sub` file → `i` / `Enter` on a key file opens the decode
inspector. Press `e` to arm emulation, then `y` to transmit with the
confirmation gate. TX power defaults to `-30 dBm` and can be raised with
`p`/`←→` on the detail screen or directly in the confirmation dialog. The inspector shows the decoded serial,
button and counter plus the emulation mode.

- **Rolling protocols** advance the counter once per `e` press where the
  protocol exposes it.
- **Replay protocols** retransmit the saved frame unchanged. Many receivers
  accept this only if their own counter is behind, which is the same limitation
  as the handheld.
- **Encrypted payloads** (CAME Atomo, Nice, Alutech, KingGates, FAAC SLH, iDo,
  Star Line, KeeLoq) are decoded as far as the clear fields allow. CZHax does
  not ship the manufacturers' rainbow tables or KeeLoq key store; a saved key
  is still useful for replay and for analysis.
- Somfy Keytis key files do not store the press-duration counter, so generated
  Keytis frames start it at zero. Captured raw Keytis frames replay exactly.
- Security+ 2.0 key files carry two packets; keep `Secplus_packet_1` in the
  `.sub` file or counter regeneration is not possible.

## Notes

- 2-FSK car remotes (KIA, Scher-Khan) need the matching radio modulation. The
  Play path selects `2-FSK` automatically for those protocols.
- Only protocols with a dynamic hopping payload are covered here. Fixed-code
  protocols (Princeton, CAME, Holtek, Linear, …) remain the regular Sub-GHz
  read/replay path.
- Transmit is always confirmation-gated. Power starts at the lowest preset (`-30 dBm`) and can be raised with `p`/`←→`; +10 dBm is allowed but the operator is responsible for the antenna and local RF rules.
