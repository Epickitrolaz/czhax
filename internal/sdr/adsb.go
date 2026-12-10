package sdr

import (
	"encoding/hex"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DecodeMode selects which SDR decoder feeds the Decoder tab.
type DecodeMode int

const (
	DecodeADSB DecodeMode = iota
	DecodeAIS
	DecodeAPRS
	decodeModeCount
)

func (m DecodeMode) String() string {
	switch m {
	case DecodeAIS:
		return "AIS"
	case DecodeAPRS:
		return "APRS"
	default:
		return "ADS-B"
	}
}

// CycleDecodeMode steps through the available decoders.
func CycleDecodeMode(cur DecodeMode, delta int) DecodeMode {
	return DecodeMode((int(cur) + delta + int(decodeModeCount)) % int(decodeModeCount))
}

// DecodeFreqLabel is the short tuning label for the decoder setup form.
func DecodeFreqLabel(m DecodeMode) string {
	switch m {
	case DecodeAIS:
		return "161.975/162.025 MHz"
	case DecodeAPRS:
		return "144.800 MHz"
	default:
		return "1090 MHz"
	}
}

// DecodeFreqHz is the default centre frequency for a decoder.
func DecodeFreqHz(m DecodeMode) int64 {
	switch m {
	case DecodeAIS:
		return 161_975_000
	case DecodeAPRS:
		return 144_800_000
	default:
		return 1_090_000_000
	}
}

// DecodeBandwidth returns the RF bandwidth the demodulator needs.
func DecodeBandwidth(m DecodeMode) int {
	switch m {
	case DecodeAIS:
		return 50_000
	case DecodeAPRS:
		return 12_500
	default:
		return 2_000_000
	}
}

// DecodeEvent is one decoded message from any of the SDR decoders. Only the
// fields relevant to the active mode are populated; callers treat a zero value
// as unknown.
type DecodeEvent struct {
	Mode     DecodeMode
	Time     time.Time
	Source   string // ICAO hex, MMSI, or APRS source callsign
	Callsign string
	Name     string
	Lat      float64
	Lon      float64
	HasPos   bool
	AltFt    int
	SpeedKt  float64
	TrackDeg float64
	VertRate int
	Info     string
	Raw      string
}

// Key groups repeated messages from the same transmitter so the UI can update
// a row instead of growing without bound.
func (e DecodeEvent) Key() string {
	if e.Mode == DecodeAPRS {
		return "aprs:" + e.Source
	}
	return strings.ToLower(e.Mode.String()) + ":" + strings.ToLower(strings.TrimSpace(e.Source))
}

// Title returns the most useful short identifier for the row.
func (e DecodeEvent) Title() string {
	switch {
	case e.Callsign != "" && e.Source != "" && !strings.EqualFold(e.Callsign, e.Source):
		return e.Callsign + " " + e.Source
	case e.Source != "":
		return e.Source
	case e.Name != "":
		return e.Name
	default:
		return "?"
	}
}

// Detail returns a compact "one fact" line for the event list.
func (e DecodeEvent) Detail() string {
	var parts []string
	if e.HasPos {
		parts = append(parts, FormatCoord(e.Lat, e.Lon))
	}
	if e.AltFt != 0 {
		parts = append(parts, FormatFeet(e.AltFt))
	}
	if e.SpeedKt > 0 {
		parts = append(parts, FormatKnots(e.SpeedKt))
	}
	if e.Info != "" {
		parts = append(parts, e.Info)
	}
	if len(parts) == 0 {
		return "no fix"
	}
	return strings.Join(parts, " · ")
}

// FormatCoord renders a compact lat/lon pair (2 decimals ≈ 1 km).
func FormatCoord(lat, lon float64) string {
	return FormatLat(lat) + " " + FormatLon(lon)
}

func FormatLat(lat float64) string {
	hemi := "N"
	if lat < 0 {
		hemi = "S"
		lat = -lat
	}
	return trimFixed(lat, 3) + hemi
}

func FormatLon(lon float64) string {
	hemi := "E"
	if lon < 0 {
		hemi = "W"
		lon = -lon
	}
	return trimFixed(lon, 3) + hemi
}

func trimFixed(v float64, prec int) string {
	s := strconv.FormatFloat(v, 'f', prec, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "" || s == "-" {
		return "0"
	}
	return s
}

// FormatFeet renders an altitude with a flight-level hint above the
// transition altitude.
func FormatFeet(ft int) string {
	if ft >= 18000 {
		return strconv.Itoa(ft) + " ft FL" + strconv.Itoa(ft/100)
	}
	return strconv.Itoa(ft) + " ft"
}

// FormatKnots renders a speed in knots.
func FormatKnots(kn float64) string {
	return trimFixed(kn, 0) + " kt"
}

// ParseADSBHex parses the hex form emitted by rtl_adsb ("*8D...;").
func ParseADSBHex(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "*")
	s = strings.TrimSuffix(s, ";")
	s = strings.ReplaceAll(s, " ", "")
	if len(s)%2 != 0 {
		return nil, errors.New("odd hex length")
	}
	msg, err := hex.DecodeString(s)
	if err != nil {
		return nil, err
	}
	if len(msg) != 14 {
		return nil, errors.New("not a 112-bit Mode S frame")
	}
	return msg, nil
}

// ModeSCRC returns the 24-bit Mode S parity remainder. A valid DF17/DF18
// frame has a zero remainder.
func ModeSCRC(msg []byte) uint32 {
	var rem uint32
	for _, b := range msg {
		rem ^= uint32(b) << 16
		for i := 0; i < 8; i++ {
			if rem&0x800000 != 0 {
				rem = (rem << 1) ^ 0xFFF409
			} else {
				rem <<= 1
			}
			rem &= 0xFFFFFF
		}
	}
	return rem
}

func bitsAt(msg []byte, start, n int) uint32 {
	var v uint32
	for i := 0; i < n; i++ {
		idx := start + i
		bit := (msg[idx/8] >> (7 - uint(idx%8))) & 1
		v = v<<1 | uint32(bit)
	}
	return v
}

func signedBits(msg []byte, start, n int) int32 {
	v := bitsAt(msg, start, n)
	if v&(1<<uint(n-1)) != 0 {
		return int32(v) - int32(1<<uint(n))
	}
	return int32(v)
}

const adsbChars = "#ABCDEFGHIJKLMNOPQRSTUVWXYZ#####_###############0123456789######"

func adsbChar(v uint32) byte {
	if int(v) >= len(adsbChars) {
		return ' '
	}
	c := adsbChars[v]
	if c == '#' || c == '_' {
		return ' '
	}
	return c
}

type cprFrame struct {
	lat    uint32
	lon    uint32
	at     time.Time
	hasFix bool
}

// ADSBDecoder turns validated Mode S frames into DecodeEvent values. It keeps
// an even/odd CPR cache per aircraft so positions can be recovered globally.
type ADSBDecoder struct {
	mu  sync.Mutex
	cpr map[string][2]cprFrame
}

// NewADSBDecoder returns an empty decoder cache.
func NewADSBDecoder() *ADSBDecoder {
	return &ADSBDecoder{cpr: make(map[string][2]cprFrame)}
}

// Decode parses one Mode S frame. The second result is false for frames that
// are not ADS-B extended squitters or that carry no useful field.
func (d *ADSBDecoder) Decode(msg []byte) (DecodeEvent, bool) {
	if len(msg) != 14 || ModeSCRC(msg) != 0 {
		return DecodeEvent{}, false
	}
	df := msg[0] >> 3
	if df != 17 && df != 18 {
		return DecodeEvent{}, false
	}
	icao := strings.ToUpper(hex.EncodeToString(msg[1:4]))
	ev := DecodeEvent{
		Mode:   DecodeADSB,
		Time:   time.Now(),
		Source: icao,
		Raw:    strings.ToUpper(hex.EncodeToString(msg)),
	}
	tc := bitsAt(msg, 32, 5)
	switch {
	case tc >= 1 && tc <= 4:
		ev.Callsign = strings.TrimSpace(adsbIdent(msg))
		if ev.Callsign == "" {
			return DecodeEvent{}, false
		}
		ev.Info = "ident"
	case tc >= 9 && tc <= 18, tc >= 20 && tc <= 22:
		alt := decodeAC12(bitsAt(msg, 40, 12))
		odd := bitsAt(msg, 53, 1)
		latCPR := bitsAt(msg, 54, 17)
		lonCPR := bitsAt(msg, 71, 17)
		if alt != 0 {
			ev.AltFt = alt
		}
		if lat, lon, ok := d.cprPosition(icao, odd == 1, latCPR, lonCPR, ev.Time); ok {
			ev.Lat, ev.Lon, ev.HasPos = lat, lon, true
		}
		if ev.AltFt == 0 && !ev.HasPos {
			return DecodeEvent{}, false
		}
	case tc == 19:
		if ev.SpeedKt, ev.TrackDeg, ev.VertRate, ev.Info = adsbVelocity(msg); ev.SpeedKt == 0 {
			return DecodeEvent{}, false
		}
	case tc == 28:
		ev.Info = "aircraft status"
	default:
		return DecodeEvent{}, false
	}
	return ev, true
}

func adsbIdent(msg []byte) string {
	var b strings.Builder
	for i := 0; i < 8; i++ {
		v := bitsAt(msg, 40+i*6, 6)
		b.WriteByte(adsbChar(v))
	}
	return b.String()
}

// decodeAC12 expands the 12-bit ADS-B altitude field (25 ft steps when the Q
// bit is set). Gillham-coded values return 0.
func decodeAC12(ac uint32) int {
	if ac == 0 {
		return 0
	}
	if ac&0x10 == 0 {
		return 0
	}
	n := ((ac & 0x0FE0) >> 1) | (ac & 0x000F)
	return int(n)*25 - 1000
}

func adsbVelocity(msg []byte) (speed, track float64, vertRate int, info string) {
	subtype := bitsAt(msg, 37, 3)
	switch subtype {
	case 1, 2:
		ew := int32(bitsAt(msg, 46, 10))
		ns := int32(bitsAt(msg, 57, 10))
		if bitsAt(msg, 45, 1) == 1 {
			ew = -ew
		}
		if bitsAt(msg, 56, 1) == 1 {
			ns = -ns
		}
		vx, vy := float64(ew)-1, float64(ns)-1
		speed = math.Hypot(vx, vy)
		if speed > 0 {
			track = math.Mod(math.Atan2(vx, vy)*180/math.Pi+360, 360)
		}
		info = "ground"
	case 3, 4:
		heading := float64(bitsAt(msg, 46, 7)) * 360 / 128
		airspeed := int(bitsAt(msg, 54, 10)) - 1
		speed = float64(airspeed)
		track = heading
		info = "airspeed"
	default:
		return 0, 0, 0, ""
	}
	if bitsAt(msg, 68, 1) == 1 { // subtype 1/2 vertical-rate sign
		vertRate = -int(bitsAt(msg, 69, 9))
	} else {
		vertRate = int(bitsAt(msg, 69, 9))
	}
	if subtype == 3 || subtype == 4 {
		if bitsAt(msg, 65, 1) == 1 {
			vertRate = -int(bitsAt(msg, 66, 9))
		} else {
			vertRate = int(bitsAt(msg, 66, 9))
		}
	}
	if vertRate != 0 {
		sign := 1
		if vertRate < 0 {
			sign = -1
			vertRate = -vertRate
		}
		vertRate = sign * (vertRate - 1) * 64
	}
	if info == "airspeed" {
		info = "heading"
	}
	return speed, track, vertRate, info
}

func (d *ADSBDecoder) cprPosition(icao string, odd bool, lat, lon uint32, at time.Time) (float64, float64, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	pair := d.cpr[icao]
	f := cprFrame{lat: lat, lon: lon, at: at, hasFix: true}
	if odd {
		pair[1] = f
	} else {
		pair[0] = f
	}
	d.cpr[icao] = pair
	if !pair[0].hasFix || !pair[1].hasFix {
		return 0, 0, false
	}
	newest := pair[0]
	if pair[1].at.After(pair[0].at) {
		newest = pair[1]
	}
	if newest.at.Sub(oldestTime(pair[0], pair[1])) > 10*time.Second {
		return 0, 0, false
	}
	latOut, lonOut, ok := decodeCPR(pair[0], pair[1], newest == pair[1])
	if !ok {
		return 0, 0, false
	}
	return latOut, lonOut, true
}

func oldestTime(a, b cprFrame) time.Time {
	if a.at.Before(b.at) {
		return a.at
	}
	return b.at
}

// decodeCPR implements the global (even/odd pair) Compact Position Reporting
// decode used by ADS-B airborne position messages.
func decodeCPR(even, odd cprFrame, useOdd bool) (float64, float64, bool) {
	latEven := float64(even.lat) / 131072.0
	latOdd := float64(odd.lat) / 131072.0
	lonEven := float64(even.lon) / 131072.0
	lonOdd := float64(odd.lon) / 131072.0

	j := math.Floor(59*latEven - 60*latOdd + 0.5)
	rlatEven := 6.0 * (math.Mod(j, 60) + latEven)
	rlatOdd := (360.0 / 59.0) * (math.Mod(j, 59) + latOdd)
	if rlatEven >= 270 {
		rlatEven -= 360
	}
	if rlatOdd >= 270 {
		rlatOdd -= 360
	}
	if math.Abs(rlatEven) > 90 || math.Abs(rlatOdd) > 90 {
		return 0, 0, false
	}
	if cprNL(rlatEven) != cprNL(rlatOdd) {
		return 0, 0, false
	}
	nl := cprNL(rlatEven)
	if nl < 1 {
		return 0, 0, false
	}
	m := math.Floor(lonEven*float64(nl-1) - lonOdd*float64(nl) + 0.5)
	lon := (360.0 / float64(nl)) * (math.Mod(m, float64(nl)) + lonEven)
	if lon >= 180 {
		lon -= 360
	}
	lat := rlatEven
	if useOdd {
		lat = rlatOdd
	}
	if math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return 0, 0, false
	}
	return lat, lon, true
}

// cprNL returns the number of longitude zones at a latitude.
func cprNL(lat float64) int {
	lat = math.Abs(lat)
	if lat < 1e-6 {
		return 59
	}
	if lat >= 87 {
		return 1
	}
	cosLat := math.Cos(lat * math.Pi / 180)
	a := 1 - math.Cos(math.Pi/(2*15))
	b := 1 - a/(cosLat*cosLat)
	if b < -1 || b > 1 {
		return 1
	}
	return int(math.Floor(2 * math.Pi / math.Acos(b)))
}
