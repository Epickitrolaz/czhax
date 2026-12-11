package nfc

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// SaveNFCFile writes dump in Flipper Zero .nfc v4 format (compatible with Stock & Momentum firmware).
func SaveNFCFile(path string, dump CardDump) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("Filetype: Flipper NFC device\n")
	b.WriteString("Version: 4\n")
	b.WriteString("# Device type can be ISO14443-3A, ISO14443-3B, ISO14443-4A, ISO14443-4B, ISO15693-3, FeliCa, NTAG/Ultralight, Mifare Classic, Mifare Plus, Mifare DESFire, SLIX, ST25TB, EMV\n")
	devType := dump.DeviceType
	if devType == "" {
		devType = string(dump.Family)
	}
	if devType == "DESFire" {
		devType = "Mifare DESFire"
	}
	fmt.Fprintf(&b, "Device type: %s\n", devType)
	b.WriteString("# UID is common for all formats\n")
	fmt.Fprintf(&b, "UID: %s\n", FormatHex(dump.UID, " "))
	b.WriteString("# ISO14443-3A specific data\n")
	fmt.Fprintf(&b, "ATQA: %02X %02X\n", dump.ATQA[0], dump.ATQA[1])
	fmt.Fprintf(&b, "SAK: %02X\n", dump.SAK)
	if len(dump.ATS) > 0 {
		fmt.Fprintf(&b, "ATS: %s\n", FormatHex(dump.ATS, " "))
	}

	switch dump.Family {
	case FamilyMifareClassic:
		size := dump.MifareSize
		if size == "" {
			size = "1K"
		}
		b.WriteString("# Mifare Classic specific data\n")
		fmt.Fprintf(&b, "Mifare Classic type: %s\n", size)
		b.WriteString("Data format version: 2\n")
		b.WriteString("# Mifare Classic blocks, '??' means unknown data\n")
		total := TotalBlocks(size)
		if len(dump.Blocks) > total {
			total = len(dump.Blocks)
		}
		for i := 0; i < total; i++ {
			if i < len(dump.Blocks) && len(dump.Blocks[i]) == 16 {
				fmt.Fprintf(&b, "Block %d: %s\n", i, FormatHex(dump.Blocks[i], " "))
			} else {
				fmt.Fprintf(&b, "Block %d: ?? ?? ?? ?? ?? ?? ?? ?? ?? ?? ?? ?? ?? ?? ?? ??\n", i)
			}
		}

	case FamilyUltralight:
		b.WriteString("# NTAG/Ultralight specific data\n")
		b.WriteString("Data format version: 2\n")
		if dump.Subtype != "" {
			fmt.Fprintf(&b, "Device type: %s\n", dump.Subtype)
		}
		if dump.HasSignature {
			fmt.Fprintf(&b, "Signature: %s\n", FormatHex(dump.Signature[:], " "))
		}
		if dump.HasULVersion {
			fmt.Fprintf(&b, "Mifare version: %s\n", FormatHex(dump.ULVersion[:], " "))
		}
		if dump.HasCounters {
			for i := 0; i < 3; i++ {
				fmt.Fprintf(&b, "Counter %d: %d\n", i, dump.Counters[i])
				fmt.Fprintf(&b, "Tearing %d: %02X\n", i, dump.Tearing[i])
			}
		}
		total := dump.PagesTotal
		if total == 0 {
			total = len(dump.Pages)
		}
		fmt.Fprintf(&b, "Pages total: %d\n", total)
		fmt.Fprintf(&b, "Pages read: %d\n", len(dump.Pages))
		for i, pg := range dump.Pages {
			if len(pg) == 4 {
				fmt.Fprintf(&b, "Page %d: %s\n", i, FormatHex(pg, " "))
			} else {
				fmt.Fprintf(&b, "Page %d: ?? ?? ?? ??\n", i)
			}
		}
	}

	if dump.MagicType != "" {
		fmt.Fprintf(&b, "# CZHax-Magic: %s\n", dump.MagicType)
	}
	if dump.PRNGType != "" {
		fmt.Fprintf(&b, "# CZHax-PRNG: %s\n", dump.PRNGType)
	}
	if dump.EMV != nil {
		if dump.EMV.AppLabel != "" {
			fmt.Fprintf(&b, "# EMV-App: %s\n", dump.EMV.AppLabel)
		}
		if dump.EMV.Expiry != "" {
			fmt.Fprintf(&b, "# EMV-Exp: %s\n", dump.EMV.Expiry)
		}
		if dump.EMV.PAN != "" {
			fmt.Fprintf(&b, "# EMV-PAN: %s\n", dump.EMV.MaskedPAN())
		}
	}

	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// LoadNFCFile parses a Flipper Zero .nfc (v2/v3/v4) file or Chameleon Ultra .json file.
