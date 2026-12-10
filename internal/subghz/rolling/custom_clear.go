package rolling

// Custom-firmware dynamic protocols with a clear or reversible rolling counter:
// Phoenix V2, Prastel and Ditec GOL4. These are part of the rolling-code set
// shipped by custom Flipper firmware distributions.

// --- Phoenix V2 -------------------------------------------------------------

const (
	phxTE    = 427
	phxLong  = 853
	phxDelta = 100
	phxBits  = 52
)

func decodePhoenixV2(raw []int32) (Frame, bool) {
	p := pulses(raw)
	for i := 0; i < len(p); i++ {
		if p[i].mark || !within(p[i].dur, phxTE*60, phxDelta*30) {
			continue
		}
		if i+1 >= len(p) || !p[i+1].mark || !within(p[i+1].dur, phxTE*6, phxDelta*4) {
			continue
		}
		data, bits := decodePhoenixBits(p[i+2:])
		if bits != phxBits {
			continue
		}
		f := Frame{Protocol: "Phoenix V2", Bits: phxBits, Key: data}
		analyzePhoenix(&f)
		return f, true
	}
	return Frame{}, false
}

func decodePhoenixBits(p []pulse) (uint64, int) {
	var data uint64
	bits := 0
	for i := 0; i+1 < len(p) && bits < phxBits; i += 2 {
		if p[i].mark || !p[i+1].mark {
			break
		}
		if p[i].dur >= phxTE*10+phxDelta {
			break
		}
		switch {
		case within(p[i].dur, phxTE, phxDelta) && within(p[i+1].dur, phxLong, phxDelta*3):
			data = data<<1 | 1
		case within(p[i].dur, phxLong, phxDelta*3) && within(p[i+1].dur, phxTE, phxDelta):
			data <<= 1
		default:
			return data, bits
		}
		bits++
	}
	return data, bits
}

func analyzePhoenix(f *Frame) {
	rev := reverseKey(f.Key, phxBits+4)
	f.Serial = uint32(rev & 0xFFFFFFFF)
	f.Button = uint8((rev >> 32) & 0xF)
	f.Counter = uint32(phoenixDecryptCounter(rev))
	f.Note = "encrypted counter"
}

func phoenixDecryptCounter(fullKey uint64) uint16 {
	encrypted := uint16((fullKey >> 40) & 0xFFFF)
	byte1 := uint8(encrypted >> 8)
	byte2 := uint8(encrypted & 0xFF)
	xor1 := uint8(fullKey >> 24)
	xor2 := uint8((fullKey >> 16) & 0xFF)
	for i := 0; i < 16; i++ {
		msb1 := byte1 & 0x80
		lsb2 := byte2 & 1
		byte2 = byte2>>1 | msb1
		byte1 = byte1<<1 | lsb2
		if msb1 == 0 {
			byte1 ^= xor1
			byte2 = (byte2 ^ xor2) & 0x7F
		}
	}
	return uint16(byte2)<<8 | uint16(byte1)
}

func phoenixEncryptCounter(fullKey uint64, counter uint16) uint16 {
	xor1 := uint8(fullKey >> 24)
	xor2 := uint8((fullKey >> 16) & 0xFF)
	byte2 := uint8(counter >> 8)
	byte1 := uint8(counter & 0xFF)
	for i := 0; i < 16; i++ {
		msbPrev := byte2 & 0x80
		if msbPrev == 0 {
			byte2 ^= xor2
			byte1 ^= xor1
		}
		lsb := byte1 & 1
		byte2 = byte2<<1 | lsb
		byte1 = byte1>>1 | msbPrev
	}
	return uint16(byte1)<<8 | uint16(byte2)
}

func encodePhoenix(f Frame, advance bool) ([]int32, error) {
	key := f.Key
	if advance {
		f.Counter = (f.Counter + 1) & 0xFFFF
		decrypted := uint64(f.Counter)<<40 | uint64(f.Button&0xF)<<32 | uint64(f.Serial)
		enc := phoenixEncryptCounter(decrypted, uint16(f.Counter))
		key = reverseKey(uint64(enc)<<40|uint64(f.Button&0xF)<<32|uint64(f.Serial), phxBits+4) &
			(1<<phxBits - 1)
	}
	raw := []int32{mark(phxTE), space(phxTE * 60), mark(phxTE * 6)}
	for i := phxBits - 1; i >= 0; i-- {
		if bitRead(key, i) == 1 {
			raw = append(raw, space(phxTE), mark(phxLong))
		} else {
			raw = append(raw, space(phxLong), mark(phxTE))
		}
	}
	raw = append(raw, space(phxTE*12))
	return raw, nil
}

