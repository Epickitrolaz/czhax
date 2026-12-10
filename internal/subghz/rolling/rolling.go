// Package rolling implements the dynamic (rolling/hop) Sub-GHz protocols that
// Flipper Zero decodes, together with frame generation for emulation.
//
// The protocol set mirrors the dynamic protocols in the Flipper Zero Sub-GHz
// registry (official firmware, including the decoders that shipped from custom
// firmware): Alutech AT-4N, CAME Atomo, FAAC SLH, Hay21, iDo, KeeLoq, KIA Seed,
// KingGates Stylo4k, Nice FloR-S, Scher-Khan, Security+ 1.0/2.0, Somfy
// Keytis/Telis and Star Line.
//
// Decoders are ported from the Flipper firmware protocol state machines so a
// capture decodes exactly the way it does on the handheld. Every protocol can
// be transmitted again from its decoded key. Protocols whose rolling counter is
// in the clear (Somfy, Security+, KIA, Hay21, Scher-Khan) additionally generate
// the next counter value so a saved key can be used more than once.
package rolling

import (
	"fmt"
	"sort"
	"strings"
)

// Emulation describes how a saved key can be transmitted.
type Emulation int

const (
	// EmulateRoll means the frame can be rebuilt with an advanced counter.
	EmulateRoll Emulation = iota
	// EmulateReplay means the frame can only be rebuilt bit-for-bit. The
	// receiver normally accepts it only if its own counter is behind.
	EmulateReplay
)

func (e Emulation) String() string {
	if e == EmulateRoll {
		return "roll"
	}
	return "replay"
}

// Frame is one decoded rolling-code transmission.
type Frame struct {
	Protocol string
	Bits     int
	// Key is the primary on-air payload, MSB first, matching Flipper's
	// "Key:" field in .sub files.
	Key uint64
	// Aux carries a second payload for protocols that send two blocks
	// (KingGates, Somfy Keytis, Nice One).
	Aux uint64
	// AuxBits is the bit length of Aux.
	AuxBits int

	Serial  uint32
	Button  uint8
	Counter uint32
	Seed    uint32
	Fix     uint32
	Hop     uint32
	CRC     uint32
	PDC     uint32

	// Note carries protocol specific remarks (encrypted counter, missing
	// rainbow table, ...).
	Note string
	// Raw is the capture that produced the frame, when available.
	Raw []int32
}

// Summary returns the compact one-line description used by the UI.
func (f Frame) Summary() string {
	parts := []string{f.Protocol}
	if f.Serial != 0 {
		parts = append(parts, fmt.Sprintf("Sn %X", f.Serial))
	}
	if f.Button != 0 {
		parts = append(parts, fmt.Sprintf("Btn %X", f.Button))
	}
	if f.Counter != 0 {
		parts = append(parts, fmt.Sprintf("Cnt %X", f.Counter))
	}
	if f.Note != "" {
		parts = append(parts, f.Note)
	}
	return strings.Join(parts, " · ")
}

// KeyHex renders the primary payload with its bit width.
func (f Frame) KeyHex() string {
	if f.Bits <= 0 {
		return fmt.Sprintf("%X", f.Key)
	}
	digits := (f.Bits + 3) / 4
	return fmt.Sprintf("%0*X", digits, f.Key)
}

// ProtocolInfo is the registry entry for one dynamic protocol.
type ProtocolInfo struct {
	Name       string
	Modulation string
	Encoding   string
	FreqMHz    float64
	Bits       int
	Emulation  Emulation
}