func LoadNFCFile(path string) (CardDump, error) {
	if strings.EqualFold(filepath.Ext(path), ".json") {
		return LoadChameleonJSON(path)
	}
	f, err := os.Open(path)
	if err != nil {
		return CardDump{}, err
	}
	defer f.Close()

	dump := CardDump{Path: path}
	if info, err := f.Stat(); err == nil {
		dump.ReadAt = info.ModTime()
	}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	blocksMap := make(map[int][]byte)
	pagesMap := make(map[int][]byte)
	maxBlk, maxPg := -1, -1

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			if strings.HasPrefix(line, "# CZHax-Magic:") {
				dump.MagicType = strings.TrimSpace(strings.TrimPrefix(line, "# CZHax-Magic:"))
			} else if strings.HasPrefix(line, "# CZHax-PRNG:") {
				dump.PRNGType = strings.TrimSpace(strings.TrimPrefix(line, "# CZHax-PRNG:"))
			}
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)

		switch {
		case k == "Device type":
			if dump.DeviceType == "" {
				dump.DeviceType = v
			} else {
				// Second "Device type:" inside NTAG/Ultralight section specifies exact model.
				dump.Subtype = v
			}
		case k == "UID":
			dump.UID = parseSpacedHex(v)
		case k == "ATQA":
			b := parseSpacedHex(v)
			if len(b) >= 2 {
				dump.ATQA[0], dump.ATQA[1] = b[0], b[1]
			}
		case k == "SAK":
			b := parseSpacedHex(v)
			if len(b) >= 1 {
				dump.SAK = b[0]
			}
		case k == "ATS":
			dump.ATS = parseSpacedHex(v)
		case k == "Mifare Classic type":
			dump.MifareSize = v
			dump.Subtype = v
		case k == "Pages total":
			dump.PagesTotal, _ = strconv.Atoi(v)
		case k == "Pages read":
			dump.PagesRead, _ = strconv.Atoi(v)
		case k == "Mifare version":
			if b := parseSpacedHex(v); len(b) == 8 {
				copy(dump.ULVersion[:], b)
				dump.HasULVersion = true
			}
		case k == "Signature":
			if b := parseSpacedHex(v); len(b) == 32 {
				copy(dump.Signature[:], b)
				dump.HasSignature = true
			}
		case strings.HasPrefix(k, "Counter "):
			idx, _ := strconv.Atoi(strings.TrimPrefix(k, "Counter "))
			if idx >= 0 && idx < 3 {
				n, _ := strconv.ParseUint(v, 10, 32)
				dump.Counters[idx] = uint32(n)
				dump.HasCounters = true
			}
		case strings.HasPrefix(k, "Tearing "):
			idx, _ := strconv.Atoi(strings.TrimPrefix(k, "Tearing "))
			if idx >= 0 && idx < 3 {
				if b := parseSpacedHex(v); len(b) >= 1 {
					dump.Tearing[idx] = b[0]
				}
			}
		case strings.HasPrefix(k, "Block "):
			idx, err := strconv.Atoi(strings.TrimPrefix(k, "Block "))
			if err == nil && idx >= 0 {
				if idx > maxBlk {
					maxBlk = idx
				}
				if !strings.Contains(v, "??") {
					if b := parseSpacedHex(v); len(b) == 16 {
						blocksMap[idx] = b
					}
				}
			}
		case strings.HasPrefix(k, "Page "):
			idx, err := strconv.Atoi(strings.TrimPrefix(k, "Page "))
			if err == nil && idx >= 0 {
				if idx > maxPg {
					maxPg = idx
				}
				if !strings.Contains(v, "??") {
					if b := parseSpacedHex(v); len(b) == 4 {
						pagesMap[idx] = b
					}
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return dump, err
	}
	if len(dump.UID) == 0 && dump.DeviceType == "" {
		return dump, errors.New("not a valid Flipper .nfc file")
	}

	switch {
	case strings.Contains(dump.DeviceType, "Classic") || maxBlk >= 0:
		dump.Family = FamilyMifareClassic
		if dump.MifareSize == "" {
			if maxBlk >= 128 {
				dump.MifareSize = "4K"
			} else if maxBlk >= 64 {
				dump.MifareSize = "2K"
			} else if maxBlk >= 20 {
				dump.MifareSize = "1K"
			} else {
				dump.MifareSize = "Mini"
			}
		}
		total := TotalBlocks(dump.MifareSize)
		if maxBlk+1 > total {
			total = maxBlk + 1
		}
		dump.Blocks = make([][]byte, total)
		for idx, b := range blocksMap {
			dump.Blocks[idx] = b
		}
		numSec := SectorCount(dump.MifareSize)
		dump.SectorKeys = make([]SectorKeyPair, numSec)
		for s := 0; s < numSec; s++ {
			first, cnt := SectorBlocks(s)
			trIdx := first + cnt - 1
			if trIdx < len(dump.Blocks) && len(dump.Blocks[trIdx]) == 16 {
				tr := dump.Blocks[trIdx]
				copy(dump.SectorKeys[s].KeyA[:], tr[0:6])
				dump.SectorKeys[s].HasKeyA = true
				copy(dump.SectorKeys[s].KeyB[:], tr[10:16])
				dump.SectorKeys[s].HasKeyB = true
			}
		}
	case strings.Contains(dump.DeviceType, "NTAG") || strings.Contains(dump.DeviceType, "Ultralight") || maxPg >= 0:
		dump.Family = FamilyUltralight
		if maxPg >= 0 {
			dump.Pages = make([][]byte, maxPg+1)
			for idx, pg := range pagesMap {
				dump.Pages[idx] = pg
			}
			dump.PagesRead = len(dump.Pages)
		}
		if len(dump.Pages) > 4 {
			var userMem []byte
			for i := 4; i < len(dump.Pages); i++ {
				if len(dump.Pages[i]) == 4 {
					userMem = append(userMem, dump.Pages[i]...)
				}
			}
			if msg, ok := ParseType2NDEF(userMem); ok {
				dump.NDEF = &msg
			}
		}
	case strings.Contains(dump.DeviceType, "DESFire"):
		dump.Family = FamilyDESFire
	case strings.Contains(dump.DeviceType, "EMV"):
		dump.Family = FamilyEMV
	case strings.Contains(dump.DeviceType, "14443-4"):
		dump.Family = FamilyISODep
	default:
		dump.Family = FamilyISO14443A
	}

	return dump, nil
}

// ChameleonJSON models the Chameleon Ultra GUI .json dump format.
type ChameleonJSON struct {
	Created string `json:"Created,omitempty"`
	FileType string `json:"FileType"`
	Card    struct {
		UID  string `json:"UID"`
		ATQA string `json:"ATQA"`
		SAK  string `json:"SAK"`
		ATS  string `json:"ATS,omitempty"`
	} `json:"Card"`
	Blocks map[string]string `json:"blocks,omitempty"`
	Pages  map[string]string `json:"pages,omitempty"`
}

// ExportChameleonJSON writes dump in Chameleon Ultra GUI JSON format.
func ExportChameleonJSON(path string, dump CardDump) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var cj ChameleonJSON
	cj.Created = "CZHax"
	cj.Card.UID = FormatHex(dump.UID, "")
	cj.Card.ATQA = fmt.Sprintf("%02X%02X", dump.ATQA[0], dump.ATQA[1])
	cj.Card.SAK = fmt.Sprintf("%02X", dump.SAK)
	if len(dump.ATS) > 0 {
		cj.Card.ATS = FormatHex(dump.ATS, "")
	}
	switch dump.Family {
	case FamilyMifareClassic:
		cj.FileType = "mfcard"
		cj.Blocks = make(map[string]string, len(dump.Blocks))
		for i, blk := range dump.Blocks {
			if len(blk) == 16 {
				cj.Blocks[strconv.Itoa(i)] = FormatHex(blk, "")
			}
		}
	case FamilyUltralight:
		cj.FileType = "ntag"
		cj.Pages = make(map[string]string, len(dump.Pages))
		for i, pg := range dump.Pages {
			if len(pg) == 4 {
				cj.Pages[strconv.Itoa(i)] = FormatHex(pg, "")
			}
		}
	default:
		cj.FileType = "hf_tag"
	}
	b, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// LoadChameleonJSON imports a Chameleon Ultra GUI .json dump.
func LoadChameleonJSON(path string) (CardDump, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return CardDump{}, err
	}
	var cj ChameleonJSON
	if err := json.Unmarshal(raw, &cj); err != nil {
		return CardDump{}, err
	}
	uid, _ := hex.DecodeString(strings.ReplaceAll(cj.Card.UID, " ", ""))
	atqaB, _ := hex.DecodeString(strings.ReplaceAll(cj.Card.ATQA, " ", ""))
	sakB, _ := hex.DecodeString(strings.ReplaceAll(cj.Card.SAK, " ", ""))
	if len(uid) == 0 {
		return CardDump{}, errors.New("missing Card.UID in Chameleon JSON")
	}
	dump := CardDump{
		Path: path,
		UID:  uid,
	}
	if len(atqaB) >= 2 {
		dump.ATQA[0], dump.ATQA[1] = atqaB[0], atqaB[1]
	}
	if len(sakB) >= 1 {
		dump.SAK = sakB[0]
	}
	if len(cj.Blocks) > 0 {
		dump.Family = FamilyMifareClassic
		dump.DeviceType = "Mifare Classic"
		maxIdx := 63
		for k := range cj.Blocks {
			if idx, err := strconv.Atoi(k); err == nil && idx > maxIdx {
				maxIdx = idx
			}
		}
		if maxIdx >= 128 {
			dump.MifareSize = "4K"
		} else {
			dump.MifareSize = "1K"
		}
		dump.Subtype = dump.MifareSize
		dump.Blocks = make([][]byte, TotalBlocks(dump.MifareSize))
		for k, v := range cj.Blocks {
			if idx, err := strconv.Atoi(k); err == nil && idx >= 0 && idx < len(dump.Blocks) {
				if b, err := hex.DecodeString(strings.TrimSpace(v)); err == nil && len(b) == 16 {
					dump.Blocks[idx] = b
				}
			}
		}
		numSec := SectorCount(dump.MifareSize)
		dump.SectorKeys = make([]SectorKeyPair, numSec)
		for s := 0; s < numSec; s++ {
			first, cnt := SectorBlocks(s)
			trIdx := first + cnt - 1
			if trIdx < len(dump.Blocks) && len(dump.Blocks[trIdx]) == 16 {
				copy(dump.SectorKeys[s].KeyA[:], dump.Blocks[trIdx][0:6])
				dump.SectorKeys[s].HasKeyA = true
				copy(dump.SectorKeys[s].KeyB[:], dump.Blocks[trIdx][10:16])
				dump.SectorKeys[s].HasKeyB = true
			}
		}
	} else if len(cj.Pages) > 0 {
		dump.Family = FamilyUltralight
		dump.DeviceType = "NTAG/Ultralight"
		maxPg := -1
		for k := range cj.Pages {
			if idx, err := strconv.Atoi(k); err == nil && idx > maxPg {
				maxPg = idx
			}
		}
		if maxPg >= 0 {
			dump.Pages = make([][]byte, maxPg+1)
			for k, v := range cj.Pages {
				if idx, err := strconv.Atoi(k); err == nil && idx >= 0 && idx <= maxPg {
					if b, err := hex.DecodeString(strings.TrimSpace(v)); err == nil && len(b) == 4 {
						dump.Pages[idx] = b
					}
				}
			}
			dump.PagesTotal = len(dump.Pages)
			dump.PagesRead = len(dump.Pages)
		}
	} else {
		dump.Family, dump.DeviceType, dump.Subtype, _ = IdentifyFromATQASAK(dump.ATQA, dump.SAK)
	}
	return dump, nil
}

