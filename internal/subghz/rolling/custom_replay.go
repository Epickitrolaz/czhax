package rolling

// Custom-firmware protocols whose rolling counter is encrypted. They are
// decoded down to their on-air payload and can be replayed; the manufacturer
// key/keystore needed to advance the counter is not shipped.

// --- Jarolift ---------------------------------------------------------------

const (
	jaroliftTE    = 400
	jaroliftLong  = 800
	jaroliftDelta = 167
	jaroliftBits  = 72
)

func decodeJarolift(raw []int32) (Frame, bool) {
	p := pulses(raw)
	start := 0
	for start < len(p) && !p[start].mark {
		start++
	}
	for i := start; i+16 < len(p); i += 2 {
		ok := true
		for k := 0; k < 8; k++ {
			m, s := p[i+2*k], p[i+2*k+1]
			if !m.mark || s.mark || !within(m.dur, jaroliftTE, jaroliftDelta) {
				ok = false
				break
			}
			if k < 7 && !within(s.dur, jaroliftTE, jaroliftDelta) {
				ok = false
				break
			}
		}
		if !ok || !within(p[i+15].dur, jaroliftLong*5, jaroliftDelta*6) {
			continue
		}
		if i+16 >= len(p) {
			continue
		}
		key, aux, bits := decodeJaroliftBits(p[i+16:])
		if bits == jaroliftBits {
			f := Frame{Protocol: "Jarolift", Bits: 72, Key: key, Aux: aux, AuxBits: 8}
			analyzeJarolift(&f)
			return f, true
		}
	}
	return Frame{}, false
}

func decodeJaroliftBits(p []pulse) (uint64, uint64, int) {
	var key, aux uint64
	bits := 0
	add := func(bit uint64) {
		if bits < 64 {
			key = key<<1 | bit
		} else {
			aux = aux<<1 | bit
		}
		bits++
	}
	for i := 0; i+1 < len(p) && bits < jaroliftBits; i += 2 {
		if !p[i].mark {
			break
		}
		next := p[i+1]
		if next.mark {
			break
		}
		if next.dur >= jaroliftLong*3 {
			if within(p[i].dur, jaroliftLong, jaroliftDelta) {
				add(0)
			} else if within(p[i].dur, jaroliftTE, jaroliftDelta) {
				add(1)
			}
			break
		}
		switch {
		case within(p[i].dur, jaroliftTE, jaroliftDelta) && within(next.dur, jaroliftLong, jaroliftDelta):
			add(1)
		case within(p[i].dur, jaroliftLong, jaroliftDelta) && within(next.dur, jaroliftTE, jaroliftDelta):
			add(0)
		default:
			return key, aux, bits
		}
	}
	return key, aux, bits
}

func analyzeJarolift(f *Frame) {
	fix := reverseKey(f.Key, 64)
	f.Fix = uint32(fix >> 32)
	f.Hop = uint32(fix & 0xFFFFFFFF)
	f.Serial = f.Fix & 0x0FFFFFFF
	f.Button = uint8((fix >> 60) & 0xF)
	f.Note = "KeeLoq hop (replay only)"
}

func encodeJarolift(f Frame) ([]int32, error) {
	raw := []int32{mark(jaroliftTE), space(jaroliftLong * 18), mark(1500), space(jaroliftTE)}
	for i := 0; i < 8; i++ {
		raw = append(raw, mark(jaroliftTE))
		if i == 7 {
			raw = append(raw, space(3800))
		} else {
			raw = append(raw, space(jaroliftTE))
		}
	}
	for i := 63; i >= 0; i-- {
		if bitRead(f.Key, i) == 1 {
			raw = append(raw, mark(jaroliftTE), space(jaroliftLong))
		} else {
			raw = append(raw, mark(jaroliftLong), space(jaroliftTE))
		}
	}
	for i := 7; i >= 0; i-- {
		if bitRead(f.Aux, i) == 1 {
			raw = append(raw, mark(jaroliftTE), space(jaroliftLong))
		} else {
			raw = append(raw, mark(jaroliftLong), space(jaroliftTE))
		}
	}
	raw = append(raw, mark(jaroliftTE), space(jaroliftLong*4))
	return raw, nil
}

// --- Beninca ARC ------------------------------------------------------------

const (
	benincaTE    = 300
	benincaLong  = 600
	benincaDelta = 155
	benincaBits  = 128
)

func decodeBeninca(raw []int32) (Frame, bool) {
	p := pulses(raw)
	for i := 0; i < len(p); i++ {
		if p[i].mark || !within(p[i].dur, benincaLong*16, benincaDelta*15) {
			continue
		}
		key, aux, bits := decodeBenincaBits(p[i+1:])
		if bits != benincaBits {
			continue
		}
		f := Frame{Protocol: "Beninca ARC", Bits: benincaBits, Key: key, Aux: aux, AuxBits: 64}
		analyzeBeninca(&f)
		return f, true
	}
	return Frame{}, false
}

