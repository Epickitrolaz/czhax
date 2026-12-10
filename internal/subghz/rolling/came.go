package rolling

// CAME Atomo. 62-bit Manchester frame with an inverted Manchester payload.
// The payload is masked with a rotating 32-entry manufacturer rainbow table,
// so CZHax decodes the parcel counter and replays the frame; it does not ship
// the table.

const (
	cameAtomoTE     = 600
	cameAtomoLongTE = 1200
	cameAtomoDelta  = 250
	cameAtomoBits   = 62
)

func decodeCameAtomo(raw []int32) (Frame, bool) {
	p := pulses(raw)
	for i := 0; i < len(p); i++ {
		if p[i].mark || !within(p[i].dur, cameAtomoLongTE*60, cameAtomoDelta*40) {
			continue
		}
		data, bits, ok := decodeManchesterBits(p[i+1:], cameAtomoTE, cameAtomoLongTE,
			cameAtomoDelta, []manchesterEvent{manReset}, true, cameAtomoBits)
		if !ok || (bits != cameAtomoBits && bits != cameAtomoBits-1) {
			continue
		}
		// Real captures carry 61 Manchester bits plus the decoder's phantom
		// start bit, i.e. a 62-bit key with a zero MSB.
		f := Frame{Protocol: "CAME Atomo", Bits: cameAtomoBits, Key: data}
		analyzeCame(&f)
		return f, true
	}
	return Frame{}, false
}

func analyzeCame(f *Frame) {
	parcel := uint16(f.Key >> 48)
	parcel ^= 0x185F
	index := (uint8(parcel>>4) + 1) % 32
	f.Note = "rainbow-table payload (replay only)"
	if index != 0 {
		f.Counter = uint32(parcel >> 4)
	}
}

func encodeCame(f Frame) ([]int32, error) {
	raw := []int32{mark(cameAtomoTE), space(cameAtomoLongTE * 60)}
	// The decoder inverts every Manchester bit.
	inverted := (^f.Key) & (1<<cameAtomoBits - 1)
	raw = append(raw, manchesterCanonical(inverted, cameAtomoBits, cameAtomoTE)...)
	raw = append(raw, space(cameAtomoLongTE*3))
	return raw, nil
}
