package rolling

import "fmt"

// Security+ 1.0 and 2.0 garage-door openers. Both carry a clear rolling
// counter, so a saved key can generate the next frame.

// --- Security+ 1.0 ---------------------------------------------------------

const (
	secV1TE     = 500
	secV1Long   = 1500
	secV1Delta  = 100
	secV1Header = 120 * secV1TE
	secV1P1     = 21
	secV1P2     = 42
)

func decodeSecPlusV1(raw []int32) (Frame, bool) {
	p := pulses(raw)
	var arr [44]uint8
	have1, have2 := false, false
	base := 0
	pos := 0
	for i := 0; i < len(p); i++ {
		if p[i].mark {
			continue
		}
		if !within(p[i].dur, secV1Header, secV1Delta*120) {
			continue
		}
		// Found a packet header; parse 21 ternary symbols.
		idx := i + 1
		if idx >= len(p) || !p[idx].mark {
			continue
		}
		if within(p[idx].dur, secV1TE, secV1Delta) {
			base, pos = 0, 0
			have1 = true
		} else if within(p[idx].dur, secV1Long, secV1Delta) {
			base, pos = secV1P1, 0
			have2 = true
		} else {
			continue
		}
		arr[base] = 0
		pos = 1
		j := idx
		for pos <= 20 && j+2 < len(p) {
			space := p[j+1]
			m := p[j+2]
			if !space.mark && !m.mark {
				if space.dur >= secV1Header-secV1Delta*120 {
					break
				}
			}
			if space.mark || !m.mark {
				break
			}
			switch {
			case within(space.dur, secV1TE*3, secV1Delta*3) && within(m.dur, secV1TE, secV1Delta):
				arr[base+pos] = 0
			case within(space.dur, secV1TE*2, secV1Delta*2) && within(m.dur, secV1TE*2, secV1Delta*2):
				arr[base+pos] = 1
			case within(space.dur, secV1TE, secV1Delta) && within(m.dur, secV1TE*3, secV1Delta*3):
				arr[base+pos] = 2
			default:
				pos = 99
			}
			pos++
			j += 2
		}
		if pos < 21 {
			if base == 0 {
				have1 = false
			} else {
				have2 = false
			}
			continue
		}
		i = j
		if have1 && have2 {
			return finishSecPlusV1(arr)
		}
	}
	return Frame{}, false
}

func finishSecPlusV1(arr [44]uint8) (Frame, bool) {
	rolling, fixed := uint32(0), uint32(0)
	acc := 0
	for i := 1; i < 21; i += 2 {
		digit := int(arr[i])
		rolling = rolling*3 + uint32(digit)
		acc += digit
		digit = (60 + int(arr[i+1]) - acc) % 3
		fixed = fixed*3 + uint32(digit)
		acc += digit
	}
	acc = 0
	for i := 22; i < 42; i += 2 {
		digit := int(arr[i])
		rolling = rolling*3 + uint32(digit)
		acc += digit
		digit = (60 + int(arr[i+1]) - acc) % 3
		fixed = fixed*3 + uint32(digit)
		acc += digit
	}
	rolling = uint32(reverseKey(uint64(rolling), 32))
	key := uint64(fixed)<<32 | uint64(rolling)
	f := Frame{Protocol: "Security+ 1.0", Bits: 42, Key: key}
	analyzeSecPlusV1(&f)
	return f, true
}

func analyzeSecPlusV1(f *Frame) {
	f.Fix = uint32(f.Key >> 32)
	f.Counter = uint32(f.Key & 0xFFFFFFFF)
	f.Button = uint8(f.Fix % 3)
	id0 := (f.Fix / 3) % 3
	id1 := (f.Fix / 9) % 3
	if id1 == 0 {
		f.Serial = (f.Fix / 27) % 2187
		f.Note = fmt.Sprintf("id1:%d id0:%d", id1, id0)
	} else {
		f.Serial = f.Fix / 27
		f.Note = fmt.Sprintf("id1:%d id0:%d", id1, id0)
	}
}

