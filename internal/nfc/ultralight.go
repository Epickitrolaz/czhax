package nfc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

const (
	ulCmdRead          byte = 0x30
	ulCmdWrite         byte = 0xA2
	ulCmdCompatWrite   byte = 0xA0
	ulCmdGetVersion    byte = 0x60
	ulCmdPwdAuth       byte = 0x1B
	ulCmdReadCnt       byte = 0x39
	ulCmdReadSig       byte = 0x3C
	ulCmdCheckTearing  byte = 0x3E
)

// IdentifyUltralightVersion maps the 8-byte GET_VERSION (0x60) response to (subtype, pagesTotal).
func IdentifyUltralightVersion(v [8]byte) (string, int) {
	// Byte 2 = product type, Byte 4 = major, Byte 6 = storage size.
	switch {
	case v[2] == 0x04 && v[6] == 0x0F:
		return "NTAG213", 45
	case v[2] == 0x04 && v[6] == 0x11:
		return "NTAG215", 135
	case v[2] == 0x04 && v[6] == 0x13:
		return "NTAG216", 231
	case v[2] == 0x04 && v[6] == 0x0B:
		return "NTAG210", 20
	case v[2] == 0x04 && v[6] == 0x0E:
		return "NTAG212", 41
	case v[2] == 0x03 && v[6] == 0x0B:
		return "Ultralight EV1 (MF0UL11)", 20
	case v[2] == 0x03 && v[6] == 0x0E:
		return "Ultralight EV1 (MF0UL21)", 41
	case v[2] == 0x03 && v[6] == 0x12:
		return "Ultralight AES", 48
	default:
		return fmt.Sprintf("NTAG/UL (0x%02X/0x%02X)", v[2], v[6]), 0
	}
}

func (p *PCD) ulRead4Pages(startPage byte) ([]byte, error) {
	rx, rxBits, err := p.TransceiveWithCRC([]byte{ulCmdRead, startPage}, 25*time.Millisecond)
	if err != nil {
		return nil, err
	}
	if len(rx) == 1 && rxBits == 4 && (rx[0]&0x0F) != mfAck {
		return nil, ErrNACK
	}
	if len(rx) < 16 {
		return nil, fmt.Errorf("short page read (%d bytes)", len(rx))
	}
	return rx[:16], nil
}

// WriteUltralightPage writes 4 bytes to a single Ultralight/NTAG page using WRITE (0xA2).
func (p *PCD) WriteUltralightPage(page byte, data [4]byte) error {
	frame := []byte{ulCmdWrite, page, data[0], data[1], data[2], data[3]}
	rx, rxBits, err := p.TransceiveWithCRC(frame, 30*time.Millisecond)
	if err != nil {
		return err
	}
	if len(rx) != 1 || rxBits != 4 || (rx[0]&0x0F) != mfAck {
		return ErrNACK
	}
	return nil
}

// PwdAuth authenticates an NTAG21x / Ultralight EV1 with a 4-byte password (0x1B).
func (p *PCD) PwdAuth(pwd [4]byte) ([2]byte, error) {
	var pack [2]byte
	frame := []byte{ulCmdPwdAuth, pwd[0], pwd[1], pwd[2], pwd[3]}
	rx, rxBits, err := p.TransceiveWithCRC(frame, 30*time.Millisecond)
	if err != nil {
		return pack, err
	}
	if len(rx) == 1 && rxBits == 4 && (rx[0]&0x0F) != mfAck {
		return pack, ErrNACK
	}
	if len(rx) < 2 {
		return pack, ErrAuthFailed
	}
	pack[0], pack[1] = rx[0], rx[1]
	return pack, nil
}

// ReadUltralight performs a full Ultralight/NTAG dump including version, signature,
// counters, tearing flags, optional password auth, and NDEF parsing.
func ReadUltralight(ctx context.Context, bus Bus, rxGainIdx int, sel TagSelectResult, manualPwd *[4]byte, pwdDict [][4]byte, progressCb func(ReadProgress)) (CardDump, error) {
	if err := bus.Open(); err != nil {
		return CardDump{}, err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return CardDump{}, err
	}
	return readUltralightOpen(ctx, p, sel, manualPwd, pwdDict, progressCb)
}

