package rolling

// Scher-Khan / Magicar car alarms. The dynamic 51-bit frame carries its
// counter in the clear, so it can be advanced. 2-FSK remotes.

const (
	scherShort = 750
	scherLong  = 1100
	scherDelta = 150
)

func decodeScherKhan(raw []int32) (Frame, bool) {
	p := pulses(raw)
	header := 0
	for i := 0; i+1 < len(p); i += 2 {
		if p[i].mark && !p[i+1].mark && within(p[i].dur, scherShort*2, scherDelta) &&
			within(p[i+1].dur, scherShort*2, scherDelta) {
			header++
			continue
		}
		if header >= 2 && p[i].mark && !p[i+1].mark && within(p[i].dur, scherShort, scherDelta) &&
			within(p[i+1].dur, scherShort, scherDelta) {
			data, count := decodeScherBits(p[i+2:])
			bits := count + 1
			if bits >= 35 {
				f := Frame{Protocol: "Scher-Khan", Bits: bits, Key: data}
				analyzeScherKhan(&f, bits)
				return f, true
			}
		}
		header = 0
	}
	return Frame{}, false
}

func decodeScherBits(p []pulse) (uint64, int) {
	var data uint64
	bits := 0
	for i := 0; i+1 < len(p); i += 2 {
		if !p[i].mark {
			break
		}
		if p[i].dur >= scherLong+scherDelta*2 {
			break
		}
		if p[i+1].mark {
			break
		}
		switch {
		case within(p[i].dur, scherShort, scherDelta) &&
			within(p[i+1].dur, scherShort, scherDelta):
			data <<= 1
		case within(p[i].dur, scherLong, scherDelta) &&
			within(p[i+1].dur, scherLong, scherDelta):
			data = data<<1 | 1
		default:
			return data, bits
		}
		bits++
	}
	return data, bits
}

func analyzeScherKhan(f *Frame, bits int) {
	switch bits {
	case 35:
		f.Note = "MAGIC CODE static"
	case 51:
		f.Button = uint8((f.Key >> 24) & 0x0F)
		f.Serial = uint32(((f.Key >> 24) & 0xFFFFFF0) | ((f.Key >> 20) & 0x0F))
		f.Counter = uint32(f.Key & 0xFFFF)
		f.Note = "MAGIC CODE dynamic"
	default:
		f.Note = "MAGIC CODE variant"
	}
}

func encodeScherKhan(f Frame, advance bool) ([]int32, error) {
	if advance && f.Bits == 51 {
		f.Counter = (f.Counter + 1) & 0xFFFF
		f.Key = (f.Key &^ 0xFFFF) | uint64(f.Counter)
	}
	raw := []int32{
		mark(scherShort * 2), space(scherShort * 2),
		mark(scherShort * 2), space(scherShort * 2),
		mark(scherShort), space(scherShort),
	}
	dataBits := f.Bits - 1
	for i := dataBits - 1; i >= 0; i-- {
		if bitRead(f.Key, i) == 1 {
			raw = append(raw, mark(scherLong), space(scherLong))
		} else {
			raw = append(raw, mark(scherShort), space(scherShort))
		}
	}
	raw = append(raw, mark(scherLong*2), space(scherShort*3))
	return raw, nil
}
