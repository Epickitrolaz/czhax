package gps

import (
	"fmt"
	"math"
	"testing"
)

// nmea appends a valid NMEA checksum to a payload (without the leading $).
func nmea(payload string) string {
	var sum byte
	for i := 0; i < len(payload); i++ {
		sum ^= payload[i]
	}
	return fmt.Sprintf("$%s*%02X", payload, sum)
}

func TestParserGGAFix(t *testing.T) {
	p := NewParser()
	line := nmea("GNGGA,123519.00,4807.038,N,01131.000,E,1,08,0.9,545.4,M,46.9,M,,")
	if !p.Feed(line) {
		t.Fatalf("GGA did not report a solution change")
	}
	f := p.Fix
	if !f.Valid || f.Quality != 1 {
		t.Fatalf("expected a GPS fix, got valid=%v quality=%d", f.Valid, f.Quality)
	}
	if !f.HasPos {
		t.Fatalf("expected a position")
	}
	if math.Abs(f.Lat-48.1173) > 0.0001 {
		t.Fatalf("lat = %f, want ~48.1173", f.Lat)
	}
	if math.Abs(f.Lon-11.516667) > 0.0001 {
		t.Fatalf("lon = %f, want ~11.5167", f.Lon)
	}
	if f.Sats != 8 {
		t.Fatalf("sats = %d, want 8", f.Sats)
	}
	if math.Abs(f.AltM-545.4) > 0.01 || !f.HasAlt {
		t.Fatalf("alt = %f (has=%v), want 545.4", f.AltM, f.HasAlt)
	}
	if math.Abs(f.HDOP-0.9) > 0.01 {
		t.Fatalf("hdop = %f, want 0.9", f.HDOP)
	}
}

func TestParserRMCStampsDateAndSpeed(t *testing.T) {
	p := NewParser()
	p.Feed(nmea("GNRMC,123519.00,A,4807.038,N,01131.000,E,022.4,084.4,191194,003.1,W"))
	f := p.Fix
	if !f.Valid {
		t.Fatalf("RMC status A must produce a valid fix")
	}
	if f.UTC.Year() != 1994 || f.UTC.Month() != 11 || f.UTC.Day() != 19 || f.UTC.Hour() != 12 {
		t.Fatalf("utc = %v, want 1994-11-19T12:35:19Z", f.UTC)
	}
	if math.Abs(f.SpeedKmh-41.49) > 0.1 {
		t.Fatalf("speed = %.2f km/h, want ~41.5", f.SpeedKmh)
	}
}

func TestParserRejectsBadChecksum(t *testing.T) {
	p := NewParser()
	p.Feed("$GNGGA,123519.00,,,,,0,00,25.5,,,,,,*00")
	if p.Total != 1 || p.Bad != 1 {
		t.Fatalf("total=%d bad=%d, want 1/1", p.Total, p.Bad)
	}
	if p.Fix.Valid {
		t.Fatalf("bad checksum must not produce a fix")
	}
}

func TestParserGSVInView(t *testing.T) {
	p := NewParser()
	p.Feed(nmea("GPGSV,2,1,08,01,40,083,46,02,17,308,41,12,07,344,39,14,22,228,45"))
	p.Feed(nmea("GPGSV,2,2,08,15,10,020,30,16,20,120,31,17,30,220,32,18,40,320,33"))
	if p.Fix.InView != 8 {
		t.Fatalf("in view = %d, want 8", p.Fix.InView)
	}
}

func TestParserAntennaText(t *testing.T) {
	p := NewParser()
	p.Feed(nmea("GPTXT,01,01,01,ANTENNA OK"))
	if p.Fix.Antenna != "ANTENNA OK" {
		t.Fatalf("antenna = %q", p.Fix.Antenna)
	}
}

func TestParseCoordSouthWest(t *testing.T) {
	lat, ok := parseCoord("3352.1161", "S")
	if !ok {
		t.Fatalf("coordinate rejected")
	}
	if math.Abs(lat+33.868602) > 0.0001 {
		t.Fatalf("lat = %f, want -33.8686", lat)
	}
}

func TestQualityLabel(t *testing.T) {
	cases := map[int]string{0: "no fix", 1: "GPS", 2: "DGPS", 4: "RTK"}
	for q, want := range cases {
		if got := (Fix{Quality: q}).QualityLabel(); got != want {
			t.Fatalf("quality %d label = %q, want %q", q, got, want)
		}
	}
}
