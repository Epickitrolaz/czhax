package ui

import (
	"testing"
	"time"

	"github.com/czhax/czhax/internal/config"
	"github.com/czhax/czhax/internal/gps"
	"github.com/czhax/czhax/internal/theme"
	"github.com/czhax/czhax/internal/wardrive"
	"github.com/czhax/czhax/internal/wifi"
)

func wardriveTestModel(t *testing.T) AppModel {
	t.Helper()
	cfg := config.Default()
	cfg.Viewport = config.ViewportCZ5314
	m := NewAppModel(cfg, t.TempDir(), "test")
	m.TermW, m.TermH = 53, 14
	m.ActiveView = ViewWiFi
	m.ActiveTabs[ViewWiFi] = WiFiTabWardrive
	m.Focus = FocusContent
	m.WifiWardrive.SyncInterfaces([]wifi.Interface{
		{Name: "wlan0", Mode: "managed"},
		{Name: "wlan1", Mode: "managed"},
	})
	return m
}

func TestWifiWardriveRendersAllModes(t *testing.T) {
	sizes := []struct{ w, h int }{{40, 10}, {45, 10}, {53, 14}, {100, 30}}
	for _, sz := range sizes {
		m := wardriveTestModel(t)
		m.TermW, m.TermH = sz.w, sz.h

		assertFitsBounds(t, m.View(), sz.w, sz.h, "ward/setup")

		// Adapter picker.
		m.Focus = FocusContent
		m.WifiWardrive.Mode = wardriveModePickIface
		assertFitsBounds(t, m.View(), sz.w, sz.h, "ward/pick")

		// Channel-plan and export-format pickers.
		m.WifiWardrive.Mode = wardriveModePickBand
		assertFitsBounds(t, m.View(), sz.w, sz.h, "ward/pickband")
		m.WifiWardrive.Mode = wardriveModePickFormats
		assertFitsBounds(t, m.View(), sz.w, sz.h, "ward/pickformats")

		// Live survey with GPS and file output.
		m.WifiWardrive.Mode = wardriveModeRunning
		m.WifiWardrive.Active = true
		m.WifiWardrive.Started = time.Now().Add(-90 * time.Second)
		m.WifiWardrive.Status = wardrive.Status{
			Running:   true,
			APs:       42,
			Sightings: 318,
			Scans:     77,
			Files:     []string{"/tmp/a.csv", "/tmp/a.gpx"},
			OutBase:   "/tmp/wardrive-20261211-174500",
			GPSDevice: gps.DefaultDevice,
			Ifaces:    []wardrive.IfaceStat{{Name: "wlan0", Freq: 2437}, {Name: "wlan1", Freq: 5180}},
			Fix:       gps.Fix{Valid: true, Quality: 1, Sats: 9, InView: 14, Lat: 51.5, Lon: -0.12, AltM: 42, HasPos: true, HasAlt: true, SpeedKmh: 4.2, HDOP: 0.9, VDOP: 1.4, PDOP: 1.2},
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, "ward/running")

		// GPS tester reads the same fix.
		m.WifiWardrive.Mode = wardriveModeGPS
		m.WifiWardrive.PrevMode = wardriveModeRunning
		assertFitsBounds(t, m.View(), sz.w, sz.h, "ward/gps")

		// Finished summary.
		m.WifiWardrive.Mode = wardriveModeDone
		m.WifiWardrive.Active = false
		m.WifiWardrive.Result = wardrive.Result{
			APs: 42, Sightings: 318, Duration: 4*time.Minute + 12*time.Second,
			Files: []string{"/tmp/a.csv"}, OutBase: "/tmp/wardrive-20261111-101010",
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, "ward/done")
	}
}

