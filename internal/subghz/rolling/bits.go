package rolling

// Shared bit/timing helpers. The decoders below are direct ports of the
// Flipper Zero Sub-GHz protocol state machines, so they use the same
// DURATION_DIFF tolerance rule and the same MSB-first bit accumulator.

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func diff(a, b int) int {
	return absInt(a - b)
}

// within reports |a-b| < delta.
func within(a, b, delta int) bool {
	return diff(a, b) < delta
}

func addBit(data *uint64, count *int, bit uint64) {
	if *count >= 64 {
		return
	}
	*data = *data<<1 | (bit & 1)
	*count++
}

func bitRead(data uint64, n int) uint64 {
	return data >> uint(n) & 1
}

func reverseKey(key uint64, bits int) uint64 {
	var out uint64
	for i := 0; i < bits; i++ {
		out = out<<1 | bitRead(key, i)
	}
	return out
}

func byteArrayToUint64(b []byte) uint64 {
	var out uint64
	for _, v := range b {
		out = out<<8 | uint64(v)
	}
	return out
}

func uint64ToBytes(v uint64) []byte {
	out := make([]byte, 8)
	for i := 0; i < 8; i++ {
		out[7-i] = byte(v >> (i * 8))
	}
	return out
}

// pulseList converts signed microsecond timings to level/duration pairs.
// Positive values are carrier-on (mark), negative values carrier-off (space).
type pulse struct {
	mark bool
	dur  int
}

func pulses(raw []int32) []pulse {
	out := make([]pulse, 0, len(raw))
	for _, v := range raw {
		if v == 0 {
			continue
		}
		out = append(out, pulse{mark: v > 0, dur: absInt(int(v))})
	}
	return out
}

// crc8Flipper implements the byte-wise CRC-8 used by Flipper's math block.
func crc8Flipper(message []byte, polynomial, init byte) byte {
	remainder := init
	for _, b := range message {
		remainder ^= b
		for i := 0; i < 8; i++ {
			if remainder&0x80 != 0 {
				remainder = remainder<<1 ^ polynomial
			} else {
				remainder <<= 1
			}
		}
	}
	return remainder
}

// --- Manchester decoder -----------------------------------------------------

type manchesterState uint8

const (
	manStateStart1 manchesterState = iota
	manStateMid1
	manStateMid0
	manStateStart0
)

type manchesterEvent uint8

const (
	manShortLow manchesterEvent = iota * 2
	manShortHigh
	manLongLow
	manLongHigh
	manReset
)

var manTransitions = [4]uint8{0b00000001, 0b10010001, 0b10011011, 0b11111011}

const manResetState = manStateMid1

type manchester struct {
	state manchesterState
}

func (m *manchester) reset() {
	m.state = manResetState
}

func (m *manchester) advance(event manchesterEvent) (bool, bool) {
	if event == manReset {
		m.state = manResetState
		return false, false
	}
	newState := manchesterState(manTransitions[m.state] >> event & 0x3)
	if newState == m.state {
		newState = manResetState
		return false, false
	}
	var data, ok bool
	switch newState {
	case manStateMid0:
		data, ok = false, true
	case manStateMid1:
		data, ok = true, true
	}
	m.state = newState
	return data, ok
}
