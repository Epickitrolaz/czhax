package nfc

import (
	"bytes"
	"encoding/hex"
	"errors"
	"strings"
)

var ppseAID = []byte("2PAY.SYS.DDF01")

type tlvNode struct {
	Tag   uint32
	Value []byte
}

func parseBERTLV(data []byte) []tlvNode {
	var out []tlvNode
	i := 0
	for i < len(data) {
		if data[i] == 0x00 || data[i] == 0xFF {
			i++
			continue
		}
		tag := uint32(data[i])
		i++
		if tag&0x1F == 0x1F {
			for i < len(data) {
				b := data[i]
				i++
				tag = (tag << 8) | uint32(b)
				if b&0x80 == 0 {
					break
				}
			}
		}
		if i >= len(data) {
			break
		}
		l := int(data[i])
		i++
		if l&0x80 != 0 {
			nBytes := l & 0x7F
			l = 0
			for j := 0; j < nBytes && i < len(data); j++ {
				l = (l << 8) | int(data[i])
				i++
			}
		}
		if l < 0 || i+l > len(data) {
			break
		}
		out = append(out, tlvNode{Tag: tag, Value: data[i : i+l]})
		i += l
	}
	return out
}

func findTLV(data []byte, target uint32) ([]byte, bool) {
	for _, n := range parseBERTLV(data) {
		if n.Tag == target {
			return n.Value, true
		}
		// Recurse into constructed tags (bit 5 of first byte set).
		first := n.Tag
		for first > 0xFF {
			first >>= 8
		}
		if first&0x20 != 0 {
			if v, ok := findTLV(n.Value, target); ok {
				return v, true
			}
		}
	}
	return nil, false
}

// ReadEMV performs passive contactless EMV public-data inspection (PPSE -> AID -> GPO -> AFL records).
func ReadEMV(p *PCD, pcb *byte) (*EMVInfo, error) {
	selPPSE := make([]byte, 0, 6+len(ppseAID))
	selPPSE = append(selPPSE, 0x00, 0xA4, 0x04, 0x00, byte(len(ppseAID)))
	selPPSE = append(selPPSE, ppseAID...)
	selPPSE = append(selPPSE, 0x00)

	ppseResp, err := p.ISODepTransceive(pcb, selPPSE)
	if err != nil || !swOK(ppseResp) {
		return nil, errors.New("not an EMV card (PPSE rejected)")
	}
	fci := ppseResp[:len(ppseResp)-2]
	aid, ok := findTLV(fci, 0x4F)
	if !ok || len(aid) == 0 {
		return nil, errors.New("no payment AID in PPSE")
	}

	info := &EMVInfo{AID: append([]byte(nil), aid...)}
	if lbl, ok := findTLV(fci, 0x50); ok {
		info.AppLabel = strings.TrimSpace(string(lbl))
	}

	// Select first payment AID.
	selAID := make([]byte, 0, 6+len(aid))
	selAID = append(selAID, 0x00, 0xA4, 0x04, 0x00, byte(len(aid)))
	selAID = append(selAID, aid...)
	selAID = append(selAID, 0x00)
	aidResp, err := p.ISODepTransceive(pcb, selAID)
	if err != nil || !swOK(aidResp) {
		return info, nil
	}
	aidFCI := aidResp[:len(aidResp)-2]
	if lbl, ok := findTLV(aidFCI, 0x50); ok && len(lbl) > 0 {
		info.AppLabel = strings.TrimSpace(string(lbl))
	} else if lbl, ok := findTLV(aidFCI, 0x9F12); ok && len(lbl) > 0 {
		info.AppLabel = strings.TrimSpace(string(lbl))
	}

	// Build PDOL payload for GET PROCESSING OPTIONS (80 A8 00 00 ...).
	pdolBytes := buildPDOLData(aidFCI)
	gpoData := make([]byte, 2+len(pdolBytes))
	gpoData[0] = 0x83
	gpoData[1] = byte(len(pdolBytes))
	copy(gpoData[2:], pdolBytes)

	gpoAPDU := make([]byte, 0, 6+len(gpoData))
	gpoAPDU = append(gpoAPDU, 0x80, 0xA8, 0x00, 0x00, byte(len(gpoData)))
	gpoAPDU = append(gpoAPDU, gpoData...)
	gpoAPDU = append(gpoAPDU, 0x00)

	gpoResp, err := p.ISODepTransceive(pcb, gpoAPDU)
	if err == nil && swOK(gpoResp) {
		gpoBody := gpoResp[:len(gpoResp)-2]
		extractEMVTags(gpoBody, info)

		var afl []byte
		if len(gpoBody) > 2 && gpoBody[0] == 0x80 {
			// Format 1: 80 <len> <AIP(2)> <AFL...>
			if len(gpoBody) > 4 {
				afl = gpoBody[4:]
			}
		} else {
			afl, _ = findTLV(gpoBody, 0x94)
		}

		// Read AFL records (4-byte entries: SFI<<3, firstRec, lastRec, offlineAuthCount).
		for i := 0; i+4 <= len(afl) && len(info.Records) < 12; i += 4 {
			sfi := afl[i] & 0xF8
			firstRec := afl[i+1]
			lastRec := afl[i+2]
			for rec := firstRec; rec <= lastRec && rec > 0; rec++ {
				rdAPDU := []byte{0x00, 0xB2, rec, sfi | 0x04, 0x00}
				recResp, err := p.ISODepTransceive(pcb, rdAPDU)
				if err != nil || !swOK(recResp) {
					continue
				}
				recBody := recResp[:len(recResp)-2]
				info.Records = append(info.Records, FormatHex(recBody, " "))
				extractEMVTags(recBody, info)
			}
		}
	}

	return info, nil
}

