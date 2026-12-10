package sdr

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestADSBIdentAndCRC(t *testing.T) {
	msg, err := ParseADSBHex("*8D4840D6202CC371C32CE0576098;")
	if err != nil {
		t.Fatal(err)
	}
	if rem := ModeSCRC(msg); rem != 0 {
		t.Fatalf("expected zero CRC remainder, got %06X", rem)
	}
	dec := NewADSBDecoder()
	ev, ok := dec.Decode(msg)
	if !ok {
		t.Fatal("expected ident frame to decode")
	}
	if ev.Callsign != "KLM1023" {
		t.Fatalf("unexpected callsign %q", ev.Callsign)
	}
	if ev.Source != "4840D6" {
		t.Fatalf("unexpected ICAO %q", ev.Source)
	}
}

func TestADSBGlobalPosition(t *testing.T) {
	even, err := ParseADSBHex("8D40621D58C382D690C8AC2863A7")
	if err != nil {
		t.Fatal(err)
	}
	odd, err := ParseADSBHex("8D40621D58C386435CC412692AD6")
	if err != nil {
		t.Fatal(err)
	}
	dec := NewADSBDecoder()
	if _, ok := dec.Decode(even); !ok {
		t.Fatal("even frame did not decode")
	}
	ev, ok := dec.Decode(odd)
	if !ok {
		t.Fatal("odd frame did not decode")
	}
	if !ev.HasPos {
		t.Fatal("expected a decoded position")
	}
	if math.Abs(ev.Lat-52.2572) > 0.01 || math.Abs(ev.Lon-3.91937) > 0.01 {
		t.Fatalf("unexpected position %.5f,%.5f", ev.Lat, ev.Lon)
	}
	if ev.AltFt <= 37000 || ev.AltFt >= 39000 {
		t.Fatalf("unexpected altitude %d", ev.AltFt)
	}
}

func TestADSBVelocity(t *testing.T) {
	msg, err := ParseADSBHex("8D485020994409940838175B284F")
	if err != nil {
		t.Fatal(err)
	}
	dec := NewADSBDecoder()
	ev, ok := dec.Decode(msg)
	if !ok {
		t.Fatal("velocity frame did not decode")
	}
	if math.Abs(ev.SpeedKt-159) > 3 {
		t.Fatalf("unexpected speed %.1f", ev.SpeedKt)
	}
	if math.Abs(ev.TrackDeg-182.9) > 2 {
		t.Fatalf("unexpected track %.1f", ev.TrackDeg)
	}
	if ev.VertRate != -832 {
		t.Fatalf("unexpected vertical rate %d", ev.VertRate)
	}
}

func TestADSBRejectsBadCRC(t *testing.T) {
	msg, _ := ParseADSBHex("8D4840D6202CC371C32CE0576098")
	msg[5] ^= 0x40
	dec := NewADSBDecoder()
	if _, ok := dec.Decode(msg); ok {
		t.Fatal("corrupted frame must not decode")
	}
}

// buildAISTestSentence assembles a single-fragment AIVDM sentence from a bit
// slice so tests exercise the real 6-bit/checksum path.
func buildAISTestSentence(bits []byte) string {
	var payload strings.Builder
	for i := 0; i < len(bits); i += 6 {
		var v int
		for j := 0; j < 6; j++ {
			v <<= 1
			if i+j < len(bits) && bits[i+j] != 0 {
				v |= 1
			}
		}
		c := v + 48
		if c > 87 {
			c += 8
		}
		payload.WriteByte(byte(c))
	}
	body := "AIVDM,1,1,,A," + payload.String() + ",0"
	sum := byte(0)
	for i := 0; i < len(body); i++ {
		sum ^= body[i]
	}
	return fmt.Sprintf("!%s*%02X", body, sum)
}

func aisPut(bits []byte, start, n int, v int64) {
	for i := 0; i < n; i++ {
		bit := byte(0)
		if (v>>uint(n-1-i))&1 == 1 {
			bit = 1
		}
		bits[start+i] = bit
	}
}

func TestAISPositionAndName(t *testing.T) {
	bits := make([]byte, 168)
	aisPut(bits, 0, 6, 1) // type 1
	aisPut(bits, 8, 30, 123456789)
	aisPut(bits, 38, 4, 0)    // under way
	aisPut(bits, 50, 10, 123) // 12.3 kt
	aisPut(bits, 61, 28, int64(math.Round(4.5*600000)))
	aisPut(bits, 89, 27, int64(math.Round(52.25*600000)))
	aisPut(bits, 116, 12, 1829) // 182.9 deg
	dec := NewAISDecoder()
	ev, ok := dec.DecodeNMEA(buildAISTestSentence(bits))
	if !ok {
		t.Fatal("AIS position did not decode")
	}
	if ev.Source != "123456789" {
		t.Fatalf("unexpected MMSI %q", ev.Source)
	}
	if !ev.HasPos || math.Abs(ev.Lat-52.25) > 0.001 || math.Abs(ev.Lon-4.5) > 0.001 {
		t.Fatalf("unexpected position %.4f,%.4f", ev.Lat, ev.Lon)
	}
	if math.Abs(ev.SpeedKt-12.3) > 0.01 || math.Abs(ev.TrackDeg-182.9) > 0.01 {
		t.Fatalf("unexpected motion %.1f kt %.1f deg", ev.SpeedKt, ev.TrackDeg)
	}

	static := make([]byte, 424)
	aisPut(static, 0, 6, 5)
	aisPut(static, 8, 30, 123456789)
	// Type 5 names are six-bit ASCII: map each char to its payload value.
	putName := func(start, chars int, s string) {
		for i := 0; i < chars; i++ {
			c := byte('@')
			if i < len(s) {
				c = s[i]
			}
			v := c - 64
			if c >= 32 && c < 64 {
				v = c
			}
			aisPut(static, start+i*6, 6, int64(v))
		}
	}
	putName(70, 7, "CALL123")
	putName(112, 20, "TEST VESSEL")
	ev2, ok := dec.DecodeNMEA(buildAISTestSentence(static))
	if !ok {
		t.Fatal("AIS static did not decode")
	}
	if ev2.Name != "TEST VESSEL" || ev2.Callsign != "CALL123" {
		t.Fatalf("unexpected static %q %q", ev2.Name, ev2.Callsign)
	}
}

