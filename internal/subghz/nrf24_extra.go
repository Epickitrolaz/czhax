package subghz

import (
	"context"
	"time"
)

// Extra nRF24 registers/commands for sniffing and jamming.
const (
	nrfRegDynpd      = 0x1C
	nrfFeatureEN_DPL = 0x04
	nrfDynpdP0       = 0x01
	nrfCmdReuseTXPl  = 0xE3

	nrfRFSetupCONTWAVE = 0x80
	nrfRFSetupPLLLock  = 0x10
)

// SniffPacket is one promiscuously captured frame.
type SniffPacket struct {
	Time    time.Time
	Channel int
	Prefix  [2]byte
	Payload []byte // remaining 3 address bytes + real payload
}

// StartNRF24Sniffer puts the nRF24 in 2-byte-address promiscuous mode with
// fixed 32-byte payload and CRC disabled at 1 Mbps.
func StartNRF24Sniffer(bus Bus, ch int, prefix [2]byte) error {
	return StartNRF24SnifferWithRate(bus, ch, prefix, NRFRate1Mbps)
}

// StartNRF24SnifferWithRate puts the nRF24 in 2-byte-address promiscuous mode
// with fixed 32-byte payload, CRC disabled, and the selected air data rate.
func StartNRF24SnifferWithRate(bus Bus, ch int, prefix [2]byte, rate NRF24Rate) error {
	ch = clampNRFCh(ch)
	if err := bus.SetCE(false); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x08); err != nil { // PWR_UP=0
		return err
	}
	time.Sleep(2 * time.Millisecond)
	_ = nrfCmd(bus, nrfCmdFlushRX)
	_ = nrfWriteReg(bus, nrfRegStatus, 0x70)
	if err := nrfWriteReg(bus, nrfRegEnAA, 0x00); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegEnRXAddr, 0x01); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegSetupAW, 0x00); err != nil { // 2-byte address
		return err
	}
	if err := nrfWriteReg(bus, nrfRegRFCh, byte(ch)); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegRFSetup, rate.rfSetupBits()); err != nil {
		return err
	}
	if err := nrfWriteBytes(bus, nrfRegRXAddrP0, prefix[:]); err != nil {
		return err
	}
	// Fixed 32-byte capture (no EN_DPL): with a 2-byte prefix, the following byte
	// is address byte 3, not a ShockBurst PCF length, so DPL would drop valid frames.
	if err := nrfWriteReg(bus, nrfRegFeature, 0x00); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegDynpd, 0x00); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegRXPwP0, 32); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x03); err != nil { // PWR_UP, PRIM_RX, CRC off
		return err
	}
	time.Sleep(3 * time.Millisecond)
	return bus.SetCE(true)
}

// SetNRF24SnifferPrefix retunes only the 2-byte pipe address (fast sweep path).
// CE is intentionally left as the caller set it.
func SetNRF24SnifferPrefix(bus Bus, prefix [2]byte) error {
	_ = nrfCmd(bus, nrfCmdFlushRX)
	_ = nrfWriteReg(bus, nrfRegStatus, 0x40)
	return nrfWriteBytes(bus, nrfRegRXAddrP0, prefix[:])
}

// PollNRF24Sniffer drains the RX FIFO for fixed 32-byte promiscuous captures.
func PollNRF24Sniffer(bus Bus, ch int) ([]SniffPacket, int, error) {
	rpd, err := nrfReadReg(bus, nrfRegRPD)
	if err != nil {
		return nil, 0, err
	}
	var out []SniffPacket
	for i := 0; i < 6; i++ {
		fifo, err := nrfReadReg(bus, nrfRegFIFOStatus)
		if err != nil {
			return out, int(rpd & 1), err
		}
		if fifo&0x01 != 0 { // RX_EMPTY
			break
		}
		tx := make([]byte, 1+32)
		tx[0] = nrfCmdRRXPayload
		rx, err := bus.Transfer(RadioNRF24, NRF24SPIHz, tx)
		if err != nil {
			return out, int(rpd & 1), err
		}
		pkt := SniffPacket{Time: time.Now(), Channel: ch, Payload: append([]byte(nil), rx[1:]...)}
		out = append(out, pkt)
	}
	_ = nrfWriteReg(bus, nrfRegStatus, 0x40)
	return out, int(rpd & 1), nil
}

