package rolling

// Star Line car-alarm remotes. 64-bit frame, KeeLoq-encrypted hop. Serial and
// button are in the clear; the counter needs a manufacturer key.

const (
	starTE    = 250
	starLong  = 500
	starDelta = 120
	starPream = 1000
	starBits  = 64
)

func decodeStarLine(raw []int32) (Frame, bool) {
	p := pulses(raw)
	preamble := 0
	for i := 0; i < len(p); i++ {
		if !p[i].mark || !within(p[i].dur, starPream, starDelta*2) {
			if p[i].mark && preamble > 4 {
				// This mark starts the payload (500us or 250us).
				data, bits := decodeStarBits(p[i:])
				if bits >= starBits {
					f := Frame{Protocol: "Star Line", Bits: bits, Key: data}
					analyzeStarLine(&f)
					return f, true
				}
			}
			continue
		}
		preamble++
	}
	return Frame{}, false
}

func decodeStarBits(p []pulse) (uint64, int) {
	var data uint64
	bits := 0
	for i := 0; i+1 < len(p); i += 2 {
		if !p[i].mark {
			break
		}
		if p[i].dur >= starLong+starDelta {
			break
		}
		if p[i+1].mark {
			break
		}
		switch {
		case within(p[i].dur, starTE, starDelta) && within(p[i+1].dur, starTE, starDelta):
			data <<= 1
		case within(p[i].dur, starLong, starDelta) && within(p[i+1].dur, starLong, starDelta):
			data = data<<1 | 1
		default:
			return data, bits
		}
		bits++
	}
	return data, bits
}

func analyzeStarLine(f *Frame) {
	key := reverseKey(f.Key, f.Bits)
	f.Fix = uint32((key >> 32) & 0xFFFFFFFF)
	f.Hop = uint32(key & 0xFFFFFFFF)
	f.Serial = f.Fix & 0x00FFFFFF
	f.Button = uint8(f.Fix >> 24)
	f.Note = "KeeLoq hop (replay only)"
}

func encodeStarLine(f Frame) ([]int32, error) {
	raw := make([]int32, 0, 16+starBits*2)
	for i := 0; i < 5; i++ {
		raw = append(raw, mark(starPream), space(starPream))
	}
	raw = append(raw, pwmBits(f.Key, starBits, pwmEncoding{
		OneMark: starLong, OneSpace: starLong,
		ZeroMark: starTE, ZeroSpace: starTE,
	})...)
	raw = append(raw, mark(starPream), space(starPream*3))
	return raw, nil
}
