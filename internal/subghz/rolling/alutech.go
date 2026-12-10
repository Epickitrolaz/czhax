package rolling

// Alutech AT-4N. 64-bit payload plus an 8-bit CRC. The payload is masked with
// a rotating rainbow table, so CZHax keeps the frame verbatim for replay.

const (
	alutechTE    = 400
	alutechLong  = 800
	alutechDelta = 140
	alutechBits  = 72
	alutechData  = 64
)

func decodeAlutech(raw []int32) (Frame, bool) {
	p := pulses(raw)
	start := 0
	for start < len(p) && !p[start].mark {
		start++
	}
	short := 0
	for i := start; i+1 < len(p); i += 2 {
		if !p[i].mark || p[i+1].mark {
			short = 0
			continue
		}
		if within(p[i].dur, alutechTE, alutechDelta) &&
			within(p[i+1].dur, alutechTE, alutechDelta) {
			short++
			continue
		}
		if short > 2 && within(p[i].dur, alutechTE, alutechDelta) &&
			within(p[i+1].dur, alutechTE*10, alutechDelta*10) {
			key, crc, bits := decodeAlutechBits(p[i+2:])
			if bits == alutechBits {
				f := Frame{
					Protocol: "Alutech AT-4N", Bits: alutechData,
					Key: key, CRC: uint32(crc),
				}
				analyzeAlutech(&f)
				return f, true
			}
		}
		short = 0
	}
	return Frame{}, false
}

func decodeAlutechBits(p []pulse) (uint64, uint8, int) {
	var key uint64
	var crc uint8
	bits := 0
	add := func(bit uint64) {
		if bits < alutechData {
			key = key<<1 | bit
		} else {
			crc = crc<<1 | uint8(bit)
		}
		bits++
	}
	for i := 0; i+1 < len(p) && bits < alutechBits; i += 2 {
		if !p[i].mark {
			break
		}
		next := p[i+1]
		if !next.mark && next.dur >= alutechLong+alutechDelta*2 {
			// Last bit: the trailing gap replaces the bit space.
			if within(p[i].dur, alutechTE, alutechDelta) {
				add(1)
			} else if within(p[i].dur, alutechLong, alutechDelta*2) {
				add(0)
			}
			break
		}
		if next.mark {
			break
		}
		switch {
		case within(p[i].dur, alutechTE, alutechDelta) && within(next.dur, alutechLong, alutechDelta*2):
			add(1)
		case within(p[i].dur, alutechLong, alutechDelta*2) && within(next.dur, alutechTE, alutechDelta):
			add(0)
		default:
			return key, crc, bits
		}
	}
	return key, crc, bits
}

func analyzeAlutech(f *Frame) {
	key := reverseKey(f.Key, 64)
	crc := reverseKey(uint64(f.CRC)&0xFF, 8)
	if crc == uint64(alutechCRC(key)) {
		f.Note = "CRC ok · rainbow-table payload (replay only)"
	} else {
		f.Note = "rainbow-table payload (replay only)"
	}
}

func alutechCRC(data uint64) uint8 {
	crc := uint8(0xFF)
	for y := 0; y < 8; y++ {
		crc ^= byte(data >> (8 * y))
		for i := 0; i < 8; i++ {
			if crc&0x80 != 0 {
				crc = crc<<1 ^ 0x31
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func alutechDecryptDataCRC(v uint8) uint8 {
	crc := v
	for i := 0; i < 8; i++ {
		if crc&0x80 != 0 {
			crc = crc<<1 ^ 0x31
		} else {
			crc <<= 1
		}
	}
	return ^crc
}

func encodeAlutech(f Frame) ([]int32, error) {
	raw := make([]int32, 0, 16+alutechBits*2)
	for i := 0; i < 4; i++ {
		raw = append(raw, mark(alutechTE), space(alutechTE))
	}
	raw = append(raw, mark(alutechTE), space(alutechTE*10))
	bitAt := func(i int) uint64 {
		if i < 8 {
			return uint64(f.CRC>>uint(i)) & 1
		}
		return bitRead(f.Key, i-8)
	}
	for i := alutechBits - 1; i > 0; i-- {
		if bitAt(i) == 1 {
			raw = append(raw, mark(alutechTE), space(alutechLong))
		} else {
			raw = append(raw, mark(alutechLong), space(alutechTE))
		}
	}
	if bitAt(0) == 1 {
		raw = append(raw, mark(alutechTE))
	} else {
		raw = append(raw, mark(alutechLong))
	}
	raw = append(raw, space(alutechTE*3))
	return raw, nil
}