func encodeSecPlusV1(f Frame, advance bool) ([]int32, error) {
	fixed := uint32(f.Key >> 32)
	rolling := uint32(f.Key & 0xFFFFFFFF)
	if advance {
		rolling += 2
		if rolling == 0xFFFFFFFF {
			rolling = 0xE6000000
		}
	}
	if fixed > 0xCFD41B90 {
		return nil, fmt.Errorf("security+ 1.0 fixed part out of range")
	}
	rolling = uint32(reverseKey(uint64(rolling), 32))
	var rollArr, fixArr [20]uint8
	for i := 19; i >= 0; i-- {
		rollArr[i] = uint8(rolling % 3)
		rolling /= 3
		fixArr[i] = uint8(fixed % 3)
		fixed /= 3
	}
	var arr [44]uint8
	acc := 0
	for i := 1; i < 11; i++ {
		acc += int(rollArr[i-1])
		arr[i*2-1] = rollArr[i-1]
		acc += int(fixArr[i-1])
		arr[i*2] = uint8(acc % 3)
	}
	acc = 0
	for i := 11; i < 21; i++ {
		acc += int(rollArr[i-1])
		arr[i*2] = rollArr[i-1]
		acc += int(fixArr[i-1])
		arr[i*2+1] = uint8(acc % 3)
	}
	raw := []int32{mark(secV1TE), space(secV1Header - secV1TE), mark(secV1TE)}
	for i := 1; i <= 20; i++ {
		raw = append(raw, secV1Symbol(arr[i])...)
	}
	raw = append(raw, space(secV1TE*116), mark(secV1TE*3))
	for i := 22; i <= 41; i++ {
		raw = append(raw, secV1Symbol(arr[i])...)
	}
	raw = append(raw, space(secV1Header))
	return raw, nil
}

func secV1Symbol(v uint8) []int32 {
	switch v {
	case 0:
		return []int32{space(secV1TE * 3), mark(secV1TE)}
	case 1:
		return []int32{space(secV1TE * 2), mark(secV1TE * 2)}
	default:
		return []int32{space(secV1TE), mark(secV1TE * 3)}
	}
}

// --- Security+ 2.0 ---------------------------------------------------------

const (
	secV2TE      = 250
	secV2Long    = 500
	secV2Delta   = 110
	secV2Header  = uint64(0x3C0000000000)
	secV2HdrMask = uint64(0xFFFF3C0000000000)
	secV2PktMask = uint64(0x30000000000)
	secV2Pkt1    = uint64(0)
	secV2Pkt2    = uint64(0x010000000000)
	secV2Bits    = 62
	secV2Gap     = secV2Long * 136
)

func decodeSecPlusV2(raw []int32) (Frame, bool) {
	p := pulses(raw)
	var pkt1, pkt2 uint64
	for i := 0; i < len(p); i++ {
		if p[i].mark || !within(p[i].dur, secV2Long*130, secV2Delta*100) {
			continue
		}
		data, bits, ok := decodeManchesterBits(p[i+1:], secV2TE, secV2Long, secV2Delta,
			[]manchesterEvent{manReset, manLongHigh, manShortLow}, false, secV2Bits)
		if !ok || bits != secV2Bits {
			continue
		}
		if data&secV2HdrMask != secV2Header {
			continue
		}
		switch data & secV2PktMask {
		case secV2Pkt1:
			pkt1 = data
		case secV2Pkt2:
			if pkt1 != 0 {
				pkt2 = data
				f := Frame{
					Protocol: "Security+ 2.0", Bits: secV2Bits, Key: pkt2,
					Aux: pkt1, AuxBits: secV2Bits,
				}
				analyzeSecPlusV2(&f)
				return f, true
			}
		}
	}
	return Frame{}, false
}

type secHalf struct {
	roll  [9]uint8
	fixed uint32
}

