package rolling

// decodeManchesterBits walks pulses using the Flipper Manchester state
// machine. init contains the events the protocol applies after its sync.
// The result is accumulated MSB-first; invert flips every decoded bit.
func decodeManchesterBits(p []pulse, te, teLong, delta int, init []manchesterEvent,
	invert bool, maxBits int) (uint64, int, bool) {
	var m manchester
	m.reset()
	for _, ev := range init {
		m.advance(ev)
	}
	var data uint64
	bits := 0
	for _, x := range p {
		if bits >= maxBits {
			return data, bits, true
		}
		if !x.mark && x.dur >= teLong*2+delta {
			return data, bits, bits > 0
		}
		var ev manchesterEvent
		switch {
		case x.mark && within(x.dur, te, delta):
			ev = manShortHigh
		case x.mark && within(x.dur, teLong, delta):
			ev = manLongHigh
		case !x.mark && within(x.dur, te, delta):
			ev = manShortLow
		case !x.mark && within(x.dur, teLong, delta):
			ev = manLongLow
		default:
			return data, bits, false
		}
		if b, ok := m.advance(ev); ok {
			if invert {
				b = !b
			}
			data = data<<1 | boolBit(b)
			bits++
		}
	}
	return data, bits, bits > 0
}

// decodeManchesterFrom finds a sync space and decodes the following run.
func decodeManchesterFrom(raw []int32, syncTE, te, teLong, delta int, init []manchesterEvent,
	invert bool, maxBits int) (uint64, int, bool) {
	p := pulses(raw)
	for i := 0; i < len(p); i++ {
		if p[i].mark || !within(p[i].dur, syncTE, delta) {
			continue
		}
		data, bits, ok := decodeManchesterBits(p[i+1:], te, teLong, delta, init, invert, maxBits)
		if ok && bits > 0 {
			return data, bits, true
		}
	}
	return 0, 0, false
}