func buildPDOLData(fci []byte) []byte {
	pdol, ok := findTLV(fci, 0x9F38)
	if !ok || len(pdol) == 0 {
		return nil
	}
	var out []byte
	i := 0
	for i < len(pdol) {
		tag := uint32(pdol[i])
		i++
		if tag&0x1F == 0x1F && i < len(pdol) {
			tag = (tag << 8) | uint32(pdol[i])
			i++
		}
		if i >= len(pdol) {
			break
		}
		l := int(pdol[i])
		i++
		val := make([]byte, l)
		switch tag {
		case 0x9F66: // Terminal Transaction Qualifiers (contactless MSD/qVSDC)
			if l >= 4 {
				copy(val, []byte{0x36, 0x00, 0x40, 0x00})
			}
		case 0x9F02: // Amount Authorised
			if l >= 6 {
				val[l-1] = 0x01
			}
		case 0x9F1A, 0x5F2A: // Country / Currency (USD 0840)
			if l >= 2 {
				val[l-2], val[l-1] = 0x08, 0x40
			}
		case 0x9A: // Transaction Date YYMMDD
			if l >= 3 {
				copy(val, []byte{0x26, 0x01, 0x01})
			}
		case 0x9C: // Transaction Type (Purchase 00)
		case 0x9F37: // Unpredictable Number
			if l >= 4 {
				copy(val, []byte{0x12, 0x34, 0x56, 0x78})
			}
		}
		out = append(out, val...)
	}
	return out
}

func extractEMVTags(data []byte, info *EMVInfo) {
	if info.PAN == "" {
		if pan, ok := findTLV(data, 0x5A); ok {
			info.PAN = cleanBCDPan(pan)
		}
	}
	if trk2, ok := findTLV(data, 0x57); ok {
		s := strings.ToUpper(hex.EncodeToString(trk2))
		if dIdx := strings.IndexByte(s, 'D'); dIdx > 0 {
			if info.PAN == "" {
				info.PAN = s[:dIdx]
			}
			if info.Expiry == "" && dIdx+5 <= len(s) {
				yymm := s[dIdx+1 : dIdx+5]
				info.Expiry = yymm[2:4] + "/" + yymm[0:2]
			}
		}
	}
	if info.Expiry == "" {
		if exp, ok := findTLV(data, 0x5F24); ok && len(exp) >= 2 {
			h := hex.EncodeToString(exp[:2])
			if len(h) == 4 {
				info.Expiry = h[2:4] + "/" + h[0:2]
			}
		}
	}
	if info.Cardholder == "" {
		if ch, ok := findTLV(data, 0x5F20); ok {
			name := strings.TrimSpace(string(bytes.Trim(ch, "\x00 ")))
			if name != "" && name != "/" {
				info.Cardholder = name
			}
		}
	}
	if info.CountryCode == "" {
		if cc, ok := findTLV(data, 0x5F28); ok {
			info.CountryCode = strings.TrimLeft(hex.EncodeToString(cc), "0")
		}
	}
	if info.Currency == "" {
		if cur, ok := findTLV(data, 0x9F42); ok {
			info.Currency = strings.TrimLeft(hex.EncodeToString(cur), "0")
		}
	}
}

func cleanBCDPan(b []byte) string {
	return strings.TrimRight(strings.ToUpper(hex.EncodeToString(b)), "F")
}

// ParseEMVResponse is exported for testing TLV parsing on raw EMV record payloads.
func ParseEMVResponse(data []byte) EMVInfo {
	var info EMVInfo
	extractEMVTags(data, &info)
	return info
}
