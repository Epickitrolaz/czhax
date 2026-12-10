package rolling

// KeeLoq HCS200/201/300/301. 66-bit PWM frame: 64 encrypted bits plus two
// status bits. The fix part (serial/button) is readable after bit reversal.
// Advancing the hop counter requires a manufacturer key, so frames are
// replayed unless the user later supplies a key.

const (
	keeloqTE    = 400
	keeloqLong  = 800
	keeloqDelta = 140
	keeloqBits  = 64
)

func decodeKeeLoq(raw []int32) (Frame, bool) {
	p := pulses(raw)
	short := 0
	for i := 0; i+1 < len(p); i += 2 {
		if !p[i].mark {
			short = 0
			continue
		}
		if within(p[i].dur, keeloqTE, keeloqDelta) &&
			!p[i+1].mark && within(p[i+1].dur, keeloqTE, keeloqDelta) {
			short++
			continue
		}
		if short > 2 && within(p[i].dur, keeloqTE, keeloqDelta) &&
			!p[i+1].mark && within(p[i+1].dur, keeloqTE*10, keeloqDelta*10) {
			data, bits := decodeKeeLoqBits(p[i+2:])
			if bits >= keeloqBits {
				f := Frame{Protocol: "KeeLoq", Bits: keeloqBits,
					Key: data >> uint(max(0, bits-keeloqBits))}
				analyzeKeeLoq(&f)
				return f, true
			}
		}
		short = 0
	}
	return Frame{}, false
}

func decodeKeeLoqBits(p []pulse) (uint64, int) {
	var data uint64
	bits := 0
	for i := 0; i+1 < len(p) && bits < keeloqBits+2; i += 2 {
		if !p[i].mark {
			break
		}
		next := p[i+1]
		if next.mark {
			break
		}
		if next.dur >= keeloqTE*2+keeloqDelta {
			// Trailing pulse: a 1 bit is a short mark followed by the gap.
			if within(p[i].dur, keeloqTE, keeloqDelta) {
				data = data<<1 | 1
			} else {
				data <<= 1
			}
			bits++
			break
		}
		switch {
		case within(p[i].dur, keeloqTE, keeloqDelta) && within(next.dur, keeloqLong, keeloqDelta*2):
			data = data<<1 | 1
		case within(p[i].dur, keeloqLong, keeloqDelta*2) && within(next.dur, keeloqTE, keeloqDelta):
			data <<= 1
		default:
			return data, bits
		}
		bits++
	}
	return data, bits
}

func analyzeKeeLoq(f *Frame) {
	key := reverseKey(f.Key, f.Bits)
	f.Fix = uint32((key >> 32) & 0xFFFFFFFF)
	f.Hop = uint32(key & 0xFFFFFFFF)
	f.Serial = f.Fix & 0x0FFFFFFF
	f.Button = uint8(f.Fix >> 28)
	switch {
	case (f.Hop>>24) == ((f.Hop>>16)&0xFF) &&
		(f.Fix>>28) == ((f.Hop>>12)&0xF) && (f.Hop&0xFFF) == 0x404:
		f.Counter = f.Hop >> 16
		f.Note = "AN-Motors · counter clear"
	case (f.Hop&0xFFF) == 0 && (f.Fix>>28) == ((f.Hop>>12)&0xF):
		f.Counter = f.Hop >> 16
		f.Note = "HCS101 · counter clear"
	default:
		f.Note = "manufacturer key required for counter"
	}
}

func encodeKeeLoq(f Frame) ([]int32, error) {
	raw := make([]int32, 0, 32+keeloqBits*2)
	for i := 0; i < 11; i++ {
		raw = append(raw, mark(keeloqTE), space(keeloqTE))
	}
	raw = append(raw, mark(keeloqTE), space(keeloqTE*10))
	raw = append(raw, pwmBits(f.Key, keeloqBits, pwmEncoding{
		OneMark: keeloqTE, OneSpace: keeloqLong,
		ZeroMark: keeloqLong, ZeroSpace: keeloqTE,
	})...)
	// Two status bits, both sent as 1,0 by the Flipper encoder.
	raw = append(raw, mark(keeloqTE), space(keeloqLong))
	raw = append(raw, mark(keeloqTE), space(keeloqTE*40))
	return raw, nil
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
