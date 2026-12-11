package nfc

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// DESFire ISO7816-wrapped APDU commands.
var (
	dfAPDUGetVersion = []byte{0x90, 0x60, 0x00, 0x00, 0x00}
	dfAPDUContinue   = []byte{0x90, 0xAF, 0x00, 0x00, 0x00}
	dfAPDUGetAIDs    = []byte{0x90, 0x6A, 0x00, 0x00, 0x00}
)

// APDUPreset defines a quick-send APDU entry for the APDU Console.
type APDUPreset struct {
	Name string
	Hex  string
}

// APDUPresets lists common ISO14443-4A / smartcard test APDUs.
var APDUPresets = []APDUPreset{
	{Name: "Select PPSE", Hex: "00A404000E325041592E5359532E444446303100"},
	{Name: "DESFire Ver", Hex: "9060000000"},
	{Name: "DESFire AIDs", Hex: "906A000000"},
	{Name: "NDEF App", Hex: "00A4040007D276000085010100"},
	{Name: "Get UID", Hex: "FFCA000000"},
}

// ReadDESFire queries MIFARE DESFire version info and application IDs over ISO-DEP.
func ReadDESFire(p *PCD, pcb *byte) (*DESFireInfo, error) {
	// Part 1: Hardware info (7 bytes + SW 91 AF).
	r1, err := p.ISODepTransceive(pcb, dfAPDUGetVersion)
	if err != nil {
		return nil, err
	}
	if len(r1) < 9 || r1[len(r1)-2] != 0x91 || r1[len(r1)-1] != 0xAF {
		return nil, fmt.Errorf("unexpected DESFire version response (%s)", FormatHex(r1, " "))
	}
	r2, err := p.ISODepTransceive(pcb, dfAPDUContinue)
	if err != nil {
		return nil, err
	}
	if len(r2) < 9 || r2[len(r2)-2] != 0x91 || r2[len(r2)-1] != 0xAF {
		return nil, fmt.Errorf("unexpected DESFire SW part2")
	}
	r3, err := p.ISODepTransceive(pcb, dfAPDUContinue)
	if err != nil {
		return nil, err
	}
	if len(r3) < 16 || r3[len(r3)-2] != 0x91 || r3[len(r3)-1] != 0x00 {
		return nil, fmt.Errorf("unexpected DESFire SW part3")
	}

	info := &DESFireInfo{
		HWVendor:   r1[0],
		HWType:     r1[1],
		HWSubType:  r1[2],
		HWMajor:    r1[3],
		HWMinor:    r1[4],
		HWStorage:  r1[5],
		HWProtocol: r1[6],
		SWVendor:   r2[0],
		SWType:     r2[1],
		SWSubType:  r2[2],
		SWMajor:    r2[3],
		SWMinor:    r2[4],
		SWStorage:  r2[5],
		SWProtocol: r2[6],
		ProdWeek:   r3[12],
		ProdYear:   r3[13],
	}
	copy(info.UID[:], r3[0:7])
	copy(info.BatchNo[:], r3[7:12])
	info.StorageStr = desfireStorageSize(info.HWStorage)
	info.ModelStr = desfireModelName(info.SWMajor, info.StorageStr)

	// Query Application IDs (AIDs).
	if aidsResp, err := p.ISODepTransceive(pcb, dfAPDUGetAIDs); err == nil && len(aidsResp) >= 2 {
		sw1, sw2 := aidsResp[len(aidsResp)-2], aidsResp[len(aidsResp)-1]
		payload := aidsResp[:len(aidsResp)-2]
		if sw1 == 0x91 && (sw2 == 0x00 || sw2 == 0xAF) {
			for i := 0; i+3 <= len(payload); i += 3 {
				var aid [3]byte
				copy(aid[:], payload[i:i+3])
				info.AIDs = append(info.AIDs, aid)
			}
		}
		for sw1 == 0x91 && sw2 == 0xAF {
			more, err := p.ISODepTransceive(pcb, dfAPDUContinue)
			if err != nil || len(more) < 2 {
				break
			}
			sw1, sw2 = more[len(more)-2], more[len(more)-1]
			pl := more[:len(more)-2]
			for i := 0; i+3 <= len(pl); i += 3 {
				var aid [3]byte
				copy(aid[:], pl[i:i+3])
				info.AIDs = append(info.AIDs, aid)
			}
		}
	}

	return info, nil
}

func desfireStorageSize(code byte) string {
	switch code {
	case 0x16:
		return "2K"
	case 0x18:
		return "4K"
	case 0x1A:
		return "8K"
	case 0x1C:
		return "16K"
	case 0x1E:
		return "32K"
	default:
		bytes := 1 << (code >> 1)
		if bytes >= 1024 {
			return fmt.Sprintf("%dK", bytes/1024)
		}
		return fmt.Sprintf("%dB", bytes)
	}
}

func desfireModelName(swMajor byte, storage string) string {
	switch swMajor {
	case 0x00:
		return "DESFire MF3ICD40 " + storage
	case 0x01:
		return "DESFire EV1 " + storage
	case 0x02:
		return "DESFire EV2 " + storage
	case 0x03:
		return "DESFire EV3 " + storage
	default:
		return fmt.Sprintf("DESFire (v%d) %s", swMajor, storage)
	}
}