func decodeSecPlusV2Half(data uint64) (secHalf, bool) {
	var h secHalf
	order := uint8((data >> 34) & 0xF)
	invert := uint8((data >> 30) & 0xF)
	var p [3]uint16
	for i := 29; i >= 0; i -= 3 {
		p[0] = p[0]<<1 | uint16(bitRead(data, i))
		p[1] = p[1]<<1 | uint16(bitRead(data, i-1))
		p[2] = p[2]<<1 | uint16(bitRead(data, i-2))
	}
	if !secMixInvert(invert, &p) || !secMixOrderDecode(order, &p) {
		return h, false
	}
	v := order<<4 | invert
	k := 0
	for i := 6; i >= 0; i -= 2 {
		h.roll[k] = (v >> uint(i)) & 0x3
		if h.roll[k] == 3 {
			return h, false
		}
		k++
	}
	for i := 8; i >= 0; i -= 2 {
		h.roll[k] = uint8((p[2] >> uint(i)) & 0x3)
		if h.roll[k] == 3 {
			return h, false
		}
		k++
	}
	h.fixed = uint32(p[0])<<10 | uint32(p[1])
	return h, true
}

func analyzeSecPlusV2(f *Frame) {
	f.Note = ""
	h1, ok1 := decodeSecPlusV2Half(f.Aux)
	h2, ok2 := decodeSecPlusV2Half(f.Key)
	if !ok1 || !ok2 {
		f.Note = "packet decode failed"
		return
	}
	var digits [18]uint8
	digits[0] = h2.roll[8]
	digits[1] = h1.roll[8]
	digits[2], digits[3], digits[4], digits[5] = h2.roll[4], h2.roll[5], h2.roll[6], h2.roll[7]
	digits[6], digits[7], digits[8], digits[9] = h1.roll[4], h1.roll[5], h1.roll[6], h1.roll[7]
	digits[10], digits[11], digits[12], digits[13] = h2.roll[0], h2.roll[1], h2.roll[2], h2.roll[3]
	digits[14], digits[15], digits[16], digits[17] = h1.roll[0], h1.roll[1], h1.roll[2], h1.roll[3]
	var rolling uint32
	for _, d := range digits {
		rolling = rolling*3 + uint32(d)
	}
	f.Counter = uint32(reverseKey(uint64(rolling), 28))
	f.Button = uint8(h1.fixed >> 12)
	f.Fix = h1.fixed
	f.Serial = h1.fixed<<20 | h2.fixed
}

func secMixInvert(invert uint8, p *[3]uint16) bool {
	switch invert {
	case 0x00:
		p[0] = ^p[0] & 0x3FF
		p[1] = ^p[1] & 0x3FF
	case 0x01:
		p[1] = ^p[1] & 0x3FF
	case 0x02:
		p[2] = ^p[2] & 0x3FF
	case 0x04:
		p[0] = ^p[0] & 0x3FF
		p[1] = ^p[1] & 0x3FF
		p[2] = ^p[2] & 0x3FF
	case 0x05, 0x0a:
		p[0] = ^p[0] & 0x3FF
		p[2] = ^p[2] & 0x3FF
	case 0x06:
		p[1] = ^p[1] & 0x3FF
		p[2] = ^p[2] & 0x3FF
	case 0x08:
		p[0] = ^p[0] & 0x3FF
	case 0x09:
	default:
		return false
	}
	return true
}

func secMixOrderDecode(order uint8, p *[3]uint16) bool {
	a, b, c := p[0], p[1], p[2]
	switch order {
	case 0x06, 0x09:
		p[2], p[0] = a, c
	case 0x08, 0x04:
		p[1], p[2], p[0] = a, b, c
	case 0x01:
		p[2], p[0], p[1] = a, b, c
	case 0x00:
		p[2], p[1] = b, c
	case 0x05:
		p[1], p[0] = a, b
	case 0x02, 0x0A:
	default:
		return false
	}
	return true
}