// --- Prastel ----------------------------------------------------------------

const (
	prastelTE     = 320
	prastelLong   = 640
	prastelDelta  = 150
	prastelBits   = 42
	prastelHeader = 76 * prastelTE
)

func decodePrastel(raw []int32) (Frame, bool) {
	p := pulses(raw)
	for i := 0; i < len(p); i++ {
		if p[i].mark || p[i].dur < prastelTE*12 || p[i].dur > prastelTE*86 {
			continue
		}
		if i+1 >= len(p) || !p[i+1].mark || !within(p[i+1].dur, prastelTE, prastelDelta) {
			continue
		}
		data, bits := decodePrastelBits(p[i+2:])
		if bits != prastelBits {
			continue
		}
		f := Frame{Protocol: "Prastel", Bits: prastelBits, Key: data}
		analyzePrastel(&f)
		return f, true
	}
	return Frame{}, false
}

func decodePrastelBits(p []pulse) (uint64, int) {
	var data uint64
	bits := 0
	for i := 0; i+1 < len(p) && bits < prastelBits; i += 2 {
		if p[i].mark || !p[i+1].mark {
			break
		}
		if p[i].dur >= prastelTE*4 {
			break
		}
		switch {
		case within(p[i].dur, prastelTE, prastelDelta) &&
			within(p[i+1].dur, prastelLong, prastelDelta):
			data <<= 1
		case within(p[i].dur, prastelLong, prastelDelta) &&
			within(p[i+1].dur, prastelTE, prastelDelta):
			data = data<<1 | 1
		default:
			return data, bits
		}
		bits++
	}
	return data, bits
}

func prastelReverseByte(v uint8) uint8 {
	v = v>>4 | v<<4
	v = (v&0xCC)>>2 | (v&0x33)<<2
	v = (v&0xAA)>>1 | (v&0x55)<<1
	return v
}

func prastelParity(v uint8) uint8 {
	v ^= v >> 4
	return uint8((uint16(0x6996) >> (v & 0x0F)) & 1)
}

func prastelUnpack(data uint64) [7]uint8 {
	payload := (uint64((data>>30)&0xFFF) << 32) | uint64(uint32(data<<2))
	var p [7]uint8
	for i := 0; i < 7; i++ {
		p[i] = uint8(payload >> (48 - 8*i))
	}
	return p
}

func prastelPack(p [7]uint8) uint64 {
	var payload uint64
	for i := 0; i < 7; i++ {
		payload |= uint64(p[i]) << (48 - 8*i)
	}
	return (payload >> 2) & 0x3FFFFFFFFFF
}

func prastelUnscramble(p [7]uint8) [7]uint8 {
	var carry uint8
	for round := 0; round < 3; round++ {
		for i := 2; i <= 6; i++ {
			cur := p[i]
			p[i] = carry<<7 | cur>>1
			carry = cur & 1
		}
	}
	p[0] = prastelReverseByte(p[0])
	t2 := p[2] & 0xDF
	p[1] = prastelReverseByte(p[1])
	p[3] = prastelReverseByte(p[3])
	p[4] = prastelReverseByte(p[4])
	swapped := t2<<4 | t2>>4
	p[2] = prastelReverseByte(^swapped)
	p6 := p[6]
	p[5] = prastelReverseByte(p[5])
	if p6&1 != 0 {
		p[5] ^= 1
	}
	t := (p[5]*21 + 1) * 21
	x := prastelReverseByte(p6)
	n := t + 1
	if n != 0 {
		limit := ^t
		var i uint8
		for {
			x = x*21 + 1
			i++
			if !(limit > i) {
				break
			}
		}
	}
	p[5] = n ^ 0xA7
	p[6] = x ^ 0x69
	return p
}

func prastelScramble(p [7]uint8) [7]uint8 {
	n := p[5] ^ 0xA7
	x := p[6] ^ 0x69
	for i := uint8(0); n > i; i++ {
		x = x*21 + 1
	}
	for i := 0; i < 254; i++ {
		n = n*21 + 1
	}
	flip := x&0x80 != 0
	p[0] = prastelReverseByte(p[0])
	p[1] = prastelReverseByte(p[1])
	p[3] = prastelReverseByte(p[3])
	p[4] = prastelReverseByte(p[4])
	if flip {
		n ^= 1
	}
	if p[2] == 0 {
		p[2] = 0xF0
	}
	w := ^prastelReverseByte(p[2])
	p[2] = (w << 4 & 0xD0) | (w >> 4 & 0x0F)
	p[5] = prastelReverseByte(n)
	p[6] = prastelReverseByte(x)
	p5 := prastelParity(p[5])
	p6 := prastelParity(p[6])
	var carry uint8
	for round := 0; round < 3; round++ {
		for i := 6; i >= 2; i-- {
			cur := p[i]
			p[i] = cur<<1 | carry
			carry = cur >> 7
		}
	}
	if p5 == p6 {
		p[6] &^= 0x04
	} else {
		p[6] |= 0x04
	}
	return p
}

