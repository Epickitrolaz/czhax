package sdr

import (
	"math"
	"strings"
)

// AFSK APRS decoding: 1200 baud Bell 202 (1200/2200 Hz) inside an FM channel,
// framed with HDLC and AX.25 UI frames. rtl_fm supplies discriminator audio at
// 22.05 kHz; the demodulator below correlates both tones over one bit, then a
// sample-clock PLL picks the middle of each bit.

const (
	aprsMarkHz  = 1200.0
	aprsSpaceHz = 2200.0
	aprsBaud    = 1200.0
)

// AX25Frame is the subset of an AX.25 UI frame needed to display APRS traffic.
type AX25Frame struct {
	Dest   string
	Source string
	Path   []string
	Info   []byte
}

// X25FCS computes the CRC-16/X.25 frame check sequence.
func X25FCS(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b)
		for i := 0; i < 8; i++ {
			if crc&1 != 0 {
				crc = (crc >> 1) ^ 0x8408
			} else {
				crc >>= 1
			}
		}
	}
	return ^crc
}

func encodeAX25Address(call string, ssid int, last bool) []byte {
	out := make([]byte, 7)
	call = strings.ToUpper(call)
	for i := 0; i < 6; i++ {
		c := byte(' ')
		if i < len(call) {
			c = call[i]
		}
		out[i] = c << 1
	}
	b := byte(0x60) | byte(ssid&0x0F)<<1
	if last {
		b |= 0x01
	}
	out[6] = b
	return out
}

// BuildAX25Frame assembles a UI frame (control 0x03, PID 0xF0) and appends its
// FCS. It is exported for tests and for any on-device packet tooling.
func BuildAX25Frame(dest string, destSSID int, src string, srcSSID int, path []string, info []byte) []byte {
	var out []byte
	out = append(out, encodeAX25Address(dest, destSSID, false)...)
	out = append(out, encodeAX25Address(src, srcSSID, len(path) == 0)...)
	for i, p := range path {
		call, ssid := splitSSID(p)
		out = append(out, encodeAX25Address(call, ssid, i == len(path)-1)...)
	}
	out = append(out, 0x03, 0xF0)
	out = append(out, info...)
	fcs := X25FCS(out)
	out = append(out, byte(fcs&0xFF), byte(fcs>>8))
	return out
}

func splitSSID(s string) (string, int) {
	if i := strings.LastIndexByte(s, '-'); i > 0 {
		ssid := 0
		for _, r := range s[i+1:] {
			if r < '0' || r > '9' {
				return s[:i], 0
			}
			ssid = ssid*10 + int(r-'0')
		}
		return s[:i], ssid
	}
	return s, 0
}

// ParseAX25 validates the FCS and address fields of one HDLC frame.
func ParseAX25(data []byte) (AX25Frame, bool) {
	if len(data) < 17 {
		return AX25Frame{}, false
	}
	// X25FCS complements its result, so a valid frame (data + FCS) yields
	// 0x0F47, the complement of the canonical 0xF0B8 residue.
	if X25FCS(data) != 0x0F47 {
		return AX25Frame{}, false
	}
	payload := data[:len(data)-2]
	var addrs []string
	pos := 0
	for {
		if pos+7 > len(payload) {
			return AX25Frame{}, false
		}
		addr, last := decodeAX25Address(payload[pos : pos+7])
		addrs = append(addrs, addr)
		pos += 7
		if last {
			break
		}
		if len(addrs) > 10 {
			return AX25Frame{}, false
		}
	}
	if len(addrs) < 2 || pos+2 > len(payload) {
		return AX25Frame{}, false
	}
	control := payload[pos]
	pos++
	if control&0x01 == 0 {
		return AX25Frame{}, false // I frame: APRS uses UI only
	}
	if control&0x03 != 0x03 {
		return AX25Frame{}, false // not UI
	}
	if pos < len(payload) {
		pos++ // PID
	}
	f := AX25Frame{
		Dest:   addrs[0],
		Source: addrs[1],
		Path:   addrs[2:],
	}
	if pos <= len(payload) {
		f.Info = append([]byte(nil), payload[pos:]...)
	}
	return f, true
}

func decodeAX25Address(b []byte) (string, bool) {
	var sb strings.Builder
	for i := 0; i < 6; i++ {
		c := b[i] >> 1
		if c != ' ' {
			sb.WriteByte(c)
		}
	}
	ssid := int(b[6]>>1) & 0x0F
	out := strings.TrimRight(sb.String(), " ")
	if !validAX25Call(out) {
		return "", false
	}
	if ssid > 0 {
		out += "-" + itoa(ssid)
	}
	return out, b[6]&0x01 != 0
}

