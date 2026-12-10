package rolling

// Nice FloR-S / Nice One. The counter and serial are encrypted with a
// manufacturer rainbow table, so the frame is kept verbatim and can be
// replayed; the table is not distributed with CZHax.

const (
	niceTE    = 500
	niceDelta = 300
)

func decodeNiceFlorS(raw []int32) (Frame, bool) {
	p := pulses(raw)
	// Find the 38*TE gap followed by the 3*TE / 3*TE header.
	for i := 0; i+3 < len(p); i++ {
		if p[i].mark || !within(p[i].dur, niceTE*38, niceDelta*38) {
			continue
		}
		if !p[i+1].mark || !within(p[i+1].dur, niceTE*3, niceDelta*3) {
			continue
		}
		if p[i+2].mark || !within(p[i+2].dur, niceTE*3, niceDelta*3) {
			continue
		}
		bits, data, ok := niceData(p[i+3:])
		if !ok || (bits != 52 && bits != 72) {
			continue
		}
		f := Frame{Protocol: "Nice FloR-S", Bits: bits, Key: data}
		if bits == 72 {
			// Nice One adds a 20-bit block after the Flor-S payload.
			f.Key = data >> 20
			f.Bits = 52
			f.Aux = data & 0xFFFFF
			f.AuxBits = 20
		}
		analyzeNice(&f)
		return f, true
	}
	return Frame{}, false
}

// niceData decodes mark/space pairs until the 3*TE stop mark. The returned
// data is accumulated MSB-first exactly like the Flipper decoder.
func niceData(p []pulse) (int, uint64, bool) {
	var data uint64
	bits := 0
	for i := 0; i+1 < len(p); i += 2 {
		if !p[i].mark {
			return bits, data, false
		}
		if within(p[i].dur, niceTE*3, niceDelta) {
			return bits, data, true
		}
		if p[i+1].mark {
			return bits, data, false
		}
		switch {
		case within(p[i].dur, niceTE, niceDelta) && within(p[i+1].dur, niceTE*2, niceDelta):
			data = data << 1
		case within(p[i].dur, niceTE*2, niceDelta) && within(p[i+1].dur, niceTE, niceDelta):
			data = data<<1 | 1
		default:
			return bits, data, false
		}
		bits++
	}
	return bits, data, false
}

func analyzeNice(f *Frame) {
	// Without the Nice rainbow table only the parcel key is recoverable.
	f.Note = "encrypted payload (rainbow table required)"
}

func encodeNice(f Frame) ([]int32, error) {
	raw := []int32{mark(niceTE), space(niceTE * 38), mark(niceTE * 3), space(niceTE * 3)}
	enc := pwmEncoding{
		OneMark: niceTE * 2, OneSpace: niceTE,
		ZeroMark: niceTE, ZeroSpace: niceTE * 2,
	}
	if f.AuxBits == 20 {
		// Nice One is one 72-bit run: 52 Flor-S bits followed by 20 bits.
		bits := f.Bits
		if bits == 0 {
			bits = 52
		}
		combined := f.Key<<uint(f.AuxBits) | (f.Aux & (1<<uint(f.AuxBits) - 1))
		raw = append(raw, pwmBits(combined, bits+f.AuxBits, enc)...)
	} else {
		bits := f.Bits
		if bits == 0 {
			bits = 52
		}
		raw = append(raw, pwmBits(f.Key, bits, enc)...)
	}
	raw = append(raw, mark(niceTE*3), space(niceTE*20))
	return raw, nil
}