// Protocols lists every supported dynamic protocol. Order is significant for
// autodetection: more specific frame shapes come before the generic KeeLoq
// shape.
var Protocols = []ProtocolInfo{
	{Name: "Somfy Telis", Modulation: "OOK", Encoding: "Manchester", FreqMHz: 433.92, Bits: 56, Emulation: EmulateRoll},
	{Name: "Somfy Keytis", Modulation: "OOK", Encoding: "Manchester", FreqMHz: 433.92, Bits: 80, Emulation: EmulateRoll},
	{Name: "Nice FloR-S", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 52, Emulation: EmulateReplay},
	{Name: "CAME Atomo", Modulation: "OOK", Encoding: "Manchester", FreqMHz: 433.92, Bits: 62, Emulation: EmulateReplay},
	{Name: "Alutech AT-4N", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 72, Emulation: EmulateReplay},
	{Name: "KingGates Stylo4k", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 89, Emulation: EmulateReplay},
	{Name: "FAAC SLH", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 64, Emulation: EmulateReplay},
	{Name: "iDo 117/111", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 48, Emulation: EmulateReplay},
	{Name: "Star Line", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 64, Emulation: EmulateReplay},
	{Name: "Hay21", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 21, Emulation: EmulateRoll},
	{Name: "KIA Seed", Modulation: "2-FSK", Encoding: "PWM 2-FSK", FreqMHz: 433.92, Bits: 61, Emulation: EmulateReplay},
	{Name: "Scher-Khan", Modulation: "2-FSK", Encoding: "PWM 2-FSK", FreqMHz: 433.92, Bits: 51, Emulation: EmulateRoll},
	{Name: "Security+ 1.0", Modulation: "OOK", Encoding: "Ternary OOK", FreqMHz: 315.0, Bits: 42, Emulation: EmulateRoll},
	{Name: "Security+ 2.0", Modulation: "OOK", Encoding: "Manchester", FreqMHz: 315.0, Bits: 62, Emulation: EmulateRoll},
	{Name: "Phoenix V2", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 52, Emulation: EmulateRoll},
	{Name: "Prastel", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 42, Emulation: EmulateRoll},
	{Name: "Ditec GOL4", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 54, Emulation: EmulateRoll},
	{Name: "Jarolift", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 72, Emulation: EmulateReplay},
	{Name: "Beninca ARC", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 128, Emulation: EmulateReplay},
	{Name: "BelKorn", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 118, Emulation: EmulateReplay},
	{Name: "KeeLoq", Modulation: "OOK", Encoding: "PWM OOK", FreqMHz: 433.92, Bits: 64, Emulation: EmulateReplay},
}

var byName = func() map[string]ProtocolInfo {
	m := make(map[string]ProtocolInfo, len(Protocols))
	for _, p := range Protocols {
		m[strings.ToLower(p.Name)] = p
	}
	return m
}()

// Lookup returns the registry entry for a Flipper protocol name.
func Lookup(name string) (ProtocolInfo, bool) {
	p, ok := byName[strings.ToLower(strings.TrimSpace(name))]
	return p, ok
}

// Names returns the supported protocol names in registry order.
func Names() []string {
	out := make([]string, 0, len(Protocols))
	for _, p := range Protocols {
		out = append(out, p.Name)
	}
	return out
}

// IsDynamic reports whether a Flipper .sub Protocol field names a supported
// dynamic protocol.
func IsDynamic(name string) bool {
	_, ok := Lookup(name)
	return ok
}

// Decode tries every decoder and returns the best match. When a protocol name
// is supplied (from a .sub file) only that decoder is tried.
func Decode(name string, raw []int32, freqMHz float64) (Frame, bool) {
	if len(raw) < 6 {
		return Frame{}, false
	}
	// Several protocols need an inter-frame gap to clock out their final bit.
	// Saved .sub files often end on the last pulse, so feed a synthetic gap to
	// a copy and keep the original raw on the returned frame.
	probe := make([]int32, 0, len(raw)+1)
	probe = append(probe, raw...)
	probe = append(probe, -40000)
	if name != "" {
		if f, ok := decodeNamed(name, probe); ok {
			f.Raw = append([]int32(nil), raw...)
			return f, true
		}
		return Frame{}, false
	}
	for _, p := range Protocols {
		if f, ok := decodeNamed(p.Name, probe); ok {
			f.Raw = append([]int32(nil), raw...)
			return f, true
		}
	}
	return Frame{}, false
}