func validAX25Call(s string) bool {
	if s == "" || len(s) > 6 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') && c != '-' {
			return false
		}
	}
	return true
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [4]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// AFSKDemodulator converts discriminator audio into validated AX.25 frames.
// It keeps all filter, clock and HDLC state, so audio can be fed in arbitrary
// chunks from the rtl_fm process.
type AFSKDemodulator struct {
	fs        float64
	samplesPB float64
	ring      []float64
	ringPos   int
	winLen    int
	cosMark   []float64
	sinMark   []float64
	cosSpace  []float64
	sinSpace  []float64

	prevTone  int8
	bitPhase  float64
	havePhase bool

	nrziLast int8
	haveLast bool

	last8   byte
	inFrame bool
	bits    []byte
	ones    int
	emit    func(AX25Frame)
}

// NewAFSKDemodulator builds a demodulator for the given sample rate.
func NewAFSKDemodulator(sampleRate int) *AFSKDemodulator {
	if sampleRate < 8000 {
		sampleRate = 22050
	}
	d := &AFSKDemodulator{
		fs:        float64(sampleRate),
		samplesPB: float64(sampleRate) / aprsBaud,
	}
	d.winLen = int(math.Round(d.samplesPB))
	if d.winLen < 4 {
		d.winLen = 4
	}
	d.ring = make([]float64, d.winLen)
	d.cosMark = make([]float64, d.winLen)
	d.sinMark = make([]float64, d.winLen)
	d.cosSpace = make([]float64, d.winLen)
	d.sinSpace = make([]float64, d.winLen)
	for k := 0; k < d.winLen; k++ {
		t := 2 * math.Pi * float64(k) / d.fs
		d.cosMark[k] = math.Cos(aprsMarkHz * t)
		d.sinMark[k] = math.Sin(aprsMarkHz * t)
		d.cosSpace[k] = math.Cos(aprsSpaceHz * t)
		d.sinSpace[k] = math.Sin(aprsSpaceHz * t)
	}
	d.bitPhase = d.samplesPB / 2
	return d
}

// Feed processes mono s16le samples. Decoded frames are passed to emit.
func (d *AFSKDemodulator) Feed(samples []int16, emit func(AX25Frame)) {
	if emit != nil {
		d.emit = emit
	}
	for _, s := range samples {
		d.sample(float64(s) / 32768.0)
	}
}

// SetEmitter replaces the frame callback without feeding samples.
func (d *AFSKDemodulator) SetEmitter(emit func(AX25Frame)) { d.emit = emit }

func (d *AFSKDemodulator) sample(x float64) {
	d.ring[d.ringPos] = x
	d.ringPos = (d.ringPos + 1) % d.winLen

	var mI, mQ, sI, sQ float64
	for k := 0; k < d.winLen; k++ {
		idx := (d.ringPos + k) % d.winLen
		v := d.ring[idx]
		mI += v * d.cosMark[k]
		mQ += v * d.sinMark[k]
		sI += v * d.cosSpace[k]
		sQ += v * d.sinSpace[k]
	}
	tone := int8(1)
	if sI*sI+sQ*sQ > mI*mI+mQ*mQ {
		tone = -1
	}

	if d.havePhase && tone != d.prevTone {
		d.bitPhase = d.samplesPB / 2
	}
	d.havePhase = true
	d.prevTone = tone

	d.bitPhase--
	if d.bitPhase > 0 {
		return
	}
	d.bitPhase += d.samplesPB
	d.bit(tone > 0)
}

// bit consumes a tone decision. AX.25 NRZI maps a transition to 0 and no
// transition to 1.
func (d *AFSKDemodulator) bit(mark bool) {
	level := int8(0)
	if mark {
		level = 1
	}
	var bit byte
	if d.haveLast && level == d.nrziLast {
		bit = 1
	}
	d.nrziLast, d.haveLast = level, true
	d.hdlcBit(bit)
}

func (d *AFSKDemodulator) hdlcBit(bit byte) {
	d.last8 = (d.last8 >> 1) | (bit << 7)
	if d.last8 == 0x7E {
		if d.inFrame && len(d.bits) >= 8 {
			d.frameDone()
		}
		d.inFrame = true
		d.bits = d.bits[:0]
		d.ones = 0
		return
	}
	if !d.inFrame {
		return
	}
	if bit == 1 {
		d.ones++
		if d.ones > 5 {
			// Abort: too many ones without the stuffed zero.
			return
		}
	} else {
		if d.ones == 5 {
			// Stuffed zero: it carries no payload bit.
			d.ones = 0
			return
		}
		d.ones = 0
	}
	d.bits = append(d.bits, bit)
}

func (d *AFSKDemodulator) frameDone() {
	n := len(d.bits) / 8
	if n < 17 {
		return
	}
	frame := make([]byte, n)
	for i := 0; i < n; i++ {
		var b byte
		for j := 0; j < 8; j++ {
			if d.bits[i*8+j] != 0 {
				b |= 1 << uint(j)
			}
		}
		frame[i] = b
	}
	if f, ok := ParseAX25(frame); ok && d.emit != nil {
		d.emit(f)
	}
}