func readUltralightOpen(ctx context.Context, p *PCD, sel TagSelectResult, manualPwd *[4]byte, pwdDict [][4]byte, progressCb func(ReadProgress)) (CardDump, error) {

	if _, err := p.SelectTag(true); err != nil {
		return CardDump{}, err
	}

	dump := CardDump{
		ReadAt:     time.Now(),
		Family:     FamilyUltralight,
		DeviceType: "NTAG/Ultralight",
		Subtype:    "Ultralight",
		UID:        append([]byte(nil), sel.UID...),
		ATQA:       sel.ATQA,
		SAK:        sel.SAK,
	}

	// 1. Try GET_VERSION (0x60) for NTAG21x / Ultralight EV1 identification.
	if ver, _, err := p.TransceiveWithCRC([]byte{ulCmdGetVersion}, 20*time.Millisecond); err == nil && len(ver) == 8 {
		copy(dump.ULVersion[:], ver)
		dump.HasULVersion = true
		sub, total := IdentifyUltralightVersion(dump.ULVersion)
		dump.Subtype = sub
		dump.PagesTotal = total
	} else {
		// Tag NACKs GET_VERSION -> likely classic MF0ICU1/UL-C/NTAG203; re-select before reading.
		_, _ = p.SelectTag(true)
	}

	// 2. Try READ_SIG (0x3C 0x00) for NXP originality ECC signature (32 bytes).
	if sig, _, err := p.TransceiveWithCRC([]byte{ulCmdReadSig, 0x00}, 25*time.Millisecond); err == nil && len(sig) == 32 {
		copy(dump.Signature[:], sig)
		dump.HasSignature = true
	} else {
		_, _ = p.SelectTag(true)
	}

	// 3. Try counters & tearing flags (0..2) on EV1/NTAG21x.
	if dump.HasULVersion {
		var hasCnt bool
		for c := byte(0); c < 3; c++ {
			if cnt, _, err := p.TransceiveWithCRC([]byte{ulCmdReadCnt, c}, 20*time.Millisecond); err == nil && len(cnt) >= 3 {
				dump.Counters[c] = uint32(cnt[0]) | uint32(cnt[1])<<8 | uint32(cnt[2])<<16
				hasCnt = true
			} else {
				_, _ = p.SelectTag(true)
			}
			if tr, _, err := p.TransceiveWithCRC([]byte{ulCmdCheckTearing, c}, 20*time.Millisecond); err == nil && len(tr) >= 1 {
				dump.Tearing[c] = tr[0]
			} else {
				_, _ = p.SelectTag(true)
			}
		}
		dump.HasCounters = hasCnt
	}

	// 4. Optional manual password auth upfront.
	tryPwd := func(pw [4]byte) bool {
		_, _ = p.SelectTag(true)
		if pack, err := p.PwdAuth(pw); err == nil {
			dump.Password = pw
			dump.Pack = pack
			dump.HasPassword = true
			return true
		}
		return false
	}
	if manualPwd != nil {
		tryPwd(*manualPwd)
	}

	// 5. Read pages 4 at a time up to PagesTotal (or probe up to 255 pages until NACK).
	maxPages := dump.PagesTotal
	if maxPages == 0 {
		maxPages = 232
	}
	dump.Pages = make([][]byte, 0, maxPages)
	triedDict := false

	for page := 0; page < maxPages; page += 4 {
		if ctx.Err() != nil {
			return dump, ctx.Err()
		}
		chunk, err := p.ulRead4Pages(byte(page))
		if err != nil {
			// If we hit a locked page and haven't tried password dictionary yet, attempt PWD_AUTH.
			if dump.PagesTotal > 0 && page < dump.PagesTotal && !dump.HasPassword && !triedDict && len(pwdDict) > 0 {
				triedDict = true
				for _, pw := range pwdDict {
					if ctx.Err() != nil {
						return dump, ctx.Err()
					}
					if tryPwd(pw) {
						chunk, err = p.ulRead4Pages(byte(page))
						break
					}
				}
			}
			if err != nil {
				break
			}
		}

		// For unknown-size tags (NTAG203 / UL / UL-C), MFRC522 read wraps around to page 0 after the end.
		if dump.PagesTotal == 0 && page >= 16 && len(dump.Pages) >= 4 && bytesEqual4(chunk[0:4], dump.Pages[0]) {
			break
		}

		for i := 0; i < 4 && page+i < maxPages; i++ {
			pg := make([]byte, 4)
			copy(pg, chunk[i*4:i*4+4])
			dump.Pages = append(dump.Pages, pg)
		}

		// Infer NTAG203 / Ultralight / UL-C subtype from CC (page 3 byte 2) if GET_VERSION wasn't supported.
		if !dump.HasULVersion && len(dump.Pages) >= 4 && dump.PagesTotal == 0 {
			cc := dump.Pages[3]
			if cc[0] == 0xE1 {
				switch cc[2] {
				case 0x06:
					dump.Subtype = "Ultralight (48B)"
					maxPages = 16
				case 0x12:
					dump.Subtype = "NTAG203 (144B)"
					maxPages = 42
				case 0x3E:
					dump.Subtype = "NTAG215 (504B)"
					maxPages = 135
				case 0x6D:
					dump.Subtype = "NTAG216 (888B)"
					maxPages = 231
				}
			}
		}

		if progressCb != nil {
			progressCb(ReadProgress{
				Stage:      "Pages",
				Done:       len(dump.Pages),
				Total:      maxPages,
				BlocksRead: len(dump.Pages),
				Message:    fmt.Sprintf("Page %d", len(dump.Pages)),
			})
		}
	}

	if dump.PagesTotal == 0 {
		dump.PagesTotal = len(dump.Pages)
	}
	dump.PagesRead = len(dump.Pages)
	if !dump.HasULVersion && dump.PagesRead == 16 {
		dump.Subtype = "Mifare Ultralight"
	} else if !dump.HasULVersion && dump.PagesRead == 48 {
		dump.Subtype = "Mifare Ultralight C"
	}

	// 6. Auto-parse NDEF from user memory (page 4 onward).
	if len(dump.Pages) > 4 {
		var userMem []byte
		for i := 4; i < len(dump.Pages); i++ {
			userMem = append(userMem, dump.Pages[i]...)
		}
		if msg, ok := ParseType2NDEF(userMem); ok {
			dump.NDEF = &msg
		}
	}

	return dump, nil
}

