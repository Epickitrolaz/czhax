package rolling

// FAAC SLH. 64-bit OOK frame with a 2*TE long preamble. The lower 32 bits
// carry the serial/button in the clear; the upper 32 bits are the encrypted
// hopping counter, so the frame is replayed bit-for-bit.

const (
	faacTE    = 255
	faacLong  = 595
	faacDelta = 100
	faacBits  = 64
)

func decodeFAACSLH(raw []int32) (Frame, bool) {
	p := pulses(raw)
	for i := 0; i+1 < len(p); i++ {
		if !p[i].mark || !within(p[i].dur, faacLong*2, faacDelta*3) {
			continue
		}
		if p[i+1].mark || !within(p[i+1].dur, faacLong*2, faacDelta*3) {
			continue
		}
		var data uint64
		bits := 0
		for j := i + 2; j+1 < len(p) && bits < faacBits; j += 2 {
			if !p[j].mark {
				break
			}
			if p[j].dur >= faacTE*3+faacDelta {
				break
			}
			if p[j+1].mark {
				break
			}
			switch {
			case within(p[j].dur, faacTE, faacDelta) && within(p[j+1].dur, faacLong, faacDelta):
				data <<= 1
			case within(p[j].dur, faacLong, faacDelta) && within(p[j+1].dur, faacTE, faacDelta):
				data = data<<1 | 1
			default:
				bits = -1
			}
			if bits < 0 {
				break
			}
			bits++
		}
		if bits != faacBits {
			continue
		}
		f := Frame{Protocol: "FAAC SLH", Bits: bits, Key: data}
		analyzeFAAC(&f)
		return f, true
	}
	return Frame{}, false
}

func analyzeFAAC(f *Frame) {
	key := reverseKey(f.Key, f.Bits)
	f.Fix = uint32(key & 0xFFFFFFFF)
	f.Hop = uint32((key >> 32) & 0xFFFFFFFF)
	f.Serial = f.Fix & 0x0FFFFFFF
	f.Button = uint8((f.Fix >> 28) & 0xF)
	f.Note = "encrypted hop (replay only)"
}

func encodeFAAC(f Frame) ([]int32, error) {
	raw := []int32{mark(faacLong * 2), space(faacLong * 2)}
	raw = append(raw, pwmBits(f.Key, faacBits, pwmEncoding{
		OneMark: faacLong, OneSpace: faacTE,
		ZeroMark: faacTE, ZeroSpace: faacLong,
	})...)
	raw = append(raw, mark(faacTE*4), space(faacLong*5))
	return raw, nil
}
