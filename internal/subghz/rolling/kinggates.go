package rolling

// KingGates Stylo4k. 89-bit OOK frame: a 53-bit clear block and a 36-bit
// KeeLoq-encrypted block. The clear block carries serial and button.

const (
	kgTE    = 400
	kgLong  = 1100
	kgDelta = 140
	kgFix   = 53
	kgHop   = 36
	kgBits  = kgFix + kgHop
)

func decodeKingGates(raw []int32) (Frame, bool) {
	p := pulses(raw)
	for i := 0; i+1 < len(p); i++ {
		if p[i].mark || !within(p[i].dur, kgLong*2, kgDelta*2) {
			continue
		}
		if !p[i+1].mark || !within(p[i+1].dur, kgTE*2, kgDelta*2) {
			continue
		}
		key, aux, bits := decodeKingGatesBits(p[i+2:])
		if bits == kgBits {
			f := Frame{
				Protocol: "KingGates Stylo4k", Bits: kgBits,
				Key: key, Aux: aux, AuxBits: kgHop,
			}
			analyzeKingGates(&f)
			return f, true
		}
	}
	return Frame{}, false
}

func decodeKingGatesBits(p []pulse) (uint64, uint64, int) {
	var key, aux uint64
	bits := 0
	add := func(bit uint64) {
		if bits < kgFix {
			key = key<<1 | bit
		} else {
			aux = aux<<1 | bit
		}
		bits++
	}
	for i := 0; i+1 < len(p) && bits < kgBits; i += 2 {
		if p[i].mark || !p[i+1].mark {
			break
		}
		if p[i].dur >= kgLong*3 {
			break
		}
		switch {
		case within(p[i].dur, kgTE, kgDelta) && within(p[i+1].dur, kgLong, kgDelta*2):
			add(1)
		case within(p[i].dur, kgLong, kgDelta*2) && within(p[i+1].dur, kgTE, kgDelta):
			add(0)
		default:
			return key, aux, bits
		}
	}
	return key, aux, bits
}

func analyzeKingGates(f *Frame) {
	fix := reverseKey(f.Key, kgFix)
	f.Fix = uint32(fix & 0xFFFFFFFF)
	f.Button = uint8((fix >> 17) & 0xF)
	f.Serial = uint32((fix>>5)&0xFFFF0000) | uint32(fix&0xFFFF)
	f.Hop = uint32(reverseKey(f.Aux>>4, 32))
	f.Note = "KeeLoq hop (replay only)"
}

func encodeKingGates(f Frame) ([]int32, error) {
	raw := make([]int32, 0, 16+kgBits*2)
	for i := 0; i < 4; i++ {
		raw = append(raw, mark(kgTE), space(kgTE))
	}
	raw = append(raw, mark(kgTE), space(kgLong*2), mark(kgTE*2))
	bitAt := func(i int) uint64 {
		if i < kgHop {
			return bitRead(f.Aux, i)
		}
		return bitRead(f.Key, i-kgHop)
	}
	for i := kgBits - 1; i >= 0; i-- {
		if bitAt(i) == 1 {
			raw = append(raw, space(kgTE), mark(kgLong))
		} else {
			raw = append(raw, space(kgLong), mark(kgTE))
		}
	}
	raw = append(raw, space(kgLong*3))
	return raw, nil
}