// ReadType4NDEF attempts to read an ISO14443-4A Type 4 Tag NDEF message.
func ReadType4NDEF(p *PCD, pcb *byte) (*NDEFMessage, bool) {
	// Select NDEF Tag Application AID D2760000850101.
	selApp := []byte{0x00, 0xA4, 0x04, 0x00, 0x07, 0xD2, 0x76, 0x00, 0x00, 0x85, 0x01, 0x01, 0x00}
	resp, err := p.ISODepTransceive(pcb, selApp)
	if err != nil || !swOK(resp) {
		return nil, false
	}
	// Select CC file E103.
	if r, err := p.ISODepTransceive(pcb, []byte{0x00, 0xA4, 0x00, 0x0C, 0x02, 0xE1, 0x03}); err != nil || !swOK(r) {
		return nil, false
	}
	ccResp, err := p.ISODepTransceive(pcb, []byte{0x00, 0xB0, 0x00, 0x00, 0x0F})
	if err != nil || !swOK(ccResp) || len(ccResp) < 17 {
		return nil, false
	}
	// NDEF file ID is at CC bytes 9..10.
	fileHi, fileLo := ccResp[9], ccResp[10]
	if r, err := p.ISODepTransceive(pcb, []byte{0x00, 0xA4, 0x00, 0x0C, 0x02, fileHi, fileLo}); err != nil || !swOK(r) {
		return nil, false
	}
	lenResp, err := p.ISODepTransceive(pcb, []byte{0x00, 0xB0, 0x00, 0x00, 0x02})
	if err != nil || !swOK(lenResp) || len(lenResp) < 4 {
		return nil, false
	}
	ndefLen := int(lenResp[0])<<8 | int(lenResp[1])
	if ndefLen <= 0 || ndefLen > 2048 {
		return nil, false
	}
	var raw []byte
	for off := 2; len(raw) < ndefLen; {
		chunk := ndefLen - len(raw)
		if chunk > 50 {
			chunk = 50
		}
		rd, err := p.ISODepTransceive(pcb, []byte{0x00, 0xB0, byte(off >> 8), byte(off), byte(chunk)})
		if err != nil || !swOK(rd) || len(rd) <= 2 {
			break
		}
		raw = append(raw, rd[:len(rd)-2]...)
		off += len(rd) - 2
	}
	if len(raw) == 0 {
		return nil, false
	}
	recs := ParseNDEFRecords(raw)
	if len(recs) == 0 {
		return nil, false
	}
	return &NDEFMessage{RawLen: len(raw), Records: recs}, true
}

func swOK(resp []byte) bool {
	if len(resp) < 2 {
		return false
	}
	return resp[len(resp)-2] == 0x90 && resp[len(resp)-1] == 0x00
}