// StartNRF24Carrier enables the nRF24 constant-wave carrier on ch, matching
// RF24::startConstCarrier() (EN_AA=0, SETUP_RETR=0, EN_CRC=0, 0xFF TX FIFO
// preload, CONT_WAVE | PLL_LOCK). RF_CH is programmed while PWR_UP=0 so the
// VCO calibrates its coarse sub-band for ch on the Power-Down -> Standby-I edge.
func StartNRF24Carrier(bus Bus, ch int, power NRF24Power) error {
	ch = clampNRFCh(ch)
	if err := bus.SetCE(false); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x08); err != nil { // PWR_UP=0
		return err
	}
	time.Sleep(2 * time.Millisecond)
	_ = nrfWriteReg(bus, nrfRegEnAA, 0x00)
	_ = nrfWriteReg(bus, nrfRegSetupRetr, 0x00)
	_ = nrfWriteReg(bus, nrfRegSetupAW, 0x03)
	_ = nrfWriteBytes(bus, nrfRegTXAddr, []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF})
	_ = nrfCmd(bus, nrfCmdFlushTX)
	dummy := make([]byte, 33)
	dummy[0] = nrfCmdWTXPayload
	for i := 1; i < len(dummy); i++ {
		dummy[i] = 0xFF
	}
	_, _ = bus.Transfer(RadioNRF24, NRF24SPIHz, dummy)
	if err := nrfWriteReg(bus, nrfRegRFCh, byte(ch)); err != nil {
		return err
	}
	rf := nrfRFSetupCONTWAVE | nrfRFSetupPLLLock | power.rfSetupBits()
	if power == NRFPowerMax {
		rf |= 0x01 // enable +7 dBm PA boost on Si24R1 clones (ignored/don't-care on Nordic)
	}
	if err := nrfWriteReg(bus, nrfRegRFSetup, rf); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x02); err != nil { // PWR_UP=1, EN_CRC=0, PRIM_RX=0
		return err
	}
	time.Sleep(3 * time.Millisecond)
	return bus.SetCE(true)
}

// StopNRF24Carrier disables the constant-wave carrier.
func StopNRF24Carrier(bus Bus) {
	_ = bus.SetCE(false)
	_ = nrfWriteReg(bus, nrfRegRFSetup, 0x00)
	_ = nrfWriteReg(bus, nrfRegConfig, 0x08)
}

// StartNRF24Flood configures the nRF24 for repeated PTX bursts.
func StartNRF24Flood(bus Bus, cfg NRF24Config) error {
	ch := clampNRFCh(cfg.Channel)
	if err := bus.SetCE(false); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x08); err != nil {
		return err
	}
	time.Sleep(2 * time.Millisecond)
	_ = nrfCmd(bus, nrfCmdFlushTX)
	_ = nrfCmd(bus, nrfCmdFlushRX)
	_ = nrfWriteReg(bus, nrfRegStatus, 0x70)
	addr := parseAddr5(cfg.AddrHex)
	_ = nrfWriteReg(bus, nrfRegFeature, 0x00)
	_ = nrfWriteReg(bus, nrfRegDynpd, 0x00)
	_ = nrfWriteReg(bus, nrfRegRXPwP0, 0x00)
	_ = nrfWriteReg(bus, nrfRegEnAA, 0x00)
	_ = nrfWriteReg(bus, nrfRegEnRXAddr, 0x00)
	_ = nrfWriteReg(bus, nrfRegSetupAW, 0x03)
	_ = nrfWriteReg(bus, nrfRegSetupRetr, 0x00)
	_ = nrfWriteReg(bus, nrfRegRFCh, byte(ch))
	_ = nrfWriteReg(bus, nrfRegRFSetup, cfg.Rate.rfSetupBits()|cfg.Power.rfSetupBits())
	_ = nrfWriteBytes(bus, nrfRegTXAddr, addr[:])
	if err := nrfWriteReg(bus, nrfRegConfig, 0x02); err != nil { // PTX, CRC off
		return err
	}
	time.Sleep(5 * time.Millisecond)
	return nil
}

