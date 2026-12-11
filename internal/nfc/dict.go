package nfc

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// embeddedClassicKeys contains standard Flipper Zero, Momentum, Chameleon Ultra,
// MAD, NDEF, transit, hotel, and common vendor MIFARE Classic 6-byte keys.
var embeddedClassicKeys = []string{
	// Core factory / standard keys
	"FFFFFFFFFFFF",
	"A0A1A2A3A4A5",
	"D3F7D3F7D3F7",
	"000000000000",
	"B0B1B2B3B4B5",
	"4D3A99C351DD",
	"1A982C7E459A",
	"AABBCCDDEEFF",
	"714C5C886E97",
	"587EE5F9350F",
	"A0478CC39091",
	"533CB6C723F6",
	"8FD0A4F256E9",
	// Flipper / Proxmark / Chameleon extended common keys
	"123456789ABC",
	"010203040506",
	"112233445566",
	"665544332211",
	"111111111111",
	"222222222222",
	"333333333333",
	"444444444444",
	"555555555555",
	"666666666666",
	"777777777777",
	"888888888888",
	"999999999999",
	"AAAAAAAAAAAA",
	"BBBBBBBBBBBB",
	"CCCCCCCCCCCC",
	"DDDDDDDDDDDD",
	"EEEEEEEEEEEE",
	"001122334455",
	"FFEEDDCCBBAA",
	"B5FF67CBA951",
	"E1D2C3B4A596",
	"76543210FEDC",
	"96A301BCE267",
	"A22AE129C013",
	"49FAE4E3849F",
	"38F30D433C3D",
	"5A7D5B9E1234",
	"484558414354", // "HEXACT"
	"534146455246", // "SAFERF"
	"4D4946415245", // "MIFARE"
	"4348414D454C", // "CHAMEL"
	"464C49505045", // "FLIPPE"
	// Common transit / access / hospitality / laundry / EV charger keys
	"FC00018778F7",
	"0297927C0F77",
	"EE0042F88840",
	"314B49474956",
	"1284F0041456",
	"4B0B20107CCB",
	"2B7F32539070",
	"1C5F42581242",
	"A6A6A6A6A6A6",
	"6B6E6F776E21",
	"50524F584D4B",
	"26973EA74321",
	"EB0A8F12B37E",
	"0C271194A356",
	"5C8FF9990DA2",
	"D01AFEEB890A",
	"75CCB59C9BED",
	"4B791BEA7BCC",
	"973B66202C88",
	"5D2B5427E328",
	"89C145716641",
	"9801F785239B",
	"9A4369E60155",
	"3D60E329F954",
	"E56AC127DD45",
	"77D521164816",
	"E0A6C49D288C",
	"A8D456F11C85",
	"F47561739C2A",
	"D855A5D57C6A",
	"010203040507",
	"199404281970",
	"198401011984",
	"202020202020",
	"4E46435F4B45", // "NFC_KE"
	"4B45595F4141", // "KEY_AA"
	"4B45595F4242", // "KEY_BB"
	"6A1987C40A21",
	"7F33625BC129",
	"163251073812",
	"434C494E4B31",
	"A64598A77478",
	"B875599C4A18",
	"5E49F44625A1",
	"8829DA9DAF76",
	"931A1D51E933",
	"B71636499A3B",
	"C4487158034E",
	"891F0B3B08E3",
	"7472616E7369", // "transi"
	"616363657373", // "access"
	"706173737764", // "passwd"
	"6D6173746572", // "master"
	"64656661756C", // "defaul"
}

// embeddedNTAGPasswords contains common NTAG21x / Ultralight EV1 4-byte passwords.
var embeddedNTAGPasswords = []string{
	"FFFFFFFF",
	"00000000",
	"12345678",
	"87654321",
	"11111111",
	"AAAAAAAA",
	"AABBCCDD",
	"55555555",
	"01020304",
	"4E585021", // "NXP!"
	"4D494641", // "MIFA"
	"4E544147", // "NTAG"
	"414D4949", // "AMII"
	"4C45474F", // "LEGO"
}