func TestAISRejectsBadChecksum(t *testing.T) {
	bits := make([]byte, 168)
	aisPut(bits, 0, 6, 1)
	aisPut(bits, 8, 30, 123456789)
	line := buildAISTestSentence(bits)
	line = line[:len(line)-2] + "00"
	if _, ok := NewAISDecoder().DecodeNMEA(line); ok {
		t.Fatal("bad checksum accepted")
	}
}

// modulateAPRS turns an AX.25 frame into Bell 202 samples with HDLC flags,
// bit stuffing and NRZI, exactly as a transmitter would.
func modulateAPRS(frame []byte, sampleRate int) []int16 {
	bits := []byte{}
	appendFlag := func() {
		for i := 0; i < 8; i++ {
			bits = append(bits, (0x7E>>uint(i))&1)
		}
	}
	appendFlag()
	ones := 0
	for _, b := range frame {
		for i := 0; i < 8; i++ {
			bit := (b >> uint(i)) & 1
			bits = append(bits, bit)
			if bit == 1 {
				ones++
				if ones == 5 {
					bits = append(bits, 0)
					ones = 0
				}
			} else {
				ones = 0
			}
		}
	}
	appendFlag()
	appendFlag()

	// NRZI: 0 = transition, 1 = no transition.
	levels := make([]int, 0, len(bits))
	level := 1
	for _, b := range bits {
		if b == 0 {
			level ^= 1
		}
		levels = append(levels, level)
	}
	samplesPerBit := float64(sampleRate) / aprsBaud
	var out []int16
	phase := 0.0
	for _, lv := range levels {
		freq := aprsMarkHz
		if lv == 0 {
			freq = aprsSpaceHz
		}
		n := int(math.Round(samplesPerBit))
		for i := 0; i < n; i++ {
			phase += 2 * math.Pi * freq / float64(sampleRate)
			out = append(out, int16(20000*math.Sin(phase)))
		}
	}
	return out
}

func TestAPRSDemodEndToEnd(t *testing.T) {
	info := "!4903.50N/07201.75W-Test beacon"
	frame := BuildAX25Frame("APRS", 0, "N0CALL", 1, []string{"WIDE2-1"}, []byte(info))
	samples := modulateAPRS(frame, 22050)
	demod := NewAFSKDemodulator(22050)
	var got []AX25Frame
	demod.SetEmitter(func(f AX25Frame) { got = append(got, f) })
	demod.Feed(samples, nil)
	if len(got) == 0 {
		t.Fatal("no AX.25 frame recovered from synthetic audio")
	}
	f := got[0]
	if f.Source != "N0CALL-1" {
		t.Fatalf("unexpected source %q", f.Source)
	}
	ev, ok := (APRSDecoder{}).Decode(f)
	if !ok {
		t.Fatal("APRS decode failed")
	}
	if !ev.HasPos || math.Abs(ev.Lat-49.0583) > 0.01 || math.Abs(ev.Lon+72.0292) > 0.01 {
		t.Fatalf("unexpected APRS position %.4f,%.4f", ev.Lat, ev.Lon)
	}
	if !strings.Contains(ev.Info, "Test beacon") {
		t.Fatalf("unexpected comment %q", ev.Info)
	}
}

func TestWorldMaskAndProjection(t *testing.T) {
	x, y := ProjectLatLon(48, 0, WorldMaskWidth, WorldMaskHeight)
	if x != 48 || y != 11 {
		t.Fatalf("unexpected Europe projection %d,%d", x, y)
	}
	if !WorldLand(x, y) {
		t.Fatal("expected land near 48N 0E")
	}
	x, y = ProjectLatLon(0, -150, WorldMaskWidth, WorldMaskHeight)
	if x != 8 || y != 24 {
		t.Fatalf("unexpected Pacific projection %d,%d", x, y)
	}
	if WorldLand(x, y) {
		t.Fatal("expected water near 0N 150W")
	}
	x, y = ProjectLatLon(-120, 300, 34, 8)
	if x != 33 || y != 7 {
		t.Fatalf("expected clamped projection, got %d,%d", x, y)
	}
}