// BurstNRF24Flood sends one no-ACK frame. Call it in a tight loop for a flood.
func BurstNRF24Flood(bus Bus, payload []byte) error {
	if len(payload) == 0 {
		payload = []byte{0xAA, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA}
	}
	if len(payload) > 32 {
		payload = payload[:32]
	}
	tx := make([]byte, 1+len(payload))
	tx[0] = nrfCmdWTXPayload
	copy(tx[1:], payload)
	if _, err := bus.Transfer(RadioNRF24, NRF24SPIHz, tx); err != nil {
		return err
	}
	if err := bus.SetCE(true); err != nil {
		return err
	}
	spinWait(20 * time.Microsecond)
	if err := bus.SetCE(false); err != nil {
		return err
	}
	// Poll for TX_DS/MAX_RT instead of sleeping a fixed 350 us: a 1 Mbps burst
	// finishes in ~460 us (130 us PLL settle + airtime) but a 2 Mbps burst in
	// ~250 us, so a fixed sleep either wastes airtime or truncates the frame.
	sent := false
	for i := 0; i < 40; i++ {
		st, err := nrfReadReg(bus, nrfRegStatus)
		if err != nil {
			return err
		}
		if st&0x30 != 0 {
			sent = true
			break
		}
		spinWait(40 * time.Microsecond)
	}
	if !sent {
		_ = nrfCmd(bus, nrfCmdFlushTX)
	}
	_ = nrfWriteReg(bus, nrfRegStatus, 0x30)
	return nil
}

// PrefixHit describes a discovered 2-byte address prefix.
type PrefixHit struct {
	Channel int
	Prefix  [2]byte
	Payload []byte
}

// MouseAutoUpdate reports progress and CRC-verified MouseJack discoveries from
// RunNRF24AutoScan.
type MouseAutoUpdate struct {
	Cycle   int
	Channel int
	Prefix  uint16
	RPD     int
	Hit     *PrefixHit
	Packet  *SniffPacket
}

func crc16CCITTBits(bits []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range bits {
		bit := uint16(b & 1)
		msb := (crc >> 15) & 1
		crc <<= 1
		if (msb ^ bit) != 0 {
			crc ^= 0x1021
		}
	}
	return crc
}

func appendMSBFirstBits(dst []byte, b byte) []byte {
	for i := 7; i >= 0; i-- {
		dst = append(dst, (b>>uint(i))&1)
	}
	return dst
}

// EncodeShockBurstFrame builds an on-air Enhanced ShockBurst frame (5-byte
// address + 9-bit PCF + payload + 16-bit CRC-16-CCITT) in MSBit-first byte
// stream form, returning the bytes following the 2-byte prefix [addr[4], addr[3]].
// Used for unit tests and protocol verification.
func EncodeShockBurstFrame(addr [5]byte, pid byte, noAck bool, payload []byte) []byte {
	if len(payload) > 25 {
		payload = payload[:25]
	}
	bits := make([]byte, 0, 49+len(payload)*8+16)
	for i := 4; i >= 0; i-- {
		bits = appendMSBFirstBits(bits, addr[i])
	}
	pcfLen := byte(len(payload) & 0x3F)
	for i := 5; i >= 0; i-- {
		bits = append(bits, (pcfLen>>uint(i))&1)
	}
	bits = append(bits, (pid>>1)&1, pid&1)
	if noAck {
		bits = append(bits, 1)
	} else {
		bits = append(bits, 0)
	}
	for _, b := range payload {
		bits = appendMSBFirstBits(bits, b)
	}
	crc := crc16CCITTBits(bits)
	bits = appendMSBFirstBits(bits, byte(crc>>8))
	bits = appendMSBFirstBits(bits, byte(crc))

	// Skip the first 16 bits (addr[4], addr[3]) and pack 32 bytes as RX FIFO delivers.
	tail := bits[16:]
	out := make([]byte, 32)
	for i := 0; i < len(tail) && i/8 < len(out); i++ {
		if tail[i] != 0 {
			out[i/8] |= 1 << uint(7-(i%8))
		}
	}
	return out
}

