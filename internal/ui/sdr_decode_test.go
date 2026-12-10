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