func parseSpacedHex(s string) []byte {
	parts := strings.Fields(s)
	out := make([]byte, 0, len(parts))
	for _, p := range parts {
		v, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			continue
		}
		out = append(out, byte(v))
	}
	return out
}

// ListNFCFiles returns saved .nfc and .json dumps in dir, newest first.
func ListNFCFiles(dir string) []CardDump {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []CardDump
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".nfc" && ext != ".json" {
			continue
		}
		p := filepath.Join(dir, e.Name())
		d, err := LoadNFCFile(p)
		if err != nil {
			continue
		}
		if info, err := e.Info(); err == nil {
			d.ReadAt = info.ModTime()
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ReadAt.Equal(out[j].ReadAt) {
			return out[i].ReadAt.After(out[j].ReadAt)
		}
		return out[i].Path > out[j].Path
	})
	return out
}

// DeleteNFCFile removes a saved NFC dump file.
func DeleteNFCFile(path string) error {
	return os.Remove(path)
}

// NewNFCFilename builds a default filename for SaveDialog.
func NewNFCFilename(dump CardDump) string {
	prefix := "nfc"
	if uid := dump.UIDHex(""); uid != "" {
		prefix = "nfc-" + uid
	}
	return fmt.Sprintf("%s-%s.nfc", prefix, time.Now().Format("20060102-150405"))
}
