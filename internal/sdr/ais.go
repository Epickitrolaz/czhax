package sdr

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// AISDecoder decodes NMEA AIVDM/AIVDO sentences emitted by rtl_ais. It
// reassembles multi-fragment messages and caches static vessel data so a name
// learned from a type 5/24 message can be shown next to later position fixes.
type AISDecoder struct {
	frags map[string]*aisFragment
	names map[string]aisStatic
}

type aisFragment struct {
	total int
	parts []string
	fill  int
	at    time.Time
}

type aisStatic struct {
	name     string
	callsign string
}

func NewAISDecoder() *AISDecoder {
	return &AISDecoder{
		frags: make(map[string]*aisFragment),
		names: make(map[string]aisStatic),
	}
}

// DecodeNMEA validates and decodes one sentence. It returns false for
// checksum failures, non-AIS talkers and incomplete fragments.
func (d *AISDecoder) DecodeNMEA(line string) (DecodeEvent, bool) {
	body, ok := aisSentenceBody(line)
	if !ok {
		return DecodeEvent{}, false
	}
	fields := strings.Split(body, ",")
	if len(fields) < 7 {
		return DecodeEvent{}, false
	}
	talker := fields[0]
	if !strings.HasSuffix(strings.ToUpper(talker), "VDM") && !strings.HasSuffix(strings.ToUpper(talker), "VDO") {
		return DecodeEvent{}, false
	}
	total, err1 := strconv.Atoi(strings.TrimSpace(fields[1]))
	num, err2 := strconv.Atoi(strings.TrimSpace(fields[2]))
	if err1 != nil || err2 != nil || total < 1 || num < 1 || num > total {
		return DecodeEvent{}, false
	}
	fill, err := strconv.Atoi(strings.TrimSpace(fields[6]))
	if err != nil || fill < 0 || fill > 5 {
		return DecodeEvent{}, false
	}

	payload := fields[5]
	if total > 1 {
		key := talker + "|" + fields[3] + "|" + fields[4]
		frag := d.frags[key]
		if frag == nil || frag.total != total || len(frag.parts) != num-1 {
			frag = &aisFragment{total: total, parts: make([]string, total), at: time.Now()}
			d.frags[key] = frag
		}
		frag.parts[num-1] = payload
		frag.fill = fill
		frag.at = time.Now()
		for _, p := range frag.parts {
			if p == "" {
				return DecodeEvent{}, false
			}
		}
		payload = strings.Join(frag.parts, "")
		delete(d.frags, key)
	}

	bits, ok := aisPayloadBits(payload, fill)
	if !ok {
		return DecodeEvent{}, false
	}
	ev, ok := d.decodeBits(bits)
	if !ok {
		return DecodeEvent{}, false
	}
	ev.Time = time.Now()
	ev.Raw = strings.TrimSpace(line)
	return ev, true
}

// aisSentenceBody strips the leading bang/dollar and validates the NMEA
// checksum when one is present.
func aisSentenceBody(line string) (string, bool) {
	s := strings.TrimSpace(line)
	if s == "" {
		return "", false
	}
	if s[0] == '!' || s[0] == '$' {
		s = s[1:]
	}
	body := s
	if star := strings.LastIndexByte(s, '*'); star >= 0 {
		body = s[:star]
		if star+3 > len(s) {
			return "", false
		}
		sum := byte(0)
		for i := 0; i < len(body); i++ {
			sum ^= body[i]
		}
		want, err := strconv.ParseUint(strings.TrimSpace(s[star+1:star+3]), 16, 8)
		if err != nil || byte(want) != sum {
			return "", false
		}
	}
	return body, true
}

func aisPayloadBits(payload string, fill int) ([]byte, bool) {
	var bits []byte
	for i := 0; i < len(payload); i++ {
		c := payload[i]
		if c < 48 || c > 119 {
			return nil, false
		}
		v := int(c) - 48
		if v > 40 {
			v -= 8
		}
		if v < 0 || v > 63 {
			return nil, false
		}
		for b := 5; b >= 0; b-- {
			bits = append(bits, byte((v>>uint(b))&1))
		}
	}
	if fill > 0 {
		if fill > len(bits) {
			return nil, false
		}
		bits = bits[:len(bits)-fill]
	}
	return bits, true
}

func aisGet(bits []byte, start, n int) uint64 {
	var v uint64
	for i := 0; i < n; i++ {
		idx := start + i
		if idx >= len(bits) {
			return v
		}
		v = v<<1 | uint64(bits[idx])
	}
	return v
}

func aisSigned(bits []byte, start, n int) int64 {
	v := int64(aisGet(bits, start, n))
	if v&(1<<uint(n-1)) != 0 {
		return v - (1 << uint(n))
	}
	return v
}