// ParseHexAPDU parses a user-entered hex APDU string (allowing spaces/colons).
func ParseHexAPDU(s string) ([]byte, error) {
	clean := strings.Map(func(r rune) rune {
		if r == ' ' || r == ':' || r == '-' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if clean == "" {
		return nil, errors.New("empty APDU")
	}
	if len(clean)%2 != 0 {
		return nil, errors.New("odd hex length")
	}
	b, err := hex.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("invalid hex: %w", err)
	}
	return b, nil
}

// DescribeSW12 returns a concise description for common ISO7816 SW1/SW2 status words.
func DescribeSW12(resp []byte) string {
	if len(resp) < 2 {
		return "no SW"
	}
	sw1, sw2 := resp[len(resp)-2], resp[len(resp)-1]
	switch {
	case sw1 == 0x90 && sw2 == 0x00:
		return "9000 OK"
	case sw1 == 0x91 && sw2 == 0x00:
		return "9100 DESFire OK"
	case sw1 == 0x91 && sw2 == 0xAF:
		return "91AF Additional Frame"
	case sw1 == 0x61:
		return fmt.Sprintf("61%02X %dB avail", sw2, sw2)
	case sw1 == 0x6A && sw2 == 0x82:
		return "6A82 File/App not found"
	case sw1 == 0x6A && sw2 == 0x86:
		return "6A86 Wrong P1/P2"
	case sw1 == 0x67 && sw2 == 0x00:
		return "6700 Wrong length"
	case sw1 == 0x69 && sw2 == 0x82:
		return "6982 Security status"
	case sw1 == 0x6D && sw2 == 0x00:
		return "6D00 INS not supported"
	case sw1 == 0x6E && sw2 == 0x00:
		return "6E00 CLA not supported"
	default:
		return fmt.Sprintf("%02X%02X", sw1, sw2)
	}
}

// SendRawAPDU selects an ISO14443-4A card, runs RATS, and exchanges one APDU.
func SendRawAPDU(bus Bus, rxGainIdx int, apdu []byte) (uid []byte, ats []byte, resp []byte, err error) {
	if err := bus.Open(); err != nil {
		return nil, nil, nil, err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return nil, nil, nil, err
	}
	sel, err := p.SelectTag(true)
	if err != nil {
		return nil, nil, nil, err
	}
	uid = sel.UID
	if sel.SAK&0x20 == 0 {
		return uid, nil, nil, fmt.Errorf("tag SAK=0x%02X does not support ISO-DEP (RATS)", sel.SAK)
	}
	ats, err = p.RATS()
	if err != nil {
		return uid, nil, nil, fmt.Errorf("RATS: %w", err)
	}
	var pcb byte
	resp, err = p.ISODepTransceive(&pcb, apdu)
	return uid, ats, resp, err
}

// ReadTag auto-detects the card in field and reads all family-specific data.
// For MIFARE Classic, tests up to quickLimit keys when quickLimit > 0 (0 = all keys).
func ReadTag(ctx context.Context, bus Bus, rxGainIdx int, keys [][6]byte, pwdDict [][4]byte, progressCb func(ReadProgress), quickLimit ...int) (CardDump, error) {
	return ReadTagSeeded(ctx, bus, rxGainIdx, keys, pwdDict, nil, progressCb, quickLimit...)
}

// ReadTagSeeded auto-detects the card in field and reads all family-specific data,
// reusing one open bus session and optionally preserving already-cracked Classic keys from seed.
func ReadTagSeeded(ctx context.Context, bus Bus, rxGainIdx int, keys [][6]byte, pwdDict [][4]byte, seed *CardDump, progressCb func(ReadProgress), quickLimit ...int) (CardDump, error) {
	if err := bus.Open(); err != nil {
		return CardDump{}, err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return CardDump{}, err
	}

	sel, err := p.SelectTag(true)
	if err != nil {
		return CardDump{}, err
	}
	family, devType, subtype, size := IdentifyFromATQASAK(sel.ATQA, sel.SAK)

	if family == FamilyMifareClassic {
		if progressCb != nil {
			progressCb(ReadProgress{
				Stage:       "Crack",
				NumSectors:  SectorCount(size),
				TotalBlocks: TotalBlocks(size),
				Message:     fmt.Sprintf("%s %s", FormatHex(sel.UID, ""), subtype),
			})
		}
		limit := 0
		if len(quickLimit) > 0 {
			limit = quickLimit[0]
		}
		quick := keys
		if limit > 0 && len(quick) > limit {
			quick = quick[:limit]
		}
		return readMifareClassicOpen(ctx, p, sel, quick, seed, progressCb)
	}

	if family == FamilyUltralight {
		return readUltralightOpen(ctx, p, sel, nil, pwdDict, progressCb)
	}
	dump := CardDump{
		ReadAt:     time.Now(),
		Family:     family,
		DeviceType: devType,
		Subtype:    subtype,
		UID:        append([]byte(nil), sel.UID...),
		ATQA:       sel.ATQA,
		SAK:        sel.SAK,
	}

	if sel.SAK&0x20 != 0 {
		if ats, err := p.RATS(); err == nil {
			dump.ATS = ats
			var pcb byte
			if df, err := ReadDESFire(p, &pcb); err == nil {
				dump.Family = FamilyDESFire
				dump.DeviceType = "DESFire"
				dump.Subtype = df.ModelStr
				dump.DESFire = df
				if msg, ok := ReadType4NDEF(p, &pcb); ok {
					dump.NDEF = msg
				}
				return dump, nil
			}
			// Re-select fresh for EMV/Type4 probe in case DESFire probe perturbed card state.
			if _, err := p.SelectTag(true); err == nil {
				if _, err := p.RATS(); err == nil {
					pcb = 0
					if emv, err := ReadEMV(p, &pcb); err == nil && emv != nil {
						dump.Family = FamilyEMV
						dump.DeviceType = "EMV"
						if emv.AppLabel != "" {
							dump.Subtype = emv.AppLabel
						} else {
							dump.Subtype = "Payment Card"
						}
						dump.EMV = emv
						return dump, nil
					}
					if _, err := p.SelectTag(true); err == nil {
						if _, err := p.RATS(); err == nil {
							pcb = 0
							if msg, ok := ReadType4NDEF(p, &pcb); ok {
								dump.NDEF = msg
							}
						}
					}
				}
			}
		}
	}

	return dump, nil
}

// PollTags continuously polls for ISO14443-A tags until ctx is cancelled.
func PollTags(ctx context.Context, bus Bus, rxGainIdx int, onSeen func(TagLogEntry)) error {
	if err := bus.Open(); err != nil {
		return err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		if sel, err := p.SelectTag(true); err == nil {
			_ = p.HaltA()
			_, devType, sub, _ := IdentifyFromATQASAK(sel.ATQA, sel.SAK)
			label := devType
			if sub != "" && sub != devType {
				label = sub
			}
			if onSeen != nil {
				onSeen(TagLogEntry{
					Time:  time.Now(),
					UID:   sel.UID,
					ATQA:  sel.ATQA,
					SAK:   sel.SAK,
					Type:  label,
					Count: 1,
				})
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(140 * time.Millisecond):
		}
	}
}
