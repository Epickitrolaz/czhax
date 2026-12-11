package nfc

import (
	"errors"
	"fmt"
	"time"
)

const (
	piccREQA  byte = 0x26
	piccWUPA  byte = 0x52
	piccHLTA  byte = 0x50
	piccCL1   byte = 0x93
	piccCL2   byte = 0x95
	piccCL3   byte = 0x97
	piccCT    byte = 0x88
	piccRATS  byte = 0xE0
)

// RequestA sends REQA (0x26) or WUPA (0x52) 7-bit short frame and returns ATQA.
func (p *PCD) RequestA(wupa bool) ([2]byte, error) {
	var atqa [2]byte
	_ = p.StopCrypto1()
	_ = p.bus.WriteReg(regModWidth, 0x26)
	_ = p.bus.WriteReg(regTxMode, 0x00)
	_ = p.bus.WriteReg(regRxMode, 0x00)
	_ = p.bus.WriteReg(regColl, 0x80)

	cmd := piccREQA
	if wupa {
		cmd = piccWUPA
	}
	rx, rxBits, err := p.Transceive([]byte{cmd}, 7, 15*time.Millisecond)
	if err != nil {
		if errors.Is(err, ErrTimeout) {
			return atqa, ErrNoTag
		}
		// Collision on ATQA means multiple tags answered at once; ATQA is still usable to start anticoll.
		if !errors.Is(err, ErrCollision) || len(rx) < 2 {
			return atqa, err
		}
	}
	if len(rx) != 2 || rxBits != 0 {
		return atqa, ErrNoTag
	}
	atqa[0], atqa[1] = rx[0], rx[1]
	return atqa, nil
}

// HaltA sends HLTA to put the active tag into HALT state and stops Crypto1.
func (p *PCD) HaltA() error {
	_, _, _ = p.TransceiveWithCRC([]byte{piccHLTA, 0x00}, 15*time.Millisecond)
	return p.StopCrypto1()
}

// BuildSelectFrames precomputes the ISO14443-3A SELECT frames (with CRC) for a known UID,
// allowing FastReselect to wake and select a halted tag without repeating anticollision.
func BuildSelectFrames(uid []byte) [][]byte {
	switch len(uid) {
	case 4:
		bcc := uid[0] ^ uid[1] ^ uid[2] ^ uid[3]
		return [][]byte{AppendCRCA([]byte{piccCL1, 0x70, uid[0], uid[1], uid[2], uid[3], bcc})}
	case 7:
		bcc1 := piccCT ^ uid[0] ^ uid[1] ^ uid[2]
		bcc2 := uid[3] ^ uid[4] ^ uid[5] ^ uid[6]
		return [][]byte{
			AppendCRCA([]byte{piccCL1, 0x70, piccCT, uid[0], uid[1], uid[2], bcc1}),
			AppendCRCA([]byte{piccCL2, 0x70, uid[3], uid[4], uid[5], uid[6], bcc2}),
		}
	case 10:
		bcc1 := piccCT ^ uid[0] ^ uid[1] ^ uid[2]
		bcc2 := piccCT ^ uid[3] ^ uid[4] ^ uid[5]
		bcc3 := uid[6] ^ uid[7] ^ uid[8] ^ uid[9]
		return [][]byte{
			AppendCRCA([]byte{piccCL1, 0x70, piccCT, uid[0], uid[1], uid[2], bcc1}),
			AppendCRCA([]byte{piccCL2, 0x70, piccCT, uid[3], uid[4], uid[5], bcc2}),
			AppendCRCA([]byte{piccCL3, 0x70, uid[6], uid[7], uid[8], uid[9], bcc3}),
		}
	default:
		return nil
	}
}

// FastReselect wakes a halted card via WUPA and re-selects its known UID without anticollision.
func (p *PCD) FastReselect(selFrames [][]byte) error {
	_ = p.StopCrypto1()
	// Use 120 ticks (3.0 ms) across WUPA, SELECT, and MFAuthent so TReload stays cached.
	if err := p.transceiveFast([]byte{piccWUPA}, 7, 120); err != nil {
		return err
	}
	for _, f := range selFrames {
		if err := p.transceiveFast(f, 0, 120); err != nil {
			return err
		}
	}
	return nil
}