func aisString(bits []byte, start, chars int) string {
	var b strings.Builder
	for i := 0; i < chars; i++ {
		v := int(aisGet(bits, start+i*6, 6))
		c := v
		if c < 32 {
			c += 64
		}
		if c == '@' {
			c = ' '
		}
		if c < 32 || c > 126 {
			continue
		}
		b.WriteByte(byte(c))
	}
	return strings.TrimSpace(b.String())
}

func aisMMSI(bits []byte) string {
	return fmt.Sprintf("%09d", aisGet(bits, 8, 30))
}

func (d *AISDecoder) decodeBits(bits []byte) (DecodeEvent, bool) {
	if len(bits) < 38 {
		return DecodeEvent{}, false
	}
	typ := int(aisGet(bits, 0, 6))
	ev := DecodeEvent{Mode: DecodeAIS, Source: aisMMSI(bits)}
	switch typ {
	case 1, 2, 3:
		ev.Info = aisNavStatus(int(aisGet(bits, 38, 4)))
		d.aisPosition(&ev, bits, 50, 61, 89, 116, 128)
	case 4, 11:
		ev.Info = "base station"
		ev.Lat = float64(aisSigned(bits, 89, 27)) / 600000
		ev.Lon = float64(aisSigned(bits, 61, 28)) / 600000
		ev.HasPos = validAISPos(ev.Lat, ev.Lon)
		if ev.HasPos {
			d.applyStatic(&ev)
		}
	case 18:
		ev.Info = "class B"
		d.aisPosition(&ev, bits, 46, 57, 85, 112, 124)
	case 19:
		ev.Info = "class B ext"
		d.aisPosition(&ev, bits, 46, 57, 85, 112, 124)
		if name := aisString(bits, 143, 20); name != "" {
			ev.Name = name
		}
	case 5, 24:
		out := d.decodeStatic(typ, bits, ev)
		if out.Source == "" {
			return DecodeEvent{}, false
		}
		return out, true
	default:
		return DecodeEvent{}, false
	}
	d.applyStatic(&ev)
	if !ev.HasPos && ev.Name == "" {
		return DecodeEvent{}, false
	}
	return ev, true
}

func (d *AISDecoder) aisPosition(ev *DecodeEvent, bits []byte, sog, lon, lat, cog, hdg int) {
	rawSOG := aisGet(bits, sog, 10)
	if rawSOG != 1023 {
		ev.SpeedKt = float64(rawSOG) / 10
	}
	ev.Lon = float64(aisSigned(bits, lon, 28)) / 600000
	ev.Lat = float64(aisSigned(bits, lat, 27)) / 600000
	ev.HasPos = validAISPos(ev.Lat, ev.Lon)
	rawCOG := aisGet(bits, cog, 12)
	if rawCOG != 3600 {
		ev.TrackDeg = float64(rawCOG) / 10
	}
}

func validAISPos(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 && !(lat == 91 || lon == 181)
}

func (d *AISDecoder) decodeStatic(typ int, bits []byte, ev DecodeEvent) DecodeEvent {
	st := aisStatic{}
	switch typ {
	case 5:
		if len(bits) < 232 {
			return DecodeEvent{}
		}
		st.callsign = aisString(bits, 70, 7)
		st.name = aisString(bits, 112, 20)
		if dest := aisString(bits, 302, 20); dest != "" {
			ev.Info = "to " + dest
		}
	case 24:
		if len(bits) < 40 {
			return DecodeEvent{}
		}
		part := aisGet(bits, 38, 2)
		if part == 0 {
			st.name = aisString(bits, 40, 20)
		} else {
			st.callsign = aisString(bits, 90, 7)
		}
	}
	if st.name == "" && st.callsign == "" {
		return DecodeEvent{}
	}
	if prev := d.names[ev.Source]; prev.name != "" && st.name == "" {
		st.name = prev.name
	}
	d.names[ev.Source] = st
	ev.Name, ev.Callsign = st.name, st.callsign
	d.applyStatic(&ev)
	return ev
}

func (d *AISDecoder) applyStatic(ev *DecodeEvent) {
	st, ok := d.names[ev.Source]
	if !ok {
		return
	}
	if ev.Name == "" {
		ev.Name = st.name
	}
	if ev.Callsign == "" {
		ev.Callsign = st.callsign
	}
}

func aisNavStatus(v int) string {
	names := []string{
		"under way (engine)", "at anchor", "not under command", "restricted manoeuvre",
		"constrained by draft", "moored", "aground", "fishing", "under way (sail)",
		"reserved", "reserved", "towing astern", "pushing ahead", "reserved", "AIS-SART", "undefined",
	}
	if v >= 0 && v < len(names) {
		return names[v]
	}
	return "undefined"
}