// DecodeShockBurstPromisc checks whether a 32-byte 2-byte-prefix promiscuous
// capture is a valid Enhanced ShockBurst frame with a matching 16-bit CRC.
// prefix is [LSByte, MSByte] as written to RX_ADDR_P0; raw starts with the
// remaining 3 address bytes [B2, B1, B0]. Returns the 5-byte SPI-order address
// [B0, B1, B2, prefix[0], prefix[1]] and the bit-aligned payload.
func DecodeShockBurstPromisc(prefix [2]byte, raw []byte) (addr [5]byte, payload []byte, ok bool) {
	if len(raw) < 7 {
		return addr, nil, false
	}
	plen := int(raw[3] >> 2)
	if plen < 1 || plen > 25 {
		return addr, nil, false
	}
	needBits := 33 + plen*8 + 16 // remaining 3 addr bytes + 9-bit PCF + payload + 16-bit CRC
	if needBits > len(raw)*8 {
		return addr, nil, false
	}

	bits := make([]byte, 0, 16+needBits)
	bits = appendMSBFirstBits(bits, prefix[1])
	bits = appendMSBFirstBits(bits, prefix[0])
	for i := 0; i < len(raw) && len(bits) < 16+needBits; i++ {
		for b := 7; b >= 0 && len(bits) < 16+needBits; b-- {
			bits = append(bits, (raw[i]>>uint(b))&1)
		}
	}

	msgEnd := 40 + 9 + plen*8
	wantCRC := crc16CCITTBits(bits[:msgEnd])
	var gotCRC uint16
	for i := 0; i < 16; i++ {
		gotCRC = (gotCRC << 1) | uint16(bits[msgEnd+i])
	}
	if gotCRC != wantCRC {
		return addr, nil, false
	}

	addr = [5]byte{raw[2], raw[1], raw[0], prefix[0], prefix[1]}
	payload = make([]byte, plen)
	for i := 0; i < plen; i++ {
		var val byte
		off := 49 + i*8
		for b := 0; b < 8; b++ {
			val = (val << 1) | bits[off+b]
		}
		payload[i] = val
	}
	return addr, payload, true
}

