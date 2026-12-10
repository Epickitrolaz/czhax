package rolling

// iDo 117/111. 48-bit frame: a 24-bit clear fix part and a 24-bit encrypted
// hop part. Serial and button are readable, the counter is not.

const (
	idoTE    = 450
	idoLong  = 1450
	idoDelta = 150
	idoBits  = 48
)

func decodeIDO(raw []int32) (Frame, bool) {
	p := pulses(raw)
	for i := 0; i+1 < len(p); i++ {
		if !p[i].mark || !within(p[i].dur, idoTE*10, idoDelta*5) {
			continue
		}
		if p[i+1].mark || !within(p[i+1].dur, idoTE*10, idoDelta*5) {
			continue
		}
		var data uint64
		bits := 0
		for j := i + 2; j+1 < len(p) && bits < idoBits; j += 2 {
			if !p[j].mark {
				break
			}
			if p[j].dur >= idoTE*5+idoDelta {
				break
			}
			if p[j+1].mark {
				break
			}
			switch {
			case within(p[j].dur, idoTE, idoDelta) && within(p[j+1].dur, idoLong, idoDelta*3):
				data <<= 1
			case within(p[j].dur, idoTE, idoDelta*3) && within(p[j+1].dur, idoTE, idoDelta):
				data = data<<1 | 1
			default:
				bits = -1
			}
			if bits < 0 {
				break
			}
			bits++
		}
		if bits != idoBits {
			continue
		}
		f := Frame{Protocol: "iDo 117/111", Bits: bits, Key: data}
		analyzeIDO(&f)
		return f, true
	}
	return Frame{}, false
}

func analyzeIDO(f *Frame) {
	key := reverseKey(f.Key, f.Bits)
	f.Fix = uint32(key & 0xFFFFFF)
	f.Hop = uint32((key >> 24) & 0xFFFFFF)
	f.Serial = f.Fix & 0xFFFFF
	f.Button = uint8((f.Fix >> 20) & 0xF)
	f.Note = "encrypted hop (replay only)"
}

func encodeIDO(f Frame) ([]int32, error) {
	raw := []int32{mark(idoTE * 10), space(idoTE * 10)}
	raw = append(raw, pwmBits(f.Key, idoBits, pwmEncoding{
		OneMark: idoTE, OneSpace: idoTE,
		ZeroMark: idoTE, ZeroSpace: idoLong,
	})...)
	raw = append(raw, mark(idoTE*6), space(idoLong*3))
	return raw, nil
}