func secMixOrderEncode(order uint8, p *[3]uint16) bool {
	a, b, c := p[0], p[1], p[2]
	switch order {
	case 0x06, 0x09:
		a, b, c = p[2], p[1], p[0]
	case 0x08, 0x04:
		a, b, c = p[1], p[2], p[0]
	case 0x01:
		a, b, c = p[2], p[0], p[1]
	case 0x00:
		a, b, c = p[0], p[2], p[1]
	case 0x05:
		a, b, c = p[1], p[0], p[2]
	case 0x02, 0x0A:
	default:
		return false
	}
	p[0], p[1], p[2] = a, b, c
	return true
}

func secEncodeHalf(roll [9]uint8, fixed uint32) (uint64, bool) {
	p := [3]uint16{uint16(fixed>>10) & 0x3FF, uint16(fixed) & 0x3FF, 0}
	order := roll[0]<<2 | roll[1]
	invert := roll[2]<<2 | roll[3]
	p[2] = uint16(roll[4])<<8 | uint16(roll[5])<<6 | uint16(roll[6])<<4 |
		uint16(roll[7])<<2 | uint16(roll[8])
	if !secMixOrderEncode(order, &p) || !secMixInvert(invert, &p) {
		return 0, false
	}
	var data uint64
	for i := 0; i < 10; i++ {
		data <<= 3
		data |= bitRead(uint64(p[0]), 9-i)<<2 | bitRead(uint64(p[1]), 9-i)<<1 |
			bitRead(uint64(p[2]), 9-i)
	}
	data |= uint64(order)<<34 | uint64(invert)<<30
	return data, true
}

func encodeSecPlusV2(f Frame, advance bool) ([]int32, error) {
	if f.Aux == 0 {
		return nil, fmt.Errorf("security+ 2.0 needs packet 1 (Aux)")
	}
	h1, ok1 := decodeSecPlusV2Half(f.Aux)
	h2, ok2 := decodeSecPlusV2Half(f.Key)
	if !ok1 || !ok2 {
		return nil, fmt.Errorf("security+ 2.0 packet decode failed")
	}
	if advance {
		f.Counter++
		if f.Counter > 0xFFFFFFF {
			f.Counter = 0xE500000
		}
	}
	fixed1 := uint32(f.Button)<<12 | f.Serial>>20
	fixed2 := f.Serial & 0xFFFFF
	_ = h1
	_ = h2
	rolling := uint32(reverseKey(uint64(f.Counter), 28))
	var digits [18]uint8
	for i := 17; i >= 0; i-- {
		digits[i] = uint8(rolling % 3)
		rolling /= 3
	}
	var r1, r2 [9]uint8
	r2[8], r1[8] = digits[0], digits[1]
	r2[4], r2[5], r2[6], r2[7] = digits[2], digits[3], digits[4], digits[5]
	r1[4], r1[5], r1[6], r1[7] = digits[6], digits[7], digits[8], digits[9]
	r2[0], r2[1], r2[2], r2[3] = digits[10], digits[11], digits[12], digits[13]
	r1[0], r1[1], r1[2], r1[3] = digits[14], digits[15], digits[16], digits[17]
	v1, ok := secEncodeHalf(r1, fixed1)
	if !ok {
		return nil, fmt.Errorf("security+ 2.0 packet 1 encode failed")
	}
	v2, ok := secEncodeHalf(r2, fixed2)
	if !ok {
		return nil, fmt.Errorf("security+ 2.0 packet 2 encode failed")
	}
	pkt1 := secV2Header | secV2Pkt1 | v1
	pkt2 := secV2Header | secV2Pkt2 | v2
	raw := []int32{mark(secV2TE), space(secV2Gap)}
	raw = append(raw, manchesterCanonical(pkt1, secV2Bits, secV2TE)...)
	raw = append(raw, space(secV2Gap))
	raw = append(raw, manchesterCanonical(pkt2, secV2Bits, secV2TE)...)
	raw = append(raw, space(secV2Gap))
	return raw, nil
}
