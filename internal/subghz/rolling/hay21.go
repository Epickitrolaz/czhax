package rolling

// Hay21 (MMX / xMasterX). 21-bit OOK frame with a 6*TE inter-frame gap. The
// serial, button and 4-bit counter are in the clear, so the counter can be
// advanced for emulation.

const (
	hayTE    = 300
	hayLong  = 700
	hayDelta = 150
	hayGap   = hayLong * 6
	hayBits  = 21
)

func decodeHay21(raw []int32) (Frame, bool) {
	p := pulses(raw)
	for i := 0; i < len(p); i++ {
		if p[i].mark || !within(p[i].dur, hayGap, hayDelta*3) {
			continue
		}
		data, bits, ok := decodeHayBits(p[i+1:])
		if !ok || bits != hayBits {
			continue
		}
		f := Frame{Protocol: "Hay21", Bits: bits, Key: data}
		analyzeHay21(&f)
		return f, true
	}
	return Frame{}, false
}

func decodeHayBits(p []pulse) (uint64, int, bool) {
	var data uint64
	bits := 0
	add := func(markDur int) bool {
		switch {
		case within(markDur, hayLong, hayDelta):
			data = data<<1 | 1
		case within(markDur, hayTE, hayDelta):
			data <<= 1
		default:
			return false
		}
		bits++
		return true
	}
	for i := 0; i+1 < len(p); i += 2 {
		if !p[i].mark {
			return data, bits, false
		}
		if !p[i+1].mark && within(p[i+1].dur, hayGap, hayDelta*3) {
			if !add(p[i].dur) {
				return data, bits, false
			}
			return data, bits, bits == hayBits
		}
		if p[i+1].mark || !add(p[i].dur) {
			return data, bits, false
		}
		if bits >= hayBits {
			return data, bits, false
		}
	}
	return data, bits, false
}

func analyzeHay21(f *Frame) {
	f.Button = uint8((f.Key >> 13) & 0xFF)
	f.Serial = uint32((f.Key >> 5) & 0xFF)
	f.Counter = uint32((f.Key >> 1) & 0xF)
}

func encodeHay21(f Frame, advance bool) ([]int32, error) {
	if advance {
		f.Counter = (f.Counter + 1) & 0xF
		f.Key = (f.Key &^ 0x1E) | uint64(f.Counter)<<1
	}
	raw := []int32{mark(hayTE), space(hayGap)}
	for i := hayBits - 1; i >= 0; i-- {
		bit := bitRead(f.Key, i) == 1
		m := hayTE
		if bit {
			m = hayLong
		}
		raw = append(raw, mark(m))
		if i > 0 {
			s := hayLong
			if bit {
				s = hayTE
			}
			raw = append(raw, space(s))
		}
	}
	raw = append(raw, space(hayGap))
	return raw, nil
}