func decodeNamed(name string, raw []int32) (Frame, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "somfy telis":
		return decodeSomfyTelis(raw)
	case "somfy keytis":
		return decodeSomfyKeytis(raw)
	case "nice flor-s", "nice flor s":
		return decodeNiceFlorS(raw)
	case "came atomo":
		return decodeCameAtomo(raw)
	case "alutech at-4n":
		return decodeAlutech(raw)
	case "kinggates stylo4k":
		return decodeKingGates(raw)
	case "faac slh":
		return decodeFAACSLH(raw)
	case "ido 117/111", "ido":
		return decodeIDO(raw)
	case "star line":
		return decodeStarLine(raw)
	case "hay21":
		return decodeHay21(raw)
	case "kia seed", "kia":
		return decodeKIA(raw)
	case "scher-khan":
		return decodeScherKhan(raw)
	case "security+ 1.0", "secplus v1":
		return decodeSecPlusV1(raw)
	case "security+ 2.0", "secplus v2":
		return decodeSecPlusV2(raw)
	case "phoenix v2":
		return decodePhoenixV2(raw)
	case "prastel":
		return decodePrastel(raw)
	case "ditec gol4":
		return decodeDitec(raw)
	case "jarolift":
		return decodeJarolift(raw)
	case "beninca arc":
		return decodeBeninca(raw)
	case "belkorn":
		return decodeBelkorn(raw)
	case "keeloq":
		return decodeKeeLoq(raw)
	}
	return Frame{}, false
}

// AnalyzeKey builds a frame from a Flipper key payload (the "Key:" line of a
// .sub file). Protocols that encrypt the counter still decode serial/button and
// keep the encrypted part so the frame can be replayed.
func AnalyzeKey(name string, key uint64, bits int) (Frame, bool) {
	f := Frame{Protocol: canonicalName(name), Key: key, Bits: bits}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "somfy telis":
		analyzeSomfy(&f)
	case "somfy keytis":
		analyzeSomfy(&f)
		f.Bits = 56
		f.Note = "80-bit Keytis frame (press duration counter not in Key)"
	case "nice flor-s":
		analyzeNice(&f)
	case "came atomo":
		analyzeCame(&f)
	case "alutech at-4n":
		analyzeAlutech(&f)
	case "kinggates stylo4k":
		analyzeKingGates(&f)
	case "faac slh":
		analyzeFAAC(&f)
	case "ido 117/111", "ido":
		analyzeIDO(&f)
	case "star line":
		analyzeStarLine(&f)
	case "hay21":
		analyzeHay21(&f)
	case "kia seed", "kia":
		analyzeKIA(&f)
	case "scher-khan":
		analyzeScherKhan(&f, bits)
	case "security+ 1.0", "secplus v1":
		analyzeSecPlusV1(&f)
	case "security+ 2.0", "secplus v2":
		analyzeSecPlusV2(&f)
	case "phoenix v2":
		analyzePhoenix(&f)
	case "prastel":
		analyzePrastel(&f)
	case "ditec gol4":
		analyzeDitec(&f)
	case "jarolift":
		analyzeJarolift(&f)
	case "beninca arc":
		analyzeBeninca(&f)
	case "belkorn":
		analyzeBelkorn(&f)
	case "keeloq":
		analyzeKeeLoq(&f)
	default:
		return Frame{}, false
	}
	return f, true
}

// Refresh re-runs the protocol-specific analysis after Aux/CRC fields have
// been populated from a .sub file.
func Refresh(f *Frame) {
	switch strings.ToLower(f.Protocol) {
	case "security+ 2.0":
		analyzeSecPlusV2(f)
	case "kinggates stylo4k":
		analyzeKingGates(f)
	case "alutech at-4n":
		analyzeAlutech(f)
	case "jarolift":
		analyzeJarolift(f)
	case "belkorn":
		analyzeBelkorn(f)
	}
}

func canonicalName(name string) string {
	if p, ok := Lookup(name); ok {
		return p.Name
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "secplus v1":
		return "Security+ 1.0"
	case "secplus v2":
		return "Security+ 2.0"
	case "ido":
		return "iDo 117/111"
	case "kia":
		return "KIA Seed"
	}
	return strings.TrimSpace(name)
}