func prastelBtnFromRaw(raw uint8) uint8 {
	btnMap := [8]uint8{0x04, 0x00, 0x00, 0x00, 0x03, 0x00, 0x02, 0x01}
	idx := (raw & 0x0F) - 7
	if idx <= 7 {
		return btnMap[idx]
	}
	return 0
}

func analyzePrastel(f *Frame) {
	p := prastelUnscramble(prastelUnpack(f.Key))
	f.Serial = ((uint32(p[1]) & 0xF0) << 8) | uint32(p[3]) |
		((uint32(p[4]) << 12) & 0xF0000) | ((uint32(p[2]) & 0x0F) << 8) |
		((uint32(p[2]) & 0x80) << 13)
	f.Button = prastelBtnFromRaw(p[4])
	f.Counter = uint32(p[5]) | uint32(p[6])<<8
}

func prastelGenData(key uint64, btn uint8, cnt uint16) uint64 {
	p := prastelUnscramble(prastelUnpack(key))
	rawMap := [5]uint8{0x00, 0x0E, 0x0D, 0x0B, 0x07}
	raw := uint8(0)
	if btn >= 1 && btn <= 4 {
		raw = rawMap[btn]
	}
	if raw == 0 {
		raw = p[4] & 0x0F
	}
	p[4] = p[4]&0xF0 | raw
	p[5] = uint8(cnt)
	p[6] = uint8(cnt >> 8)
	p = prastelScramble(p)
	return prastelPack(p)
}

func encodePrastel(f Frame, advance bool) ([]int32, error) {
	key := f.Key
	if advance {
		f.Counter = (f.Counter + 1) & 0xFFFF
		key = prastelGenData(key, f.Button, uint16(f.Counter))
	}
	raw := []int32{mark(prastelTE), space(prastelHeader), mark(prastelTE)}
	for i := prastelBits - 1; i >= 0; i-- {
		if bitRead(key, i) == 1 {
			raw = append(raw, space(prastelLong), mark(prastelTE))
		} else {
			raw = append(raw, space(prastelTE), mark(prastelLong))
		}
	}
	raw = append(raw, space(prastelTE*6))
	return raw, nil
}

// --- Ditec GOL4 -------------------------------------------------------------

const (
	ditecTE    = 400
	ditecLong  = 1100
	ditecDelta = 200
	ditecBits  = 54
)

func ditecBitReverse(b uint8) uint8 {
	var r uint8
	for i := 0; i < 8; i++ {
		r = r<<1 | b&1
		b >>= 1
	}
	return r
}

func ditecStep(seed, steps uint8) uint8 {
	x := seed
	for i := uint8(0); i < steps; i++ {
		x = 21*x + 1
	}
	return x
}

func ditecInverse(target, steps uint8) uint8 {
	if steps == 0 {
		return target
	}
	return ditecStep(target, uint8(256-int(steps)))
}

func ditecDecodeKey(key uint64) (serial uint32, btn uint8, cnt uint16, ok bool) {
	raw := make([]uint8, 7)
	for i := 0; i < ditecBits; i++ {
		if bitRead(key, ditecBits-1-i) == 1 {
			raw[i/8] |= 1 << (7 - i%8)
		}
	}
	var carry uint8
	for r := 0; r < 3; r++ {
		for i := 2; i < 7; i++ {
			nc := raw[i] & 1
			raw[i] = raw[i]>>1 | carry<<7
			carry = nc
		}
	}
	raw[0], raw[1], raw[3], raw[4] = ditecBitReverse(raw[0]), ditecBitReverse(raw[1]),
		ditecBitReverse(raw[3]), ditecBitReverse(raw[4])
	b2 := raw[2] & 0xDF
	b2 = b2<<4 | b2>>4
	b2 = ^b2
	raw[2] = ditecBitReverse(b2)
	raw[5] = ditecBitReverse(raw[5])
	raw[6] = ditecBitReverse(raw[6])
	if raw[6]&0x80 != 0 {
		raw[5] ^= 1
	}
	raw[5] = ditecInverse(raw[5], 0xFE)
	raw[6] = ditecInverse(raw[6], raw[5])
	raw[5] ^= 0xA7
	raw[6] ^= 0x69
	serial = uint32(raw[0])<<24 | uint32(raw[4])<<16 | uint32(raw[1])<<8 | uint32(raw[3])
	btn = raw[2] & 0x0F
	cnt = uint16(raw[5]) | uint16(raw[6])<<8
	return serial, btn, cnt, true
}

