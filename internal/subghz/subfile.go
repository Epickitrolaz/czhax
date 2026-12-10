package subghz

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Flipper Sub-GHz file presets. These are the preset names Flipper writes and
// that our CC1101 capture/replay path maps onto.
const (
	SubPresetOOK650  = "FuriHalSubGhzPresetOok650Async"
	SubPresetOOK270  = "FuriHalSubGhzPresetOok270Async"
	SubPreset2FSKDev = "FuriHalSubGhzPreset2FSKDev238Async"
)

// SubFile is a parsed Flipper Sub-GHz .sub file. Both raw captures and key
// files are supported for display; raw files can be replayed.
type SubFile struct {
	Path      string
	Filetype  string
	Version   int
	Frequency uint32 // Hz
	Preset    string
	Protocol  string
	Bit       int
	TE        int
	Key       []byte
	// Data/CRC/SecplusPacket1 are extra fields dynamic protocols write so a
	// second payload or checksum survives a round trip.
	Data           uint64
	CRC            uint32
	SecplusPacket1 uint64
	Manufacture    string
	Raw            []int32
}

// FrequencyMHz returns the file frequency in MHz.
func (f SubFile) FrequencyMHz() float64 {
	return float64(f.Frequency) / 1_000_000.0
}

// IsRaw reports whether the file carries RAW_Data timing pulses.
func (f SubFile) IsRaw() bool {
	return len(f.Raw) > 0 || strings.Contains(strings.ToUpper(f.Filetype), "RAW")
}

// LoadSubFile parses a Flipper .sub file.
func LoadSubFile(path string) (SubFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return SubFile{}, err
	}
	defer f.Close()

	out := SubFile{Path: path}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch key {
		case "Filetype":
			out.Filetype = val
		case "Version":
			out.Version, _ = strconv.Atoi(val)
		case "Frequency":
			n, _ := strconv.ParseUint(val, 10, 32)
			out.Frequency = uint32(n)
		case "Preset":
			out.Preset = val
		case "Protocol":
			out.Protocol = val
		case "Bit":
			out.Bit, _ = strconv.Atoi(val)
		case "TE":
			out.TE, _ = strconv.Atoi(val)
		case "Key":
			out.Key = parseKeyBytes(val)
		case "Data":
			out.Data = parseUint64Hex(val)
		case "CRC":
			n, _ := strconv.ParseUint(strings.TrimSpace(val), 0, 32)
			out.CRC = uint32(n)
		case "Secplus_packet_1":
			out.SecplusPacket1 = parseUint64Hex(val)
		case "Manufacture":
			out.Manufacture = val
		case "RAW_Data":
			out.Raw = append(out.Raw, parseRawLine(val)...)
		}
	}
	if err := sc.Err(); err != nil {
		return out, err
	}
	if out.Filetype == "" && len(out.Raw) == 0 && len(out.Key) == 0 {
		return out, errors.New("not a Flipper .sub file")
	}
	return out, nil
}

func parseKeyBytes(s string) []byte {
	parts := strings.Fields(s)
	out := make([]byte, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			continue
		}
		out = append(out, byte(n))
	}
	return out
}

func parseUint64Hex(s string) uint64 {
	parts := strings.Fields(s)
	if len(parts) == 1 {
		n, err := strconv.ParseUint(strings.TrimPrefix(parts[0], "0x"), 16, 64)
		if err == nil {
			return n
		}
		return 0
	}
	var out uint64
	for _, p := range parts {
		n, err := strconv.ParseUint(strings.TrimPrefix(p, "0x"), 16, 8)
		if err != nil {
			continue
		}
		out = out<<8 | n
	}
	return out
}

func parseRawLine(s string) []int32 {
	parts := strings.Fields(s)
	out := make([]int32, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.ParseInt(p, 10, 32)
		if err != nil {
			continue
		}
		out = append(out, int32(n))
	}
	return out
}

// WriteSubFile writes a raw .sub capture and returns its path.
func WriteSubFile(path string, freqHz uint32, preset string, raw []int32) error {
	if freqHz == 0 {
		freqHz = 433_920_000
	}
	if preset == "" {
		preset = SubPresetOOK650
	}
	var b strings.Builder
	b.WriteString("Filetype: Flipper SubGhz RAW File\n")
	b.WriteString("Version: 1\n")
	fmt.Fprintf(&b, "Frequency: %d\n", freqHz)
	fmt.Fprintf(&b, "Preset: %s\n", preset)
	b.WriteString("Protocol: RAW\n")
	for i := 0; i < len(raw); i += 512 {
		end := i + 512
		if end > len(raw) {
			end = len(raw)
		}
		b.WriteString("RAW_Data: ")
		for j, v := range raw[i:end] {
			if j > 0 {
				b.WriteByte(' ')
			}
			fmt.Fprintf(&b, "%d", v)
		}
		b.WriteByte('\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// NewSubPath builds a timestamped raw capture path inside dir.
func NewSubPath(dir, prefix string) string {
	if prefix == "" {
		prefix = "sub"
	}
	name := fmt.Sprintf("%s-%s.sub", prefix, time.Now().Format("20060102-150405"))
	return filepath.Join(dir, name)
}

// ListSubFiles returns the .sub files in dir, newest first.
func ListSubFiles(dir string) []SubFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []SubFile
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".sub") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		f, err := LoadSubFile(path)
		if err != nil {
			continue
		}
		if info, err := e.Info(); err == nil {
			_ = info
		}
		out = append(out, f)
	}
	// newest first by filename timestamp
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Path > out[j-1].Path; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// DeleteSubFile removes a saved .sub file.
func DeleteSubFile(path string) error {
	return os.Remove(path)
}