// SelectTag performs full ISO14443-3A anticollision + cascade selection (CL1..CL3).
func (p *PCD) SelectTag(wupa bool) (TagSelectResult, error) {
	atqa, err := p.RequestA(wupa)
	if err != nil {
		return TagSelectResult{}, err
	}

	var res TagSelectResult
	res.ATQA = atqa
	cascades := []byte{piccCL1, piccCL2, piccCL3}

	for _, sel := range cascades {
		clBytes, multi, err := p.anticollLevel(sel)
		if err != nil {
			return TagSelectResult{}, err
		}
		if multi {
			res.MultiTag = true
		}

		sakResp, _, err := p.TransceiveWithCRC(append([]byte{sel, 0x70}, clBytes[:]...), 25*time.Millisecond)
		if err != nil {
			return TagSelectResult{}, err
		}
		if len(sakResp) < 1 {
			return TagSelectResult{}, errors.New("missing SAK")
		}
		sak := sakResp[0]
		res.SAK = sak

		if sak&0x04 != 0 { // Cascade bit set: clBytes[0] == 0x88 (CT), take clBytes[1:4]
			res.UID = append(res.UID, clBytes[1], clBytes[2], clBytes[3])
			continue
		}
		res.UID = append(res.UID, clBytes[0], clBytes[1], clBytes[2], clBytes[3])
		return res, nil
	}
	return res, errors.New("UID cascade exceeded CL3")
}

// anticollLevel runs bit-level ISO14443-3A anticollision for one cascade level.
func (p *PCD) anticollLevel(sel byte) ([5]byte, bool, error) {
	var uidCL [5]byte // 4 bytes + BCC
	knownBits := 0
	multi := false

	for iter := 0; iter < 32; iter++ {
		nvb := byte(0x20 + ((knownBits / 8) << 4) + (knownBits % 8))
		fullBytes := knownBits / 8
		remBits := knownBits % 8
		txLen := 2 + fullBytes
		if remBits > 0 {
			txLen++
		}
		frame := make([]byte, txLen)
		frame[0] = sel
		frame[1] = nvb
		for i := 0; i < fullBytes && i < 5; i++ {
			frame[2+i] = uidCL[i]
		}
		if remBits > 0 && fullBytes < 5 {
			mask := byte((1 << remBits) - 1)
			frame[2+fullBytes] = uidCL[fullBytes] & mask
		}

		// Set RxAlign in BitFramingReg[6:4] and TxLastBits in BitFramingReg[2:0].
		txLast := byte(remBits)
		_ = p.bus.WriteReg(regBitFraming, (byte(remBits)<<4)|txLast)
		rx, _, err := p.Transceive(frame, txLast, 20*time.Millisecond)
		if err != nil && !errors.Is(err, ErrCollision) {
			return uidCL, multi, err
		}

		if errors.Is(err, ErrCollision) {
			multi = true
			// Merge received bits before collision.
			for i := 0; i < len(rx) && fullBytes+i < 5; i++ {
				if i == 0 && remBits > 0 {
					mask := byte((1 << remBits) - 1)
					uidCL[fullBytes] = (uidCL[fullBytes] & mask) | (rx[0] &^ mask)
				} else {
					uidCL[fullBytes+i] = rx[i]
				}
			}
			collReg, cerr := p.bus.ReadReg(regColl)
			if cerr != nil {
				return uidCL, multi, cerr
			}
			if collReg&0x20 != 0 { // CollPosNotValid
				return uidCL, multi, ErrCollision
			}
			collPos := int(collReg & 0x1F)
			if collPos == 0 {
				collPos = 32
			}
			totalBit := collPos - 1
			if totalBit < knownBits {
				return uidCL, multi, ErrCollision
			}
			// Pick branch bit = 1 at collision position, then advance knownBits.
			byteIdx := totalBit / 8
			bitIdx := totalBit % 8
			if byteIdx >= 5 {
				return uidCL, multi, ErrCollision
			}
			uidCL[byteIdx] |= 1 << bitIdx
			knownBits = totalBit + 1
			continue
		}

		// No collision: copy remaining received bytes into uidCL.
		if len(rx) == 0 {
			return uidCL, multi, ErrNoTag
		}
		for i := 0; i < len(rx) && fullBytes+i < 5; i++ {
			if i == 0 && remBits > 0 {
				mask := byte((1 << remBits) - 1)
				uidCL[fullBytes] = (uidCL[fullBytes] & mask) | (rx[0] &^ mask)
			} else {
				uidCL[fullBytes+i] = rx[i]
			}
		}
		bcc := uidCL[0] ^ uidCL[1] ^ uidCL[2] ^ uidCL[3]
		if uidCL[4] != bcc {
			return uidCL, multi, fmt.Errorf("UID BCC mismatch (got 0x%02X want 0x%02X)", uidCL[4], bcc)
		}
		return uidCL, multi, nil
	}
	return uidCL, multi, ErrCollision
}

// RATS sends ISO14443-4A Request for Answer To Select (FSDI=5 -> 64-byte frame max).
func (p *PCD) RATS() ([]byte, error) {
	rx, _, err := p.TransceiveWithCRC([]byte{piccRATS, 0x50}, 40*time.Millisecond)
	if err != nil {
		return nil, err
	}
	if len(rx) < 1 {
		return nil, errors.New("empty ATS")
	}
	return rx, nil
}