func TestWifiWardriveSetupAdjust(t *testing.T) {
	m := wardriveTestModel(t)
	v := &m.WifiWardrive

	v.Cursor = int(wdFieldBand)
	band := v.BandIdx
	v.Adjust(1)
	if v.BandIdx == band {
		t.Fatalf("band did not change")
	}
	v.Adjust(-1)
	if v.BandIdx != band {
		t.Fatalf("band did not return to %d", band)
	}

	v.Cursor = int(wdFieldDwell)
	before := v.dwell()
	v.Adjust(1)
	if v.dwell() == before {
		t.Fatalf("dwell did not change")
	}

	v.Cursor = int(wdFieldFormats)
	formats := v.formats()
	v.Adjust(1)
	if v.formats() == formats {
		t.Fatalf("formats did not change")
	}

	v.Cursor = int(wdFieldGPS)
	prev := v.GPSEnabled
	v.Adjust(1)
	if v.GPSEnabled == prev {
		t.Fatalf("gps toggle did not flip")
	}
}

func TestWifiWardriveStartValidation(t *testing.T) {
	m := wardriveTestModel(t)
	v := &m.WifiWardrive
	for _, iface := range v.Ifaces {
		v.Selected[iface.Name] = false
	}
	if _, _, _, err := v.Start(); err == nil {
		t.Fatalf("expected an error with no adapter selected")
	}

	for _, iface := range v.Ifaces {
		v.Selected[iface.Name] = true
	}
	ctx, seq, runner, err := v.Start()
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if ctx == nil || runner == nil || seq != v.Seq {
		t.Fatalf("start returned incomplete state")
	}
	if v.Mode != wardriveModeRunning || !v.Active {
		t.Fatalf("view not in running state")
	}
	v.Stop()
	v.Finish(seq, wardrive.Result{APs: 3}, nil)
	if v.Mode != wardriveModeDone || v.Active {
		t.Fatalf("finish did not settle the view")
	}
}

func TestWifiWardriveNavKeysFollowNavMode(t *testing.T) {
	// WASD: a/d must adjust values, s must not.
	cfg := config.Default()
	cfg.NavMode = config.NavWASD
	cfg.Viewport = config.ViewportCZ5314
	m := NewAppModel(cfg, t.TempDir(), "test")
	m.TermW, m.TermH = 53, 14
	m.ActiveView = ViewWiFi
	m.ActiveTabs[ViewWiFi] = WiFiTabWardrive
	m.Focus = FocusContent
	m.WifiWardrive.SyncInterfaces([]wifi.Interface{{Name: "wlan0"}})
	m.WifiWardrive.Cursor = int(wdFieldDwell)
	if m.isLeft("a") == false {
		t.Fatalf("WASD: a must be left")
	}
	before := m.WifiWardrive.DwellIdx
	next, _ := m.handleWifiWardriveKey("d")
	m = next.(AppModel)
	if m.WifiWardrive.DwellIdx == before {
		t.Fatalf("WASD: d did not adjust the dwell field")
	}
	before = m.WifiWardrive.DwellIdx
	next, _ = m.handleWifiWardriveKey("s")
	m = next.(AppModel)
	if m.WifiWardrive.DwellIdx != before {
		t.Fatalf("WASD: s must not adjust a value")
	}

	// Arrows/Vim: h/l adjust, j/k move the cursor.
	m.Cfg.NavMode = config.NavArrowsVim
	m.WifiWardrive.Cursor = int(wdFieldDwell)
	before = m.WifiWardrive.DwellIdx
	next, _ = m.handleWifiWardriveKey("l")
	m = next.(AppModel)
	if m.WifiWardrive.DwellIdx == before {
		t.Fatalf("vim: l did not adjust the dwell field")
	}
	m.WifiWardrive.Cursor = 0
	next, _ = m.handleWifiWardriveKey("j")
	m = next.(AppModel)
	if m.WifiWardrive.Cursor != 1 {
		t.Fatalf("vim: j did not move the cursor (got %d)", m.WifiWardrive.Cursor)
	}
}

func TestWifiWardriveHintsIncludeStartAndGPS(t *testing.T) {
	m := wardriveTestModel(t)
	hints := m.currentHints()
	var hasEnter, hasGPS bool
	for _, h := range hints {
		if h.Key == "Ent" {
			hasEnter = true
		}
		if h.Key == "g" {
			hasGPS = true
		}
	}
	if !hasEnter || !hasGPS {
		t.Fatalf("hints missing start/gps: %+v", hints)
	}
}