// ParseKey6 parses a 12-hex-char MIFARE Classic key (ignoring spaces/colons).
func ParseKey6(s string) ([6]byte, bool) {
	var key [6]byte
	clean := strings.Map(func(r rune) rune {
		if r == ' ' || r == ':' || r == '-' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if len(clean) != 12 {
		return key, false
	}
	b, err := hex.DecodeString(clean)
	if err != nil || len(b) != 6 {
		return key, false
	}
	copy(key[:], b)
	return key, true
}

// ParsePassword4 parses an 8-hex-char NTAG/Ultralight 4-byte password.
func ParsePassword4(s string) ([4]byte, bool) {
	var pwd [4]byte
	clean := strings.Map(func(r rune) rune {
		if r == ' ' || r == ':' || r == '-' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if len(clean) != 8 {
		return pwd, false
	}
	b, err := hex.DecodeString(clean)
	if err != nil || len(b) != 4 {
		return pwd, false
	}
	copy(pwd[:], b)
	return pwd, true
}

// DictStats summarizes loaded embedded and user key dictionaries.
type DictStats struct {
	EmbeddedKeys int
	UserFiles    int
	UserKeys     int // unique user keys not already in built-in dictionary
	AllUserKeys  int // total unique keys across all user files
	TotalKeys    int
	FileNames    []string
}

// KeyList represents a selectable MIFARE Classic key dictionary (built-in, merged, or custom file).
type KeyList struct {
	Name   string
	Path   string // empty for virtual presets ("All (User+Built-in)", "Built-in", "All Custom")
	Custom bool   // true for user-editable files inside dictDir
	Keys   [][6]byte
}

// ListKeyLists returns selectable key lists in priority order:
//   - "User+Built-in" (custom user keys tested first, followed by built-in keys)
//   - "Built-in" (embedded keys only)
//   - "All Custom" (when 2+ custom files exist)
//   - One entry per *.dic / *.txt / *.nfc file inside dictDir
func ListKeyLists(dictDir string) ([]KeyList, DictStats) {
	var stats DictStats
	builtinSeen := make(map[[6]byte]struct{}, len(embeddedClassicKeys))
	builtin := make([][6]byte, 0, len(embeddedClassicKeys))
	for _, hexKey := range embeddedClassicKeys {
		if k, ok := ParseKey6(hexKey); ok {
			if _, dup := builtinSeen[k]; !dup {
				builtinSeen[k] = struct{}{}
				builtin = append(builtin, k)
				stats.EmbeddedKeys++
			}
		}
	}

	var customLists []KeyList
	userSeen := make(map[[6]byte]struct{})
	var allUser [][6]byte

	if dictDir != "" {
		entries, err := os.ReadDir(dictDir)
		if err == nil {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				ext := strings.ToLower(filepath.Ext(e.Name()))
				if ext == ".dic" || ext == ".txt" || ext == ".nfc" {
					names = append(names, e.Name())
				}
			}
			sort.Strings(names)
			for _, name := range names {
				full := filepath.Join(dictDir, name)
				loaded := LoadKeyFile(full)
				stats.UserFiles++
				stats.FileNames = append(stats.FileNames, name)
				for _, k := range loaded {
					if _, dup := userSeen[k]; !dup {
						userSeen[k] = struct{}{}
						allUser = append(allUser, k)
						if _, inBuiltin := builtinSeen[k]; !inBuiltin {
							stats.UserKeys++
						}
					}
				}
				customLists = append(customLists, KeyList{
					Name:   name,
					Path:   full,
					Custom: true,
					Keys:   loaded,
				})
			}
		}
	}

	// Build merged list with user keys FIRST so custom keys are tested immediately.
	merged := make([][6]byte, 0, len(allUser)+len(builtin))
	mergedSeen := make(map[[6]byte]struct{}, len(allUser)+len(builtin))
	for _, k := range allUser {
		if _, dup := mergedSeen[k]; !dup {
			mergedSeen[k] = struct{}{}
			merged = append(merged, k)
		}
	}
	for _, k := range builtin {
		if _, dup := mergedSeen[k]; !dup {
			mergedSeen[k] = struct{}{}
			merged = append(merged, k)
		}
	}
	stats.AllUserKeys = len(allUser)
	stats.TotalKeys = len(merged)

	lists := []KeyList{
		{Name: "All (User+Built-in)", Keys: merged},
		{Name: "Built-in", Keys: builtin},
	}
	if len(allUser) > 0 {
		lists = append(lists, KeyList{Name: "All Custom", Keys: allUser})
	}
	lists = append(lists, customLists...)
	return lists, stats
}

// LoadClassicDictionary returns deduplicated MIFARE Classic keys (user keys first, then built-in).
func LoadClassicDictionary(dictDir string) ([][6]byte, DictStats) {
	lists, stats := ListKeyLists(dictDir)
	return lists[0].Keys, stats
}

// LoadKeyFile reads and deduplicates 6-byte keys from a .dic/.txt/.nfc file.
func LoadKeyFile(path string) [][6]byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	seen := make(map[[6]byte]struct{})
	var out [][6]byte
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		if k, ok := ParseKey6(line); ok {
			if _, dup := seen[k]; !dup {
				seen[k] = struct{}{}
				out = append(out, k)
			}
		}
	}
	return out
}

// CreateKeyListFile creates a new custom .dic file inside dictDir.
func CreateKeyListFile(dictDir, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", errors.New("enter a valid file name")
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".dic" && ext != ".txt" && ext != ".nfc" {
		name += ".dic"
	}
	if err := os.MkdirAll(dictDir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dictDir, name)
	if _, err := os.Stat(p); err == nil {
		return p, fmt.Errorf("%s already exists", name)
	}
	hdr := "# CZHax / Flipper MIFARE Classic key list (12 hex chars per line)\n"
	if err := os.WriteFile(p, []byte(hdr), 0o644); err != nil {
		return "", err
	}
	return p, nil
}

// SaveKeyListFile writes keys as uppercase 12-hex lines to path.
func SaveKeyListFile(path string, keys [][6]byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# CZHax / Flipper MIFARE Classic key list (12 hex chars per line)\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "%s\n", FormatHex(k[:], ""))
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// AppendKeyToList adds key to a custom key list file if not already present.
func AppendKeyToList(path string, key [6]byte) (bool, error) {
	cur := LoadKeyFile(path)
	for _, k := range cur {
		if k == key {
			return false, nil
		}
	}
	cur = append(cur, key)
	return true, SaveKeyListFile(path, cur)
}

// RemoveKeyFromList deletes the key at index idx from a custom key list file.
func RemoveKeyFromList(path string, idx int) error {
	cur := LoadKeyFile(path)
	if idx < 0 || idx >= len(cur) {
		return errors.New("key index out of range")
	}
	cur = append(cur[:idx], cur[idx+1:]...)
	return SaveKeyListFile(path, cur)
}

// ExportDumpKeysToDict saves all unique KeyA/KeyB entries from dump into a custom .dic file.
func ExportDumpKeysToDict(dictDir, name string, dump CardDump) (string, int, error) {
	seen := make(map[[6]byte]struct{})
	var keys [][6]byte
	for _, sk := range dump.SectorKeys {
		if sk.HasKeyA {
			if _, ok := seen[sk.KeyA]; !ok {
				seen[sk.KeyA] = struct{}{}
				keys = append(keys, sk.KeyA)
			}
		}
		if sk.HasKeyB {
			if _, ok := seen[sk.KeyB]; !ok {
				seen[sk.KeyB] = struct{}{}
				keys = append(keys, sk.KeyB)
			}
		}
	}
	if len(keys) == 0 {
		return "", 0, errors.New("dump has no recovered keys")
	}
	p, err := CreateKeyListFile(dictDir, name)
	if err != nil {
		// If file already exists, append new keys to it.
		if p != "" {
			added := 0
			for _, k := range keys {
				if ok, aerr := AppendKeyToList(p, k); aerr == nil && ok {
					added++
				}
			}
			return p, added, nil
		}
		return "", 0, err
	}
	return p, len(keys), SaveKeyListFile(p, keys)
}

// DeleteKeyList removes a custom key list file.
func DeleteKeyList(path string) error {
	return os.Remove(path)
}

// EmbeddedNTAGPasswords returns the built-in NTAG/Ultralight 4-byte password dictionary.
func EmbeddedNTAGPasswords() [][4]byte {
	out := make([][4]byte, 0, len(embeddedNTAGPasswords))
	for _, h := range embeddedNTAGPasswords {
		if p, ok := ParsePassword4(h); ok {
			out = append(out, p)
		}
	}
	return out
}