// APRSDecoder turns AX.25 frames into DecodeEvent values.
type APRSDecoder struct{}

// Decode parses the APRS info field into a position and a short comment.
func (APRSDecoder) Decode(f AX25Frame) (DecodeEvent, bool) {
	info := string(f.Info)
	if strings.TrimSpace(info) == "" {
		return DecodeEvent{}, false
	}
	ev := DecodeEvent{
		Mode:     DecodeAPRS,
		Source:   f.Source,
		Callsign: f.Source,
		Raw:      info,
	}
	if lat, lon, comment, ok := ParseAPRSPosition(info); ok {
		ev.Lat, ev.Lon, ev.HasPos = lat, lon, true
		ev.Info = comment
	} else {
		ev.Info = strings.TrimSpace(info)
	}
	if len(f.Path) > 0 {
		ev.Info = strings.TrimSpace(ev.Info + " via " + strings.Join(f.Path, ","))
	}
	return ev, true
}

// ParseAPRSPosition understands the uncompressed and compressed APRS position
// formats. It returns the embedded comment as well.
func ParseAPRSPosition(info string) (float64, float64, string, bool) {
	if info == "" {
		return 0, 0, "", false
	}
	start := 0
	switch info[0] {
	case '!', '=':
		start = 1
	case '/', '@':
		if len(info) < 8 {
			return 0, 0, "", false
		}
		start = 8 // 7-char timestamp + type char
	default:
		// Mic-E and other formats are shown as raw text.
		return 0, 0, "", false
	}
	if start >= len(info) {
		return 0, 0, "", false
	}
	body := info[start:]
	if len(body) >= 13 && (body[0] >= '0' && body[0] <= '9') {
		lat, okLat := parseAPRSLat(body[:8])
		if !okLat || len(body) < 19 {
			return 0, 0, "", false
		}
		lon, okLon := parseAPRSLon(body[9:18])
		if !okLon {
			return 0, 0, "", false
		}
		comment := strings.TrimSpace(body[19:])
		return lat, lon, comment, true
	}
	if len(body) >= 13 {
		if lat, lon, ok := parseAPRSCompressed(body); ok {
			return lat, lon, strings.TrimSpace(body[12:]), true
		}
	}
	return 0, 0, "", false
}

func parseAPRSLat(s string) (float64, bool) {
	if len(s) < 8 {
		return 0, false
	}
	deg := int(s[0]-'0')*10 + int(s[1]-'0')
	min := int(s[2]-'0')*10 + int(s[3]-'0')
	frac := 0.0
	if s[5] >= '0' && s[5] <= '9' {
		frac = float64(int(s[5]-'0')*10+int(s[6]-'0')) / 100
	}
	if deg > 90 || min > 59 {
		return 0, false
	}
	v := float64(deg) + (float64(min)+frac)/60
	if s[7] == 'S' {
		v = -v
	} else if s[7] != 'N' {
		return 0, false
	}
	return v, true
}

func parseAPRSLon(s string) (float64, bool) {
	if len(s) < 9 {
		return 0, false
	}
	deg := int(s[0]-'0')*100 + int(s[1]-'0')*10 + int(s[2]-'0')
	min := int(s[3]-'0')*10 + int(s[4]-'0')
	frac := 0.0
	if s[6] >= '0' && s[6] <= '9' {
		frac = float64(int(s[6]-'0')*10+int(s[7]-'0')) / 100
	}
	if deg > 180 || min > 59 {
		return 0, false
	}
	v := float64(deg) + (float64(min)+frac)/60
	if s[8] == 'W' {
		v = -v
	} else if s[8] != 'E' {
		return 0, false
	}
	return v, true
}

// parseAPRSCompressed decodes the base-91 compressed position form:
// table char, lat(4), lon(4), symbol, cs, T.
func parseAPRSCompressed(body string) (float64, float64, bool) {
	if len(body) < 13 {
		return 0, 0, false
	}
	table := body[0]
	if table < 'A' || (table > 'Z' && table != 'a' && table != 'j' && table != 'L') {
		if table != '/' && table != '\\' {
			return 0, 0, false
		}
	}
	var y, x int
	for i := 1; i <= 4; i++ {
		c := int(body[i]) - 33
		if c < 0 || c > 90 {
			return 0, 0, false
		}
		y = y*91 + c
	}
	for i := 5; i <= 8; i++ {
		c := int(body[i]) - 33
		if c < 0 || c > 90 {
			return 0, 0, false
		}
		x = x*91 + c
	}
	lat := 90 - float64(y)/380926
	lon := -180 + float64(x)/190463
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return 0, 0, false
	}
	return lat, lon, true
}
