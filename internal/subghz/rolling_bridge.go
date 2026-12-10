package subghz

import (
	"encoding/binary"

	"github.com/czhax/czhax/internal/subghz/rolling"
)

// RollingFrame returns the decoded dynamic frame for a saved .sub file. It
// accepts both RAW captures and Flipper key files.
func RollingFrame(f SubFile) (rolling.Frame, bool) {
	name := f.Protocol
	if f.IsRaw() {
		if name == "" || name == "RAW" {
			name = ""
		}
		return rolling.Decode(name, f.Raw, f.FrequencyMHz())
	}
	key := f.KeyUint64()
	fr, ok := rolling.AnalyzeKey(name, key, f.Bit)
	if !ok {
		return rolling.Frame{}, false
	}
	switch name {
	case "KingGates Stylo4k":
		fr.Aux = f.Data
		fr.AuxBits = 36
	case "Security+ 2.0":
		fr.Aux = f.SecplusPacket1
		fr.AuxBits = 62
	case "Alutech AT-4N":
		fr.CRC = f.CRC
	case "Somfy Keytis":
		fr.Aux = 0
	case "Jarolift":
		fr.Aux = f.Data & 0xFF
		fr.AuxBits = 8
	case "Beninca ARC":
		fr.Aux = f.Data
		fr.AuxBits = 64
	case "BelKorn":
		fr.Aux = f.Data & (1<<54 - 1)
		fr.AuxBits = 54
	}
	rolling.Refresh(&fr)
	return fr, true
}

// Emulate saves nothing and returns the airwave timings for a frame. advance
// asks for the next rolling counter when the protocol allows it.
func Emulate(f rolling.Frame, advance bool) ([]int32, rolling.Emulation, error) {
	return rolling.Generate(f, advance)
}

func (f SubFile) KeyUint64() uint64 {
	if len(f.Key) >= 8 {
		return binary.BigEndian.Uint64(f.Key[len(f.Key)-8:])
	}
	var out uint64
	for _, b := range f.Key {
		out = out<<8 | uint64(b)
	}
	return out
}