// RunNRF24AutoScan continuously sweeps the HID band (ch 2..83 / 2402..2483 MHz),
// prioritizes active RPD channels, tests common + user prefixes, and validates
// captured frames against Enhanced ShockBurst CRC-16.
func RunNRF24AutoScan(ctx context.Context, bus Bus, rate NRF24Rate, userPrefix uint16, onUpdate func(MouseAutoUpdate)) error {
	if err := OpenBusRetry(bus, 15, 100*time.Millisecond); err != nil {
		return err
	}
	defer func() {
		StopNRF24(bus)
		_ = bus.Close()
	}()

	const hidStart, hidEnd = 2, 83
	common := []uint16{userPrefix, 0x00AA, 0xAA00, 0x0055, 0x5500, 0xE7E7, 0xC2C2, 0xD2D2, 0x1122, 0xA5A5}
	prefixes := make([]uint16, 0, len(common))
	seenPref := map[uint16]bool{}
	for _, p := range common {
		if !seenPref[p] {
			seenPref[p] = true
			prefixes = append(prefixes, p)
		}
	}

	var sweepCursor uint32
	rotIdx := 0
	for cycle := 1; ; cycle++ {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		// 1. Fast RPD survey across ch 2..83.
		if err := configureNRF24Scanner(bus); err != nil {
			return err
		}
		rpdHits, err := scanNRF24Pass(bus, hidStart, hidEnd, 8)
		if err != nil {
			return err
		}

		var hotChs []int
		hottestCh, hottestPct := -1, 0
		for i, pct := range rpdHits {
			ch := hidStart + i
			if pct > 0 {
				hotChs = append(hotChs, ch)
				if pct > hottestPct {
					hottestPct = pct
					hottestCh = ch
				}
			}
		}

		// Build candidate list: all hot channels (up to 16) + 12 rotating quiet HID channels.
		cand := make([]int, 0, 28)
		seenCh := map[int]bool{}
		for _, ch := range hotChs {
			if !seenCh[ch] {
				seenCh[ch] = true
				cand = append(cand, ch)
				if len(cand) >= 16 {
					break
				}
			}
		}
		span := hidEnd - hidStart + 1
		for n := 0; n < 12; n++ {
			ch := hidStart + (rotIdx+n)%span
			if !seenCh[ch] {
				seenCh[ch] = true
				cand = append(cand, ch)
			}
		}
		rotIdx = (rotIdx + 12) % span

		emitFrame := func(ch int, pref [2]byte, raw []byte) {
			addr, decPayload, ok := DecodeShockBurstPromisc(pref, raw)
			if !ok {
				return
			}
			// Keep [B2, B1, B0, decodedPayload...] shape so decodeHID and replayG24HID work uniformly.
			combined := make([]byte, 3+len(decPayload))
			combined[0] = addr[2]
			combined[1] = addr[1]
			combined[2] = addr[0]
			copy(combined[3:], decPayload)
			prefU16 := uint16(pref[0]) | (uint16(pref[1]) << 8)
			if onUpdate != nil {
				hit := PrefixHit{Channel: ch, Prefix: pref, Payload: combined}
				pkt := SniffPacket{Time: time.Now(), Channel: ch, Prefix: pref, Payload: combined}
				onUpdate(MouseAutoUpdate{
					Cycle:   cycle,
					Channel: ch,
					Prefix:  prefU16,
					RPD:     1,
					Hit:     &hit,
					Packet:  &pkt,
				})
			}
		}

		// 2. Listen for CRC-16 verified Enhanced ShockBurst packets on candidate channels.
		for _, ch := range cand {
			select {
			case <-ctx.Done():
				return nil
			default:
			}
			firstPref := [2]byte{byte(prefixes[0] & 0xFF), byte(prefixes[0] >> 8)}
			if err := StartNRF24SnifferWithRate(bus, ch, firstPref, rate); err != nil {
				return err
			}
			dwell := 4 * time.Millisecond
			if rpdHits[ch-hidStart] > 0 {
				dwell = 10 * time.Millisecond
			}
			for _, prefU16 := range prefixes {
				select {
				case <-ctx.Done():
					return nil
				default:
				}
				pref := [2]byte{byte(prefU16 & 0xFF), byte(prefU16 >> 8)}
				if err := SetNRF24SnifferPrefix(bus, pref); err != nil {
					return err
				}
				spinWait(dwell)
				pkts, rpd, err := PollNRF24Sniffer(bus, ch)
				if err != nil {
					return err
				}
				for _, pkt := range pkts {
					emitFrame(ch, pref, pkt.Payload)
				}
				if onUpdate != nil && prefU16 == prefixes[0] {
					onUpdate(MouseAutoUpdate{
						Cycle:   cycle,
						Channel: ch,
						Prefix:  prefU16,
						RPD:     rpd,
					})
				}
			}
		}

		// 3. On the hottest RPD channel, advance a 256-prefix sweep slice for unknown addresses.
		if hottestCh >= hidStart {
			if err := StartNRF24SnifferWithRate(bus, hottestCh, [2]byte{0, 0}, rate); err != nil {
				return err
			}
			for step := 0; step < 256; step++ {
				select {
				case <-ctx.Done():
					return nil
				default:
				}
				p := sweepCursor & 0xFFFF
				sweepCursor = (sweepCursor + 1) & 0xFFFF
				pref := [2]byte{byte(p & 0xFF), byte((p >> 8) & 0xFF)}
				if err := SetNRF24SnifferPrefix(bus, pref); err != nil {
					return err
				}
				spinWait(350 * time.Microsecond)
				fifo, err := nrfReadReg(bus, nrfRegFIFOStatus)
				if err != nil {
					return err
				}
				if fifo&0x01 == 0 {
					pkts, _, err := PollNRF24Sniffer(bus, hottestCh)
					if err != nil {
						return err
					}
					for _, pkt := range pkts {
						emitFrame(hottestCh, pref, pkt.Payload)
					}
				}
			}
		}
	}
}