func decodeBenincaBits(p []pulse) (uint64, uint64, int) {
	var key, aux uint64
	bits := 0
	add := func(bit uint64) {
		if bits < 64 {
			key = key<<1 | bit
		} else {
			aux = aux<<1 | bit
		}
		bits++
	}
	for i := 0; i+1 < len(p) && bits < benincaBits; i += 2 {
		if !p[i].mark || p[i+1].mark {
			break
		}
		switch {
		case within(p[i].dur, benincaTE, benincaDelta) && within(p[i+1].dur, benincaLong, benincaDelta):
			add(1)
		case within(p[i].dur, benincaLong, benincaDelta) && within(p[i+1].dur, benincaTE, benincaDelta):
			add(0)
		default:
			return key, aux, bits
		}
	}
	return key, aux, bits
}

func analyzeBeninca(f *Frame) {
	f.Note = "encrypted payload (replay only)"
}

func encodeBeninca(f Frame) ([]int32, error) {
	raw := []int32{mark(benincaTE), space(benincaLong * 16)}
	bits := [2]uint64{f.Key, f.Aux}
	for part := 0; part < 2; part++ {
		for i := 63; i >= 0; i-- {
			if bitRead(bits[part], i) == 1 {
				raw = append(raw, mark(benincaTE), space(benincaLong))
			} else {
				raw = append(raw, mark(benincaLong), space(benincaTE))
			}
		}
	}
	raw = append(raw, mark(benincaTE), space(benincaLong*15))
	return raw, nil
}

// --- BelKorn ----------------------------------------------------------------

const (
	belkornTE    = 481
	belkornLong  = 962
	belkornDelta = 180
	belkornBits  = 118
)

func decodeBelkorn(raw []int32) (Frame, bool) {
	p := pulses(raw)
	for i := 0; i < len(p); i++ {
		if p[i].mark || p[i].dur < 2500 {
			continue
		}
		if i+1 >= len(p) || !p[i+1].mark {
			continue
		}
		key, aux, bits := decodeBelkornBits(p[i+1:])
		if bits != belkornBits {
			continue
		}
		btn := aux & 0x3F
		if key>>52 != 0x801 || btn == 0 || btn&(btn-1) != 0 {
			continue
		}
		f := Frame{Protocol: "BelKorn", Bits: belkornBits, Key: key, Aux: aux, AuxBits: 54}
		analyzeBelkorn(&f)
		return f, true
	}
	return Frame{}, false
}

func decodeBelkornBits(p []pulse) (uint64, uint64, int) {
	var key, aux uint64
	bits := 0
	add := func(bit uint64) {
		if bits < 64 {
			key = key<<1 | bit
		} else {
			aux = aux<<1 | bit
		}
		bits++
	}
	for i := 0; i < len(p) && bits < belkornBits; i++ {
		if p[i].mark != (bits%2 == 0) {
			return key, aux, bits
		}
		switch {
		case within(p[i].dur, belkornTE, belkornDelta):
			add(0)
		case within(p[i].dur, belkornLong, belkornDelta):
			add(1)
		default:
			return key, aux, bits
		}
	}
	return key, aux, bits
}

func belkornGet(key, aux uint64, pos, length int) uint64 {
	mask := uint64(1)<<uint(length) - 1
	if pos+length <= 64 {
		return key >> uint(64-pos-length) & mask
	}
	return aux >> uint(118-pos-length) & mask
}

func analyzeBelkorn(f *Frame) {
	f.Serial = uint32(belkornGet(f.Key, f.Aux, 16, 32))
	f.Button = uint8(belkornGet(f.Key, f.Aux, 112, 6))
	c := uint8(belkornGet(f.Key, f.Aux, 104, 8))
	b5 := uint8(belkornGet(f.Key, f.Aux, 88, 8))
	b6 := uint8(belkornGet(f.Key, f.Aux, 96, 8))
	high := b6
	if c&1 != 0 {
		high = b5
	}
	f.Counter = uint32(high)<<8 | uint32(c)
	f.Note = "counter derived from frame (replay)"
}

func encodeBelkorn(f Frame) ([]int32, error) {
	raw := []int32{mark(belkornTE), space(belkornTE * 16)}
	for i := 0; i < belkornBits; i++ {
		var bit uint64
		if i < 64 {
			bit = bitRead(f.Key, 63-i)
		} else {
			bit = bitRead(f.Aux, 117-i)
		}
		d := belkornTE
		if bit == 1 {
			d = belkornLong
		}
		if i%2 == 0 {
			raw = append(raw, mark(d))
		} else {
			raw = append(raw, space(d))
		}
	}
	raw = append(raw, mark(belkornTE), space(belkornTE*16))
	return raw, nil
}