// Generate rebuilds the over-the-air timing for a frame. advance asks the
// protocol to move its rolling counter forward when the counter is not
// encrypted. The second return value is the emulation mode actually used.
func Generate(f Frame, advance bool) ([]int32, Emulation, error) {
	info, ok := Lookup(f.Protocol)
	if !ok {
		return nil, EmulateReplay, fmt.Errorf("unsupported rolling protocol %q", f.Protocol)
	}
	var raw []int32
	var err error
	mode := info.Emulation
	if advance && mode == EmulateRoll {
		raw, err = generateRolling(f)
	} else {
		raw, err = generateExact(f)
	}
	if err != nil {
		return nil, mode, err
	}
	return normalize(raw), mode, nil
}

func generateExact(f Frame) ([]int32, error) {
	if len(f.Raw) > 0 {
		return append([]int32(nil), f.Raw...), nil
	}
	return generateFromKey(f, false)
}

func generateRolling(f Frame) ([]int32, error) {
	return generateFromKey(f, true)
}

func generateFromKey(f Frame, advance bool) ([]int32, error) {
	switch strings.ToLower(f.Protocol) {
	case "somfy telis":
		return encodeSomfyTelis(f, advance)
	case "somfy keytis":
		return encodeSomfyKeytis(f, advance)
	case "nice flor-s":
		return encodeNice(f)
	case "came atomo":
		return encodeCame(f)
	case "alutech at-4n":
		return encodeAlutech(f)
	case "kinggates stylo4k":
		return encodeKingGates(f)
	case "faac slh":
		return encodeFAAC(f)
	case "ido 117/111":
		return encodeIDO(f)
	case "star line":
		return encodeStarLine(f)
	case "hay21":
		return encodeHay21(f, advance)
	case "kia seed":
		return encodeKIA(f, advance)
	case "scher-khan":
		return encodeScherKhan(f, advance)
	case "security+ 1.0":
		return encodeSecPlusV1(f, advance)
	case "security+ 2.0":
		return encodeSecPlusV2(f, advance)
	case "phoenix v2":
		return encodePhoenix(f, advance)
	case "prastel":
		return encodePrastel(f, advance)
	case "ditec gol4":
		return encodeDitec(f, advance)
	case "jarolift":
		return encodeJarolift(f)
	case "beninca arc":
		return encodeBeninca(f)
	case "belkorn":
		return encodeBelkorn(f)
	case "keeloq":
		return encodeKeeLoq(f)
	}
	return nil, fmt.Errorf("no encoder for %s", f.Protocol)
}

func normalize(raw []int32) []int32 {
	out := make([]int32, 0, len(raw))
	for _, v := range raw {
		if v == 0 {
			continue
		}
		out = append(out, v)
	}
	// A frame must start with a mark; the trailing inter-frame gap is kept
	// because offline decoders flush their packet state on it.
	for len(out) > 0 && out[0] < 0 {
		out = out[1:]
	}
	return out
}

// Comment renders a multi-line decode block for the UI.
func (f Frame) Comment() string {
	lines := []string{fmt.Sprintf("%s · %d bit", f.Protocol, f.Bits)}
	if f.Serial != 0 {
		lines = append(lines, fmt.Sprintf("Sn %X", f.Serial))
	}
	if f.Button != 0 {
		lines = append(lines, fmt.Sprintf("Btn %X", f.Button))
	}
	if f.Counter != 0 {
		lines = append(lines, fmt.Sprintf("Cnt %X", f.Counter))
	}
	if f.Fix != 0 {
		lines = append(lines, fmt.Sprintf("Fix %08X", f.Fix))
	}
	if f.Hop != 0 {
		lines = append(lines, fmt.Sprintf("Hop %08X", f.Hop))
	}
	if f.Note != "" {
		lines = append(lines, f.Note)
	}
	return strings.Join(lines, "\n")
}

// SortedNames returns protocol names sorted alphabetically.
func SortedNames() []string {
	n := Names()
	sort.Strings(n)
	return n
}