// WriteUltralightNDEF writes an encoded Type-2 TLV NDEF payload starting at page 4.
func WriteUltralightNDEF(ctx context.Context, bus Bus, rxGainIdx int, tlvPayload []byte, pwd *[4]byte) (int, error) {
	if err := bus.Open(); err != nil {
		return 0, err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return 0, err
	}
	if _, err := p.SelectTag(true); err != nil {
		return 0, err
	}
	if pwd != nil {
		if _, err := p.PwdAuth(*pwd); err != nil {
			return 0, fmt.Errorf("PWD_AUTH failed: %w", err)
		}
	}

	// Ensure Capability Container (page 3) is initialized if blank, without touching non-zero CC.
	padded := make([]byte, ((len(tlvPayload)+3)/4)*4)
	copy(padded, tlvPayload)
	pages := len(padded) / 4
	for i := 0; i < pages; i++ {
		if ctx.Err() != nil {
			return i, ctx.Err()
		}
		var pg [4]byte
		copy(pg[:], padded[i*4:i*4+4])
		if err := p.WriteUltralightPage(byte(4+i), pg); err != nil {
			return i, fmt.Errorf("write page %d: %w", 4+i, err)
		}
	}
	return pages, nil
}

// WriteUltralightDump writes user pages (page 4..PagesRead-5) from a saved .nfc dump to a target tag.
func WriteUltralightDump(ctx context.Context, bus Bus, rxGainIdx int, dump CardDump, pwd *[4]byte, progressCb func(ReadProgress)) (int, int, error) {
	if len(dump.Pages) <= 4 {
		return 0, 0, errors.New("dump has no user pages")
	}
	if err := bus.Open(); err != nil {
		return 0, 0, err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return 0, 0, err
	}
	if _, err := p.SelectTag(true); err != nil {
		return 0, 0, err
	}
	if pwd != nil {
		if _, err := p.PwdAuth(*pwd); err != nil {
			return 0, 0, fmt.Errorf("PWD_AUTH failed: %w", err)
		}
	}

	// Skip UID/lock/CC pages 0..3 and trailing config pages (last 4/5 pages on NTAG21x).
	endPage := len(dump.Pages)
	if dump.HasULVersion && endPage > 16 {
		endPage -= 5
	}
	written, failed := 0, 0
	for pg := 4; pg < endPage; pg++ {
		if ctx.Err() != nil {
			return written, failed, ctx.Err()
		}
		if len(dump.Pages[pg]) != 4 {
			continue
		}
		var data [4]byte
		copy(data[:], dump.Pages[pg])
		if err := p.WriteUltralightPage(byte(pg), data); err != nil {
			failed++
		} else {
			written++
		}
		if progressCb != nil {
			progressCb(ReadProgress{Stage: "Write Pages", Done: pg - 3, Total: endPage - 4, BlocksRead: written})
		}
	}
	return written, failed, nil
}

