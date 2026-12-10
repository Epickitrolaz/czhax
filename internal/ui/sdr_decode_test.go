package ui

import (
	"testing"
	"time"

	"github.com/czhax/czhax/internal/sdr"
)

func TestSDRDecodeTabBoundsAndStates(t *testing.T) {
	sizes := []struct {
		name string
		w, h int
	}{
		{"CZ_40x10", 40, 10},
		{"CZ_45x10", 45, 10},
		{"CZ_53x14", 53, 14},
		{"Wide_100x30", 100, 30},
	}
	for _, sz := range sizes {
		m := newTestSDRApp(t, sz.w, sz.h)
		m.ActiveTabs[ViewSDR] = int(SDRTabDecode)
		m.SDR.Tab = SDRTabDecode
		m.Focus = FocusContent

		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SDR/Decode/Setup")

		// Cycle the setup rows and modes.
		m = sendKey(m, "right")
		if m.SDR.DecMode != sdr.DecodeAIS {
			t.Fatalf("[%s] expected AIS after right, got %v", sz.name, m.SDR.DecMode)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SDR/Decode/AIS")

		// Populate decoded messages and open the detail view.
		m.SDR.DecActive = true
		m.SDR.DecStarted = time.Now().Add(-3 * time.Second)
		m.SDR.ApplyDecodeEvent(m.SDR.DecSeq, sdr.DecodeEvent{
			Mode: sdr.DecodeAIS, Source: "123456789", Name: "TEST VESSEL",
			Lat: 52.25, Lon: 4.5, HasPos: true, SpeedKt: 12.3, TrackDeg: 182,
			Info: "under way",
		})
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SDR/Decode/Running")

		m = sendKey(m, "enter")
		if !m.SDR.DecDetail {
			t.Fatalf("[%s] expected decode detail on enter", sz.name)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SDR/Decode/Detail")
		m = sendKey(m, "esc")
		if m.SDR.DecDetail || !m.SDR.DecActive {
			t.Fatalf("[%s] expected esc to close detail and keep the decoder", sz.name)
		}
	}
}

func TestSDRDecodeEventUpsert(t *testing.T) {
	v := NewSDRView(t.TempDir(), t.TempDir(), "")
	v.DecActive = true
	v.DecSeq = 1
	v.ApplyDecodeEvent(1, sdr.DecodeEvent{Mode: sdr.DecodeADSB, Source: "ABCDEF", AltFt: 32000})
	v.ApplyDecodeEvent(1, sdr.DecodeEvent{
		Mode: sdr.DecodeADSB, Source: "ABCDEF", Lat: 51.5, Lon: -0.1, HasPos: true,
	})
	if len(v.DecEvents) != 1 {
		t.Fatalf("expected upsert to keep one row, got %d", len(v.DecEvents))
	}
	ev := v.DecEvents[0]
	if ev.AltFt != 32000 || !ev.HasPos {
		t.Fatalf("expected merge to retain altitude and add position: %+v", ev)
	}
}

func TestSDRDecodeMapAndEscMenu(t *testing.T) {
	m := newTestSDRApp(t, 53, 14)
	m.ActiveTabs[ViewSDR] = int(SDRTabDecode)
	m.SDR.Tab = SDRTabDecode
	m.Focus = FocusContent
	m.SDR.DecMode = sdr.DecodeADSB
	m.SDR.DecActive = false
	m.SDR.DecEvents = []sdr.DecodeEvent{{
		Mode: sdr.DecodeADSB, Source: "4840D6", Callsign: "KLM1023",
		Lat: 52.25, Lon: 4.5, HasPos: true, AltFt: 38000, SpeedKt: 450,
	}}

	// v opens the world map and keeps the frame bounds.
	m = sendKey(m, "v")
	if !m.SDR.DecMap {
		t.Fatal("expected v to open the ADS-B map")
	}
	assertFitsBounds(t, m.View(), 53, 14, "SDR/Decode/Map")
	m = sendKey(m, "v")
	if m.SDR.DecMap {
		t.Fatal("expected v to close the ADS-B map")
	}

	// Esc from the results returns to the decoder menu, not the tab bar.
	m = sendKey(m, "esc")
	if !m.SDR.DecMenu || m.Focus != FocusContent {
		t.Fatalf("expected esc to open the decoder menu, menu=%v focus=%v", m.SDR.DecMenu, m.Focus)
	}
	assertFitsBounds(t, m.View(), 53, 14, "SDR/Decode/Menu")
	// A second Esc leaves for the tab bar.
	m = sendKey(m, "esc")
	if m.Focus != FocusTabs || m.SDR.DecMenu {
		t.Fatalf("expected second esc to return to tabs, menu=%v focus=%v", m.SDR.DecMenu, m.Focus)
	}
}

func TestSDRDecodeMapBoundsAtSmallSizes(t *testing.T) {
	for _, sz := range []struct {
		name string
		w, h int
	}{{"40x10", 40, 10}, {"45x10", 45, 10}, {"53x14", 53, 14}} {
		m := newTestSDRApp(t, sz.w, sz.h)
		m.ActiveTabs[ViewSDR] = int(SDRTabDecode)
		m.SDR.Tab = SDRTabDecode
		m.Focus = FocusContent
		m.SDR.DecMode = sdr.DecodeADSB
		m.SDR.DecMap = true
		m.SDR.DecEvents = []sdr.DecodeEvent{
			{Mode: sdr.DecodeADSB, Source: "A1", Lat: -33.9, Lon: 18.4, HasPos: true, AltFt: 12000},
			{Mode: sdr.DecodeADSB, Source: "B2", Lat: 51.5, Lon: -0.1, HasPos: true, SpeedKt: 220},
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SDR/Decode/Map")
	}
}