// ISODepTransceive exchanges one ISO14443-4A APDU over I-block framing with WTX & chaining.
func (p *PCD) ISODepTransceive(pcbToggle *byte, apdu []byte) ([]byte, error) {
	const maxFrame = 60 // Keep well within 64-byte WS1850S FIFO including PCB + 2B CRC
	var block byte
	if pcbToggle != nil {
		block = *pcbToggle & 0x01
		*pcbToggle ^= 0x01
	}

	// Send APDU (single or chained I-blocks if > maxFrame-1).
	offset := 0
	var rx []byte
	for {
		chunkMax := maxFrame - 1
		rem := len(apdu) - offset
		chaining := rem > chunkMax
		n := rem
		if chaining {
			n = chunkMax
		}
		pcb := byte(0x02) | block
		if chaining {
			pcb |= 0x10
		}
		frame := make([]byte, 1+n)
		frame[0] = pcb
		copy(frame[1:], apdu[offset:offset+n])

		resp, _, err := p.TransceiveWithCRC(frame, 120*time.Millisecond)
		if err != nil {
			return nil, err
		}
		if len(resp) == 0 {
			return nil, errors.New("empty ISO-DEP response")
		}
		// Handle S-block WTX (Wait Time Extension) from card.
		for (resp[0]&0xF7) == 0xF2 && len(resp) >= 2 {
			resp, _, err = p.TransceiveWithCRC([]byte{0xF2, resp[1]}, 250*time.Millisecond)
			if err != nil {
				return nil, err
			}
			if len(resp) == 0 {
				return nil, errors.New("empty WTX response")
			}
		}
		if chaining {
			// Expect R-ACK (0xA2 / 0xA3).
			if (resp[0] & 0xE6) != 0xA2 {
				return nil, fmt.Errorf("unexpected ISO-DEP R-block 0x%02X", resp[0])
			}
			offset += n
			block ^= 0x01
			if pcbToggle != nil {
				*pcbToggle = block
			}
			continue
		}
		rx = resp
		break
	}

	// Collect chained I-blocks from card if PCB bit 4 (chaining) is set.
	var full []byte
	for {
		if len(rx) < 1 {
			break
		}
		// WTX guard.
		if (rx[0]&0xF7) == 0xF2 && len(rx) >= 2 {
			var err error
			rx, _, err = p.TransceiveWithCRC([]byte{0xF2, rx[1]}, 250*time.Millisecond)
			if err != nil {
				return nil, err
			}
			continue
		}
		if (rx[0] & 0xE2) != 0x02 {
			return nil, fmt.Errorf("unexpected ISO-DEP PCB 0x%02X", rx[0])
		}
		full = append(full, rx[1:]...)
		if rx[0]&0x10 == 0 {
			break
		}
		// Send R(ACK) with next expected block number.
		ackPCB := byte(0xA2) | ((rx[0] & 0x01) ^ 0x01)
		var err error
		rx, _, err = p.TransceiveWithCRC([]byte{ackPCB}, 120*time.Millisecond)
		if err != nil {
			return nil, err
		}
	}
	return full, nil
}

// IdentifyFromATQASAK classifies an ISO14443-A tag from ATQA and SAK.
func IdentifyFromATQASAK(atqa [2]byte, sak byte) (family CardFamily, devType, subtype string, mifareSize string) {
	switch sak {
	case 0x09:
		return FamilyMifareClassic, "Mifare Classic", "Mini", "Mini"
	case 0x08:
		return FamilyMifareClassic, "Mifare Classic", "1K", "1K"
	case 0x18:
		return FamilyMifareClassic, "Mifare Classic", "4K", "4K"
	case 0x19:
		return FamilyMifareClassic, "Mifare Classic", "2K", "2K"
	case 0x28:
		return FamilyMifareClassic, "Mifare Classic", "1K (SmartMX/JCOP)", "1K"
	case 0x38:
		return FamilyMifareClassic, "Mifare Classic", "4K (SmartMX/JCOP)", "4K"
	case 0x88:
		return FamilyMifareClassic, "Mifare Classic", "1K (Infineon)", "1K"
	case 0x00:
		// Ultralight / NTAG family (ATQA usually 0x44 0x00).
		if atqa[0] == 0x44 && atqa[1] == 0x00 {
			return FamilyUltralight, "NTAG/Ultralight", "NTAG/Ultralight", ""
		}
		return FamilyUltralight, "NTAG/Ultralight", "Ultralight", ""
	case 0x20:
		if atqa[0] == 0x44 && atqa[1] == 0x03 {
			return FamilyDESFire, "DESFire", "DESFire", ""
		}
		return FamilyISODep, "ISO14443-4A", "ISO-DEP", ""
	}
	if sak&0x20 != 0 {
		return FamilyISODep, "ISO14443-4A", "ISO-DEP", ""
	}
	if sak&0x08 != 0 {
		return FamilyMifareClassic, "Mifare Classic", "1K-compat", "1K"
	}
	return FamilyISO14443A, "ISO14443-3A", fmt.Sprintf("SAK 0x%02X", sak), ""
}
