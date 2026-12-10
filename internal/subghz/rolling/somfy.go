package rolling

import "fmt"

// Somfy Telis (56-bit) and Keytis (80-bit) use the Somfy RTS frame layout:
// a hardware sync of 4*TE pulses, a 7*TE software sync and Manchester data.
// The counter is not encrypted, only XOR-obfuscated.

const (
	somfyTE       = 640
	somfyDelta    = 250
	somfyHeaderTE = 4
	somfySyncTE   = 7
)

type somfyDecoder struct {
	name    string
	step    int
	header  int
	data    uint64
	bits    int
	pdc     uint64
	pdcBits int
	minBits int
	man     manchester
	found   bool
	frame   Frame
}

func newSomfyTelisDecoder() *somfyDecoder { return &somfyDecoder{name: "Somfy Telis", minBits: 56} }
func newSomfyKeytisDecoder() *somfyDecoder {
	return &somfyDecoder{name: "Somfy Keytis", minBits: 80}
}

func (d *somfyDecoder) reset() {
	d.step = 0
	d.header = 0
	d.data = 0
	d.bits = 0
	d.pdc = 0
	d.pdcBits = 0
	d.man.reset()
}

func (d *somfyDecoder) feed(mark bool, dur int) (Frame, bool) {
	found := false
	switch d.step {
	case 0:
		if mark && within(dur, somfyTE*somfyHeaderTE, somfyDelta*somfyHeaderTE) {
			d.step = 1
			d.header++
		}
	case 1:
		if !mark && within(dur, somfyTE*somfyHeaderTE, somfyDelta*somfyHeaderTE) {
			d.step = 2
		} else {
			d.header = 0
			d.step = 0
		}
	case 2:
		if mark {
			if within(dur, somfyTE*somfyHeaderTE, somfyDelta*somfyHeaderTE) {
				d.step = 1
				d.header++
			} else if d.header > 1 && within(dur, somfyTE*somfySyncTE, somfyDelta*4) {
				d.step = 3
				d.data = 0
				d.bits = 0
				d.pdc = 0
				d.pdcBits = 0
				d.header = 0
				d.man.reset()
				d.man.advance(manLongHigh)
			}
		}
	case 3:
		var ev manchesterEvent
		valid := true
		if !mark {
			switch {
			case within(dur, somfyTE, somfyDelta):
				ev = manShortLow
			case within(dur, somfyTE*2, somfyDelta):
				ev = manLongLow
			case dur >= somfyTE*2+somfyDelta:
				// Inter-frame gap closes the packet.
				if d.bits == d.minBits || (d.name == "Somfy Keytis" && d.bits >= 56) {
					if d.name == "Somfy Telis" && d.bits == 56 {
						if f, ok := finishSomfy(d.name, d.data, d.pdc, d.bits, d.pdcBits); ok {
							d.found = true
							d.frame = f
							found = true
						}
					} else if d.name == "Somfy Keytis" && d.bits >= 56 {
						if f, ok := finishSomfy(d.name, d.data, d.pdc, 56,
							d.bits-56); ok {
							d.found = true
							d.frame = f
							found = true
						}
					}
				}
				d.data = 0
				d.bits = 0
				d.pdc = 0
				d.pdcBits = 0
				d.step = 0
				d.man.reset()
				d.man.advance(manLongHigh)
				return d.frame, found
			default:
				valid = false
			}
		} else {
			switch {
			case within(dur, somfyTE, somfyDelta):
				ev = manShortHigh
			case within(dur, somfyTE*2, somfyDelta):
				ev = manLongHigh
			default:
				valid = false
			}
		}
		if valid {
			if bit, ok := d.man.advance(ev); ok {
				if d.name == "Somfy Telis" || d.bits < 56 {
					addBit(&d.data, &d.bits, boolBit(bit))
				} else {
					addBit(&d.pdc, &d.pdcBits, boolBit(bit))
					d.bits++
				}
			}
		}
	}
	if d.found {
		d.found = false
		return d.frame, true
	}
	return Frame{}, false
}

func boolBit(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}

func finishSomfy(name string, data, pdc uint64, bits, pdcBits int) (Frame, bool) {
	if bits != 56 {
		return Frame{}, false
	}
	plain := data ^ (data >> 8)
	crc := somfyCRC(plain)
	if int((plain>>40)&0xF) != int(crc) {
		return Frame{}, false
	}
	f := Frame{
		Protocol: name,
		Bits:     56,
		Key:      data,
		Serial:   uint32(plain & 0xFFFFFF),
		Button:   uint8((plain >> 48) & 0xF),
		Counter:  uint32((plain >> 24) & 0xFFFF),
		CRC:      crc,
		PDC:      uint32(pdc),
	}
	if name == "Somfy Keytis" {
		f.Bits = 80
		f.Aux = pdc
		f.AuxBits = 24
		f.Note = "press duration counter"
		_ = pdcBits
	}
	return f, true
}

func somfyCRC(data uint64) uint32 {
	var crc uint32
	data &= 0xFFF0FFFFFFFFFF
	for i := 0; i < 56; i += 8 {
		crc ^= uint32(data>>i) ^ uint32(data>>(i+4))
	}
	return crc & 0xF
}