// ScanNRF24Prefixes sweeps 2-byte address prefixes and reports any that carry
// traffic. The full 5-byte address is prefix + first 3 payload bytes. CE stays
// high for the whole sweep; only the pipe address and RX FIFO are touched per
// step, which is what makes a full 65536-prefix scan finish in about a minute.
func ScanNRF24Prefixes(ctx context.Context, bus Bus, ch int, start, end uint16, dwell time.Duration, progress func(uint16, int)) ([]PrefixHit, error) {
	if err := OpenBusRetry(bus, 15, 100*time.Millisecond); err != nil {
		return nil, err
	}
	defer func() {
		StopNRF24(bus)
		_ = bus.Close()
	}()
	var init [2]byte
	if err := StartNRF24Sniffer(bus, ch, init); err != nil {
		return nil, err
	}
	if dwell <= 0 {
		dwell = 300 * time.Microsecond
	}
	var hits []PrefixHit
	for p := uint32(start); p <= uint32(end); p++ {
		select {
		case <-ctx.Done():
			return hits, ctx.Err()
		default:
		}
		prefix := [2]byte{byte(p & 0xFF), byte((p >> 8) & 0xFF)}
		if err := SetNRF24SnifferPrefix(bus, prefix); err != nil {
			return hits, err
		}
		time.Sleep(dwell)
		fifo, err := nrfReadReg(bus, nrfRegFIFOStatus)
		if err != nil {
			return hits, err
		}
		if fifo&0x01 == 0 { // not empty: read the frame out
			pkts, _, err := PollNRF24Sniffer(bus, ch)
			if err != nil {
				return hits, err
			}
			if len(pkts) > 0 {
				hits = append(hits, PrefixHit{Channel: ch, Prefix: prefix, Payload: pkts[0].Payload})
			}
		}
		if progress != nil && p%256 == 0 {
			progress(uint16(p), len(hits))
		}
	}
	if progress != nil {
		progress(end, len(hits))
	}
	return hits, nil
}

const (
	// NRF24CarrierSettleUsec is the PLL lock / VCO settling time (130 us per
	// nRF24L01+ datasheet Tstby2a).
	NRF24CarrierSettleUsec uint16 = 130

	// nrf24CarrierBatchMax caps how many RF_CH writes share one SPI ioctl. Each
	// message is 2 bytes, so 32 messages stay well inside a 1 KiB ioctl buffer and
	// the bus is still released regularly for UI/display transfers on spi0.
	nrf24CarrierBatchMax = 32
)

// SweepNRF24CarrierChannels retunes an active constant-wave carrier through
// chans in order while keeping CE continuously high so the external PA never
// drops out mid-pass. On buses that support batched transfers (kernel-owned
// spidev chip select), chunks of up to 32 channels are submitted in a single
// SPI_IOC_MESSAGE(N) ioctl. settleUsec adds an optional per-channel delay
// inside the ioctl (0 = maximum speed). Returns how many channel writes were
// submitted.
func SweepNRF24CarrierChannels(bus Bus, chans []int, settleUsec uint16) (int, error) {
	written := 0
	if len(chans) == 0 {
		return 0, nil
	}
	bb, hasBatch := bus.(batchBus)
	if !hasBatch {
		for _, ch := range chans {
			if err := nrfWriteReg(bus, nrfRegRFCh, byte(clampNRFCh(ch))); err != nil {
				return written, err
			}
			if settleUsec > 0 {
				spinWait(time.Duration(settleUsec) * time.Microsecond)
			}
			written++
		}
		return written, nil
	}
	for off := 0; off < len(chans); off += nrf24CarrierBatchMax {
		end := off + nrf24CarrierBatchMax
		if end > len(chans) {
			end = len(chans)
		}
		txs := make([][]byte, 0, end-off)
		for _, ch := range chans[off:end] {
			txs = append(txs, []byte{nrfCmdWRegister | nrfRegRFCh, byte(clampNRFCh(ch))})
		}
		if err := bb.TransferBatch(RadioNRF24, NRF24SPIHz, txs, settleUsec); err != nil {
			return written, err
		}
		written += len(txs)
	}
	return written, nil
}

// SetNRF24CarrierChannel retunes an active constant-wave carrier and cycles
// PWR_UP (0 -> 1) with CE low so both Nordic and Si24R1/clone VCOs recalibrate
// their coarse sub-band across the full 2400-2525 MHz span.
func SetNRF24CarrierChannel(bus Bus, ch int) error {
	if err := bus.SetCE(false); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x00); err != nil { // PWR_UP=0
		return err
	}
	spinWait(10 * time.Microsecond)
	if err := nrfWriteReg(bus, nrfRegRFCh, byte(clampNRFCh(ch))); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x02); err != nil { // PWR_UP=1, EN_CRC=0, PRIM_RX=0
		return err
	}
	spinWait(1500 * time.Microsecond) // Tpd2stby: crystal + VCO coarse calibration
	return bus.SetCE(true)
}

