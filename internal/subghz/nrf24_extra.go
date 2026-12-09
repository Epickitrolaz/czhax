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
// dynamic payload length and CRC disabled. This is the MouseJack-style
// receiver: a 5-byte-address frame shows up as 3 address bytes + payload.
func StartNRF24Sniffer(bus Bus, ch int, prefix [2]byte) error {
	ch = clampNRFCh(ch)
	if err := bus.SetCE(false); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x08); err != nil { // PWR_UP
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
	if err := nrfWriteReg(bus, nrfRegRFSetup, 0x00); err != nil { // 1 Mbps, PA_MIN
		return err
	}
	if err := nrfWriteBytes(bus, nrfRegRXAddrP0, prefix[:]); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegFeature, nrfFeatureEN_DPL); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegDynpd, nrfDynpdP0); err != nil {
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

// PollNRF24Sniffer drains the RX FIFO using the dynamic payload width.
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
		widthRX, err := bus.Transfer(RadioNRF24, NRF24SPIHz, []byte{nrfCmdRRXPLWidth, 0x00})
		if err != nil {
			return out, int(rpd & 1), err
		}
		width := int(widthRX[len(widthRX)-1])
		if width < 0 || width > 32 {
			width = 32
		}
		if width == 0 {
			_ = nrfWriteReg(bus, nrfRegStatus, 0x40)
			continue
		}
		tx := make([]byte, 1+width)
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

// StartNRF24Carrier enables the nRF24 constant-wave carrier on ch. Some clones
// do not implement CONT_WAVE; callers should offer a packet-flood fallback.
func StartNRF24Carrier(bus Bus, ch int, power NRF24Power) error {
	ch = clampNRFCh(ch)
	if err := bus.SetCE(false); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x08); err != nil {
		return err
	}
	time.Sleep(2 * time.Millisecond)
	if err := nrfWriteReg(bus, nrfRegRFCh, byte(ch)); err != nil {
		return err
	}
	rf := nrfRFSetupCONTWAVE | nrfRFSetupPLLLock | power.rfSetupBits()
	if err := nrfWriteReg(bus, nrfRegRFSetup, rf); err != nil {
		return err
	}
	time.Sleep(5 * time.Millisecond)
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
	_ = nrfWriteReg(bus, nrfRegStatus, 0x70)
	addr := parseAddr5(cfg.AddrHex)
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
	time.Sleep(30 * time.Microsecond)
	if err := bus.SetCE(false); err != nil {
		return err
	}
	_ = nrfCmd(bus, nrfCmdFlushTX)
	_ = nrfWriteReg(bus, nrfRegStatus, 0x30)
	return nil
}

// PrefixHit describes a discovered 2-byte address prefix.
type PrefixHit struct {
	Prefix  [2]byte
	Payload []byte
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
				hits = append(hits, PrefixHit{Prefix: prefix, Payload: pkts[0].Payload})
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

// SetNRF24CarrierChannel retunes an active constant-wave carrier.
func SetNRF24CarrierChannel(bus Bus, ch int) error {
	if err := bus.SetCE(false); err != nil {
		return err
	}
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
