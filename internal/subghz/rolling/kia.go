package rolling

// KIA Seed car remotes. 61-bit 2-FSK frame: a 16-pair preamble, a long start
// bit, 60 data bits and an end pulse. Counter, serial and button are in the
// clear, but the trailing CRC8 is not documented well enough to regenerate,
// so the saved frame is replayed.

const (
	kiaTE    = 250
	kiaLong  = 500
	kiaDelta = 100
	kiaBits  = 61
)

func decodeKIA(raw []int32) (Frame, bool) {
	p := pulses(raw)
	shortPairs := 0
	for i := 0; i+1 < len(p); i += 2 {
		if !p[i].mark || p[i+1].mark {
			shortPairs = 0
			continue
		}
		if within(p[i].dur, kiaTE, kiaDelta) && within(p[i+1].dur, kiaTE, kiaDelta) {
			shortPairs++
			continue
		}
		if shortPairs > 15 && within(p[i].dur, kiaLong, kiaDelta) &&
			within(p[i+1].dur, kiaLong, kiaDelta) {
			data, dataBits := decodeKIABits(p[i+2:])
			// The decoder carries one phantom bit plus the long start bit
			// (always 1) before the 59 clear payload bits.
			key := data | 1<<59
			bits := 1 + 1 + dataBits
			if bits >= kiaBits {
				f := Frame{Protocol: "KIA Seed", Bits: bits, Key: key}
				analyzeKIA(&f)
				return f, true
			}
		}
		shortPairs = 0
	}
	return Frame{}, false
}

func decodeKIABits(p []pulse) (uint64, int) {
	var data uint64
	bits := 0
	for i := 0; i+1 < len(p); i += 2 {
		if !p[i].mark {
			break
		}
		if p[i].dur >= kiaLong+kiaDelta*2 {
			break
		}
		if p[i+1].mark {
			break
		}
		switch {
		case within(p[i].dur, kiaTE, kiaDelta) && within(p[i+1].dur, kiaTE, kiaDelta):
			data <<= 1
		case within(p[i].dur, kiaLong, kiaDelta) && within(p[i+1].dur, kiaLong, kiaDelta):
			data = data<<1 | 1
		default:
			return data, bits
		}
		bits++
	}
	return data, bits
}

func analyzeKIA(f *Frame) {
	f.Serial = uint32((f.Key >> 12) & 0x0FFFFFFF)
	f.Button = uint8((f.Key >> 8) & 0xF)
	f.Counter = uint32((f.Key >> 40) & 0xFFFF)
	f.Note = "CRC8 not regenerated (replay only)"
}

func encodeKIA(f Frame, advance bool) ([]int32, error) {
	_ = advance
	raw := make([]int32, 0, 32+kiaBits*2)
	for i := 0; i < 16; i++ {
		raw = append(raw, mark(kiaTE), space(kiaTE))
	}
	raw = append(raw, mark(kiaLong), space(kiaLong))
	// Skip the phantom MSB and the hard-coded start bit (bit 59).
	for i := kiaBits - 3; i >= 0; i-- {
		if bitRead(f.Key, i) == 1 {
			raw = append(raw, mark(kiaLong), space(kiaLong))
		} else {
			raw = append(raw, mark(kiaTE), space(kiaTE))
		}
	}
	raw = append(raw, mark(kiaLong+kiaDelta*3), space(kiaLong*3))
	return raw, nil
}