func TestWifiWardriveEscReturnsToTabs(t *testing.T) {
	m := wardriveTestModel(t)
	m.WifiWardrive.Mode = wardriveModePickIface
	next, _ := m.handleContentKey("esc")
	m = next.(AppModel)
	if m.WifiWardrive.Mode != wardriveModeSetup {
		t.Fatalf("esc should close the adapter picker")
	}
	next, _ = m.handleContentKey("esc")
	m = next.(AppModel)
	if m.Focus != FocusTabs {
		t.Fatalf("second esc should return focus to the tab bar")
	}
	if m.ActiveTabs[ViewWiFi] != WiFiTabWardrive {
		t.Fatalf("tab changed on esc")
	}
}

var _ = theme.HighContrast

func TestWifiWardriveEnterOpensFinePickers(t *testing.T) {
	m := wardriveTestModel(t)
	v := &m.WifiWardrive

	// Enter on Band opens the channel-plan picker.
	v.Cursor = int(wdFieldBand)
	next, _ := m.handleWifiWardriveKey("enter")
	m = next.(AppModel)
	if m.WifiWardrive.Mode != wardriveModePickBand {
		t.Fatalf("enter on Band should open the channel picker, mode=%v", m.WifiWardrive.Mode)
	}
	if m.WifiWardrive.BandPick != m.WifiWardrive.BandIdx {
		t.Fatalf("picker should start on the current plan")
	}
	next, _ = m.handleWifiWardriveKey("down")
	m = next.(AppModel)
	next, _ = m.handleWifiWardriveKey("enter")
	m = next.(AppModel)
	if m.WifiWardrive.Mode != wardriveModeSetup {
		t.Fatalf("enter should confirm the plan and close the picker")
	}
	if m.WifiWardrive.BandIdx != 1 {
		t.Fatalf("band should now be the 5 GHz plan, got %d", m.WifiWardrive.BandIdx)
	}

	// Enter on Out opens the per-format picker; Space toggles one format.
	v = &m.WifiWardrive
	v.Cursor = int(wdFieldFormats)
	next, _ = m.handleWifiWardriveKey("enter")
	m = next.(AppModel)
	if m.WifiWardrive.Mode != wardriveModePickFormats {
		t.Fatalf("enter on Out should open the format picker")
	}
	start := m.WifiWardrive.Formats
	next, _ = m.handleWifiWardriveKey(" ")
	m = next.(AppModel)
	if m.WifiWardrive.Formats.CSV == start.CSV {
		t.Fatalf("space should toggle the highlighted format")
	}
	if m.WifiWardrive.Mode != wardriveModePickFormats {
		t.Fatalf("toggling a format must keep the picker open")
	}
	next, _ = m.handleWifiWardriveKey("enter")
	m = next.(AppModel)
	if m.WifiWardrive.Mode != wardriveModeSetup {
		t.Fatalf("enter should close the format picker")
	}

	// Esc from either picker returns to setup, then to the tab bar.
	m.WifiWardrive.Mode = wardriveModePickBand
	next, _ = m.handleContentKey("esc")
	m = next.(AppModel)
	if m.WifiWardrive.Mode != wardriveModeSetup {
		t.Fatalf("esc should close the band picker")
	}
	next, _ = m.handleContentKey("esc")
	m = next.(AppModel)
	if m.Focus != FocusTabs {
		t.Fatalf("second esc should return to the tab bar")
	}
}

func TestWifiWardriveFormatPickerCanDisableEverything(t *testing.T) {
	m := wardriveTestModel(t)
	v := &m.WifiWardrive
	v.Formats = wardrive.DefaultFormats()
	v.Cursor = int(wdFieldFormats)
	next, _ := m.handleWifiWardriveKey("enter")
	m = next.(AppModel)
	for i := 0; i < len(wardriveFormatItems); i++ {
		next, _ = m.handleWifiWardriveKey(" ")
		m = next.(AppModel)
		next, _ = m.handleWifiWardriveKey("down")
		m = next.(AppModel)
	}
	next, _ = m.handleWifiWardriveKey("enter")
	m = next.(AppModel)
	if m.WifiWardrive.Formats.Any() {
		t.Fatalf("all formats should be off")
	}
	if _, _, _, err := m.WifiWardrive.Start(); err == nil {
		t.Fatalf("start must refuse an empty format set")
	}
}