var nrf24WidebandPayload = [32]byte{
	0xD3, 0x91, 0xA5, 0x5A, 0xE7, 0x4B, 0x1D, 0x82,
	0x6C, 0xB4, 0x9E, 0x37, 0xF0, 0x0F, 0xCC, 0x33,
	0x79, 0x2E, 0xC5, 0x8A, 0x4D, 0xF3, 0x16, 0x9B,
	0x55, 0xAA, 0x81, 0x7E, 0x3A, 0xC9, 0x62, 0xD4,
}

// StartNRF24Wideband puts the nRF24 into continuous 2 Mbps GFSK wideband TX
// using REUSE_TX_PL (0xE3) with a 32-byte pseudo-random payload (~2 MHz RF
// bandwidth, ~100% duty cycle) and CONT_WAVE/PLL_LOCK disabled so it tunes
// across the full 2400-2525 MHz band without a ~2455 MHz lock ceiling.
func StartNRF24Wideband(bus Bus, ch int, power NRF24Power) error {
	ch = clampNRFCh(ch)
	if err := bus.SetCE(false); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x08); err != nil {
		return err
	}
	time.Sleep(2 * time.Millisecond)
	_ = nrfCmd(bus, nrfCmdFlushTX)
	_ = nrfCmd(bus, nrfCmdFlushRX)
	_ = nrfWriteReg(bus, nrfRegStatus, 0x70)
	_ = nrfWriteReg(bus, nrfRegFeature, 0x00)
	_ = nrfWriteReg(bus, nrfRegDynpd, 0x00)
	_ = nrfWriteReg(bus, nrfRegEnAA, 0x00)
	_ = nrfWriteReg(bus, nrfRegEnRXAddr, 0x00)
	_ = nrfWriteReg(bus, nrfRegSetupAW, 0x03)
	_ = nrfWriteReg(bus, nrfRegSetupRetr, 0x00)
	_ = nrfWriteBytes(bus, nrfRegTXAddr, []byte{0xD3, 0x91, 0xA5, 0x5A, 0xE7})
	_ = nrfWriteReg(bus, nrfRegRFCh, byte(ch))
	rf := NRFRate2Mbps.rfSetupBits() | power.rfSetupBits()
	if power == NRFPowerMax {
		rf |= 0x01
	}
	if err := nrfWriteReg(bus, nrfRegRFSetup, rf); err != nil {
		return err
	}
	tx := make([]byte, 1+len(nrf24WidebandPayload))
	tx[0] = nrfCmdWTXPayload
	copy(tx[1:], nrf24WidebandPayload[:])
	if _, err := bus.Transfer(RadioNRF24, NRF24SPIHz, tx); err != nil {
		return err
	}
	if err := nrfCmd(bus, nrfCmdReuseTXPl); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x02); err != nil { // PWR_UP=1, EN_CRC=0, PRIM_RX=0
		return err
	}
	time.Sleep(3 * time.Millisecond)
	return bus.SetCE(true)
}

// SetNRF24WidebandChannel retunes a REUSE_TX_PL wideband stream. CE is held
// low long enough (180 us > 148 us 32-byte 2 Mbps packet airtime) for any
// active packet to finish so the radio reaches Standby-I before retuning RF_CH.
func SetNRF24WidebandChannel(bus Bus, ch int) error {
	if err := bus.SetCE(false); err != nil {
		return err
	}
	spinWait(180 * time.Microsecond)
	if err := nrfWriteReg(bus, nrfRegRFCh, byte(clampNRFCh(ch))); err != nil {
		return err
	}
	return bus.SetCE(true)
}

// SetNRF24FloodChannel retunes the packet flooder between bursts.
func SetNRF24FloodChannel(bus Bus, ch int) error {
	return nrfWriteReg(bus, nrfRegRFCh, byte(clampNRFCh(ch)))
}

// NextNRF24Channel advances through an inclusive range, wrapping at the end.
func NextNRF24Channel(ch, start, end int) int {
	if end < start {
		start, end = end, start
	}
	if ch < start || ch >= end {
		return start
	}
	return ch + 1
}
