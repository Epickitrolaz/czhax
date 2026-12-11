package wardrive

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/czhax/czhax/internal/wifi"
)

func TestRunAggregatesAcrossInterfaces(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{
		Ifaces:   []string{"wlan0", "wlan1"},
		Channels: []int{2412, 2437},
		Dwell:    5 * time.Millisecond,
		OutBase:  filepath.Join(dir, "survey"),
		Formats:  DefaultFormats(),
	}
	runner := New(cfg)
	runner.SetIfaceHooks(func(string) error { return nil }, func(string) error { return nil })

	var calls atomic.Int64
	runner.SetScanFunc(func(iface string, freq int) ([]wifi.Network, error) {
		calls.Add(1)
		rssi := -70
		if iface == "wlan1" {
			rssi = -40
		}
		return []wifi.Network{{
			SSID:     "Lab-" + iface,
			BSSID:    "AA:BB:CC:DD:EE:01",
			Signal:   60,
			RSSI:     rssi,
			HasRSSI:  true,
			Channel:  "1",
			Freq:     "2412 MHz",
			Security: "WPA2",
		}}, nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	res := runner.Run(ctx)

	if calls.Load() < 2 {
		t.Fatalf("expected scans on both adapters, got %d", calls.Load())
	}
	if res.APs != 1 {
		t.Fatalf("APs = %d, want 1 (same BSSID aggregated)", res.APs)
	}
	if res.Sightings < 2 {
		t.Fatalf("sightings = %d, want >= 2", res.Sightings)
	}
	for _, ext := range []string{".csv", ".gpx", ".kml", ".jsonl"} {
		path := cfg.OutBase + ext
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing %s export: %v", ext, err)
		}
	}
	csv, err := os.ReadFile(cfg.OutBase + ".csv")
	if err != nil {
		t.Fatal(err)
	}
	text := string(csv)
	if !strings.HasPrefix(text, "WigleWifi-1.4") {
		t.Fatalf("CSV missing WiGLE header: %q", firstLine(text))
	}
	if strings.Contains(text, "AA:BB:CC:DD:EE:01") {
		t.Fatalf("CSV must not export APs without a GNSS fix:\n%s", text)
	}
	jsonl, _ := os.ReadFile(cfg.OutBase + ".jsonl")
	if !strings.Contains(string(jsonl), `"bssid":"AA:BB:CC:DD:EE:01"`) {
		t.Fatalf("JSONL missing observation: %s", jsonl)
	}
}

func TestRunWithoutAdaptersFailsFast(t *testing.T) {
	runner := New(Config{OutBase: filepath.Join(t.TempDir(), "x"), Formats: DefaultFormats()})
	runner.SetScanFunc(func(string, int) ([]wifi.Network, error) { return nil, nil })
	res := runner.Run(context.Background())
	if res.APs != 0 {
		t.Fatalf("APs = %d on an ad-hoc scan", res.APs)
	}
}

func TestFormatsLabel(t *testing.T) {
	if got := (Formats{CSV: true, GPX: true}).Label(); got != "CSV+GPX" {
		t.Fatalf("label = %q", got)
	}
	if got := (Formats{}).Label(); got != "none" {
		t.Fatalf("empty label = %q", got)
	}
}

func TestDocumentsEscapeAndSkipPositionless(t *testing.T) {
	obs := []Observation{
		{BSSID: "AA:BB:CC:00:00:01", SSID: `Cafe & <Bar>`, RSSI: -55, Channel: 6, Security: "WPA2", HasPos: true, Lat: 51.5, Lon: -0.12, Sightings: 3, LastSeen: time.Now()},
		{BSSID: "AA:BB:CC:00:00:02", SSID: "NoFix", RSSI: -80, Channel: 1, HasPos: false},
	}
	gpx := gpxDocument(obs)
	if !strings.Contains(gpx, "<wpt lat=\"51.500000\" lon=\"-0.120000\">") {
		t.Fatalf("gpx missing waypoint: %s", gpx)
	}
	if strings.Contains(gpx, "NoFix") {
		t.Fatalf("gpx must skip positionless observations")
	}
	if !strings.Contains(gpx, "Cafe &amp; &lt;Bar&gt;") {
		t.Fatalf("gpx did not escape the SSID: %s", gpx)
	}
	kml := kmlDocument(obs)
	if !strings.Contains(kml, "<coordinates>-0.120000,51.500000,") {
		t.Fatalf("kml coordinates wrong: %s", kml)
	}
}

func TestBandPlans(t *testing.T) {
	plan := PlanByIndex(BandIndex("both"))
	if len(plan) < 20 {
		t.Fatalf("both-band plan has %d channels", len(plan))
	}
	if want := 2412; PlanByIndex(BandIndex("2.4"))[0] != want {
		t.Fatalf("2.4 plan starts at %d, want %d", PlanByIndex(0)[0], want)
	}
	if got := BandIndex("5"); got != 1 {
		t.Fatalf("BandIndex(5) = %d", got)
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func TestCSVSkipsUnpositioned(t *testing.T) {
	dir := t.TempDir()
	w, _, err := newWriters(filepath.Join(dir, "w"), Formats{CSV: true})
	if err != nil {
		t.Fatal(err)
	}
	w.row(Observation{BSSID: "AA:BB:CC:00:00:01", SSID: "NoFix", RSSI: -70, Channel: 1})
	w.row(Observation{BSSID: "AA:BB:CC:00:00:02", SSID: "Fix", RSSI: -60, Channel: 6, HasPos: true, Lat: 1.5, Lon: 2.5})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "w.csv"))
	text := string(raw)
	if strings.Contains(text, "NoFix") {
		t.Fatalf("positionless AP leaked into CSV: %s", text)
	}
	if !strings.Contains(text, "AA:BB:CC:00:00:02,Fix,WPA2,0,0,0") && !strings.Contains(text, "AA:BB:CC:00:00:02,Fix") {
		t.Fatalf("positioned AP missing from CSV: %s", text)
	}
}