func ditecEncodeKey(serial uint32, btn uint8, cnt uint16) uint64 {
	raw := make([]uint8, 7)
	raw[0] = uint8(serial >> 24)
	raw[4] = uint8(serial >> 16)
	raw[1] = uint8(serial >> 8)
	raw[3] = uint8(serial)
	raw[2] = btn & 0x0F
	raw[5] = uint8(cnt)
	raw[6] = uint8(cnt >> 8)
	dec5 := raw[5] ^ 0xA7
	dec6 := raw[6] ^ 0x69
	enc6 := ditecStep(dec6, dec5)
	enc5 := ditecStep(dec5, 0xFE)
	if enc6&0x80 != 0 {
		enc5 ^= 1
	}
	raw[5], raw[6] = enc5, enc6
	raw[0], raw[1], raw[3], raw[4] = ditecBitReverse(raw[0]), ditecBitReverse(raw[1]),
		ditecBitReverse(raw[3]), ditecBitReverse(raw[4])
	if raw[2] == 0 {
		raw[2] = 0xF0
	}
	b2 := ditecBitReverse(raw[2])
	b2 = ^b2
	b2 = b2<<4 | b2>>4
	b2 &= 0xDF
	raw[2] = b2
	raw[5], raw[6] = ditecBitReverse(raw[5]), ditecBitReverse(raw[6])
	p5 := ditecParity(raw[5])
	p6 := ditecParity(raw[6])
	var carry uint8
	for r := 0; r < 3; r++ {
		for i := 6; i >= 2; i-- {
			nc := raw[i] >> 7
			raw[i] = raw[i]<<1 | carry
			carry = nc
		}
	}
	if p5 == p6 {
		raw[6] &^= 0x04
	} else {
		raw[6] |= 0x04
	}
	var key uint64
	for i := 0; i < ditecBits; i++ {
		key = key<<1 | uint64(raw[i/8]>>(7-i%8)&1)
	}
	return key
}

func ditecParity(b uint8) uint8 {
	var p uint8
	for i := 0; i < 8; i++ {
		p ^= b >> i & 1
	}
	return p
}

func decodeDitec(raw []int32) (Frame, bool) {
	p := pulses(raw)
	for i := 0; i < len(p); i++ {
		if p[i].mark || !within(p[i].dur, ditecLong*22, ditecLong*4) {
			continue
		}
		if i+1 >= len(p) || !p[i+1].mark || !within(p[i+1].dur, ditecTE*2, ditecDelta*2) {
			continue
		}
		data, bits := decodeDitecBits(p[i+2:])
		if bits != ditecBits {
			continue
		}
		f := Frame{Protocol: "Ditec GOL4", Bits: ditecBits, Key: data}
		analyzeDitec(&f)
		return f, true
	}
	return Frame{}, false
}

func decodeDitecBits(p []pulse) (uint64, int) {
	var data uint64
	bits := 0
	for i := 0; i+1 < len(p) && bits < ditecBits; i += 2 {
		if p[i].mark || !p[i+1].mark {
			break
		}
		if within(p[i].dur, ditecLong*20, ditecLong*3) {
			break
		}
		switch {
		case within(p[i].dur, ditecTE, ditecDelta) && within(p[i+1].dur, ditecLong, ditecDelta):
			data = data<<1 | 1
		case within(p[i].dur, ditecLong, ditecDelta) && within(p[i+1].dur, ditecTE, ditecDelta):
			data <<= 1
		default:
			return data, bits
		}
		bits++
	}
	return data, bits
}

func analyzeDitec(f *Frame) {
	serial, btn, cnt, ok := ditecDecodeKey(f.Key)
	if !ok {
		return
	}
	f.Serial, f.Button, f.Counter = serial, btn, uint32(cnt)
}

func encodeDitec(f Frame, advance bool) ([]int32, error) {
	key := f.Key
	if advance {
		f.Counter = (f.Counter + 1) & 0xFFFF
		key = ditecEncodeKey(f.Serial, f.Button, uint16(f.Counter))
	}
	raw := []int32{mark(ditecTE), space(ditecLong * 22), mark(ditecTE * 2)}
	for i := ditecBits - 1; i >= 0; i-- {
		if bitRead(key, i) == 1 {
			raw = append(raw, space(ditecTE), mark(ditecLong))
		} else {
			raw = append(raw, space(ditecLong), mark(ditecTE))
		}
	}
	raw = append(raw, space(ditecLong*20))
	return raw, nil
}
