package rolling

// pwmFrame builds mark/space pairs for one bit payload.
type pwmEncoding struct {
	OneMark, OneSpace   int
	ZeroMark, ZeroSpace int
}

func pwmBits(data uint64, bits int, enc pwmEncoding) []int32 {
	raw := make([]int32, 0, bits*2)
	for i := bits - 1; i >= 0; i-- {
		if bitRead(data, i) == 1 {
			raw = append(raw, int32(enc.OneMark), -int32(enc.OneSpace))
		} else {
			raw = append(raw, int32(enc.ZeroMark), -int32(enc.ZeroSpace))
		}
	}
	return raw
}

func mark(d int) int32  { return int32(d) }
func space(d int) int32 { return -int32(d) }

// scanPWM decodes a run of mark/space pairs after start, using the given
// encoding, until end() reports a stop pulse or maxBits is reached.
func scanPWM(raw []int32, start int, enc pwmEncoding, delta int, maxBits int) (uint64, int) {
	var data uint64
	bits := 0
	for i := start; i+1 < len(raw) && bits < maxBits; i += 2 {
		m, s := raw[i], raw[i+1]
		if m <= 0 {
			break
		}
		md, sd := int(m), absInt(int(s))
		switch {
		case within(md, enc.OneMark, delta) && within(sd, enc.OneSpace, delta):
			data = data<<1 | 1
		case within(md, enc.ZeroMark, delta) && within(sd, enc.ZeroSpace, delta):
			data = data << 1
		default:
			return data, bits
		}
		bits++
	}
	return data, bits
}

// manchesterCanonical emits IEEE-style Manchester symbols: a 0 bit is a mark
// followed by a space, a 1 bit is a space followed by a mark. Consecutive
// half-bits of the same level are merged so the result is an airwave pulse
// train.
func manchesterCanonical(data uint64, bits, te int) []int32 {
	raw := make([]int32, 0, bits*2)
	for i := bits - 1; i >= 0; i-- {
		if bitRead(data, i) == 1 {
			raw = append(raw, -int32(te), int32(te))
		} else {
			raw = append(raw, int32(te), -int32(te))
		}
	}
	return mergePulses(raw)
}