func analyzeSomfy(f *Frame) {
	data := f.Key
	plain := data ^ (data >> 8)
	f.Serial = uint32(plain & 0xFFFFFF)
	f.Button = uint8((plain >> 48) & 0xF)
	f.Counter = uint32((plain >> 24) & 0xFFFF)
	f.CRC = somfyCRC(plain)
	if f.Protocol == "Somfy Telis" && int((plain>>40)&0xF) != int(f.CRC) {
		f.Note = "CRC mismatch"
	}
}

func decodeSomfyTelis(raw []int32) (Frame, bool) {
	return runDecoder(newSomfyTelisDecoder(), raw)
}

func decodeSomfyKeytis(raw []int32) (Frame, bool) {
	return runDecoder(newSomfyKeytisDecoder(), raw)
}

type frameDecoder interface {
	reset()
	feed(mark bool, dur int) (Frame, bool)
}

func runDecoder(d frameDecoder, raw []int32) (Frame, bool) {
	d.reset()
	var last Frame
	ok := false
	for _, p := range pulses(raw) {
		if f, got := d.feed(p.mark, p.dur); got {
			last = f
			ok = true
		}
	}
	return last, ok
}

func encodeSomfyTelis(f Frame, advance bool) ([]int32, error) {
	if f.Bits != 56 && f.Bits != 0 {
		return nil, fmt.Errorf("somfy telis expects 56 bits")
	}
	if advance {
		f.Counter = (f.Counter + 1) & 0xFFFF
	}
	plain := uint64(f.Button&0xF)<<48 | uint64(f.Counter&0xFFFF)<<24 | uint64(f.Serial&0xFFFFFF)
	// Key nibble A is what every Somfy RTS remote sends.
	plain |= 0xA << 52
	crc := somfyCRC(plain)
	plain |= uint64(crc&0xF) << 44
	key := somfyEncode(plain)
	return somfyRaw(key, 56, 0, 0), nil
}

func encodeSomfyKeytis(f Frame, advance bool) ([]int32, error) {
	if f.Bits != 56 && f.Bits != 80 && f.Bits != 0 {
		return nil, fmt.Errorf("somfy keytis expects 56 or 80 bits")
	}
	if advance {
		f.Counter = (f.Counter + 1) & 0xFFFF
		f.PDC += 0x04000D
	}
	plain := uint64(f.Button&0xF)<<48 | uint64(f.Counter&0xFFFF)<<24 | uint64(f.Serial&0xFFFFFF)
	plain |= 0xA << 52
	crc := somfyCRC(plain)
	plain |= uint64(crc&0xF) << 44
	key := somfyEncode(plain)
	pdc := uint64(f.PDC)
	if f.Aux != 0 {
		pdc = f.Aux
	}
	return somfyRaw(key, 56, pdc, 24), nil
}

// somfyEncode is the inverse of plain = encoded ^ (encoded >> 8).
func somfyEncode(plain uint64) uint64 {
	b := uint64ToBytes(plain)
	for i := 1; i < len(b); i++ {
		b[i] ^= b[i-1]
	}
	return byteArrayToUint64(b)
}

func somfyRaw(data uint64, bits int, pdc uint64, pdcBits int) []int32 {
	raw := []int32{
		somfyTE * somfyHeaderTE, -somfyTE * somfyHeaderTE,
		somfyTE * somfyHeaderTE, -somfyTE * somfyHeaderTE,
		somfyTE * somfySyncTE,
	}
	var enc somfyManEncoder
	raw = append(raw, enc.encode(data, bits, somfyTE)...)
	if pdcBits > 0 {
		raw = append(raw, enc.encode(pdc, pdcBits, somfyTE)...)
	}
	raw = mergePulses(raw)
	// Keep the inter-frame gap separate: a trailing short low must remain a
	// half-bit so the final Manchester bit is clocked out before the gap.
	raw = append(raw, -somfyTE*8)
	return raw
}

// somfyManEncoder is the inverse of the Flipper Manchester state machine for
// Somfy RTS. The hardware sync leaves the decoder in Mid0.
type somfyManEncoder struct {
	mid1 bool
}

func (e *somfyManEncoder) encode(data uint64, bits, te int) []int32 {
	raw := make([]int32, 0, bits*2)
	for i := bits - 1; i >= 0; i-- {
		bit := bitRead(data, i) == 1
		if !e.mid1 {
			if bit {
				raw = append(raw, space(te*2))
				e.mid1 = true
			} else {
				raw = append(raw, space(te), mark(te))
			}
		} else {
			if bit {
				raw = append(raw, mark(te), space(te))
			} else {
				raw = append(raw, mark(te*2))
				e.mid1 = false
			}
		}
	}
	return raw
}

// mergePulses combines adjacent same-level durations produced by Manchester
// encoding into one mark or space, which is what the airwaves carry.
func mergePulses(raw []int32) []int32 {
	if len(raw) == 0 {
		return raw
	}
	out := make([]int32, 0, len(raw))
	for _, v := range raw {
		if len(out) > 0 && (out[len(out)-1] > 0) == (v > 0) {
			out[len(out)-1] += v
		} else {
			out = append(out, v)
		}
	}
	return out
}