// WipeUltralight writes empty NDEF TLV (03 00 FE 00) at page 4 and zeros remaining user pages.
func WipeUltralight(ctx context.Context, bus Bus, rxGainIdx int, pwd *[4]byte) (int, error) {
	if err := bus.Open(); err != nil {
		return 0, err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return 0, err
	}
	if _, err := p.SelectTag(true); err != nil {
		return 0, err
	}
	if pwd != nil {
		if _, err := p.PwdAuth(*pwd); err != nil {
			return 0, fmt.Errorf("PWD_AUTH failed: %w", err)
		}
	}

	userEnd := 16
	if ver, _, err := p.TransceiveWithCRC([]byte{ulCmdGetVersion}, 20*time.Millisecond); err == nil && len(ver) == 8 {
		var v [8]byte
		copy(v[:], ver)
		if _, total := IdentifyUltralightVersion(v); total > 8 {
			userEnd = total - 5
		}
	} else {
		_, _ = p.SelectTag(true)
	}

	// Write empty NDEF TLV to page 4, zeros up to userEnd.
	wiped := 0
	for pg := 4; pg < userEnd; pg++ {
		if ctx.Err() != nil {
			return wiped, ctx.Err()
		}
		var data [4]byte
		if pg == 4 {
			data = [4]byte{0x03, 0x00, 0xFE, 0x00}
		}
		if err := p.WriteUltralightPage(byte(pg), data); err != nil {
			break
		}
		wiped++
	}
	return wiped, nil
}

// TryNTAGPasswordDict tests a password list against PWD_AUTH (0x1B) on the active tag.
func TryNTAGPasswordDict(ctx context.Context, bus Bus, rxGainIdx int, pwds [][4]byte) ([4]byte, [2]byte, bool, error) {
	var found [4]byte
	var pack [2]byte
	if err := bus.Open(); err != nil {
		return found, pack, false, err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return found, pack, false, err
	}
	for _, pw := range pwds {
		if ctx.Err() != nil {
			return found, pack, false, ctx.Err()
		}
		if _, err := p.SelectTag(true); err != nil {
			return found, pack, false, err
		}
		if pk, err := p.PwdAuth(pw); err == nil {
			return pw, pk, true, nil
		}
	}
	return found, pack, false, nil
}

func bytesEqual4(a, b []byte) bool {
	if len(a) < 4 || len(b) < 4 {
		return false
	}
	return binary.LittleEndian.Uint32(a[:4]) == binary.LittleEndian.Uint32(b[:4])
}
