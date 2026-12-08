package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/config"
	"github.com/czhax/czhax/internal/subghz"
)

func TestRFViewsAndBounds(t *testing.T) {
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
		m := NewAppModel(config.Default(), filepath.Join(t.TempDir(), "config.json"), "v0.6.0")
		m.RF.BusFactory = func() subghz.Bus { return &subghz.MockBus{} }
		m.RF.ProbeOK = true
		m.RF.Report = subghz.ProbeReport{
			CC1101: subghz.CC1101Info{Present: true, PartNum: 0x00, Version: 0x14, MARCState: 0x01, FreqMHz: 433.92, PKTCTRL1: 0x04, PKTCTRL0: 0x45},
			NRF24:  subghz.NRF24Info{Present: true, AddrP0: [5]byte{0xE7, 0xE7, 0xE7, 0xE7, 0xE7}, Config: 0x08, EnAA: 0x3F, RFCh: 0x02, RFSetup: 0x0F, Status: 0x0E, FIFOStatus: 0x11},
		}
		m.RF.NRFScanHits = []int{0, 5, 12, 40, 10, 0, 80, 15, 0, 20}
		m.RF.NRFPkts = []subghz.NRF24Packet{{Time: time.Now(), Channel: 75, Payload: []byte{0xDE, 0xAD, 0xBE, 0xEF}}}
		m.RF.CCSweepPts = []subghz.CC1101SweepPoint{
			{FreqMHz: 433.00, RSSIdBm: -108.0},
			{FreqMHz: 433.50, RSSIdBm: -99.5},
			{FreqMHz: 433.92, RSSIdBm: -72.0},
		}

		next, _ := m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(AppModel)
		m.ActiveView = ViewRF
		m.Focus = FocusContent

		// nRF24 all modes
		m.ActiveTabs[ViewRF] = int(RFTabNRF24)
		for _, mode := range []nrfMode{nrfModeMenu, nrfModeProbe, nrfModeScan, nrfModeRX, nrfModeTX, nrfModeSettings} {
			m.RF.NRFMode = mode
			assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/nRF24")
		}
		m.RF.NRFMode = nrfModeTX
		m.RF.NRFTXConfirm = true
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/nRF24/TXWarn")
		m.RF.NRFTXConfirm = false

		// CC1101 all modes
		m.ActiveTabs[ViewRF] = int(RFTabCC1101)
		for _, mode := range []ccMode{ccModeMenu, ccModeProbe, ccModeRSSI, ccModeSweep, ccModeTX, ccModeSettings} {
			m.RF.CCMode = mode
			assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/CC1101")
		}
		m.RF.CCMode = ccModeTX
		m.RF.CCTXConfirm = true
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/CC1101/TXWarn")
	}
}

func TestRFTXWarningGateAndNavigation(t *testing.T) {
	m := NewAppModel(config.Default(), filepath.Join(t.TempDir(), "config.json"), "v0.6.0")
	txCalled := false
	m.RF.BusFactory = func() subghz.Bus {
		return &subghz.MockBus{
			OnXfer: func(_ subghz.RadioID, _ uint32, tx []byte) ([]byte, error) {
				if len(tx) > 0 && tx[0] == 0xA0 {
					txCalled = true
				}
				return make([]byte, len(tx)), nil
			},
		}
	}
	m.ActiveView = ViewRF
	m.ActiveTabs[ViewRF] = int(RFTabNRF24)
	m.Focus = FocusContent
	m.RF.NRFMode = nrfModeTX

	// Pressing Enter the first time must raise the TX warning modal instead of transmitting.
	m = sendKey(m, "enter")
	if !m.RF.NRFTXConfirm || txCalled {
		t.Fatalf("expected TX confirmation prompt before transmitting (confirm=%v txCalled=%v)", m.RF.NRFTXConfirm, txCalled)
	}
	view := m.View()
	if !strings.Contains(view, "Attach antenna") {
		t.Fatalf("expected antenna warning in TX confirm view:\n%s", view)
	}

	// Esc cancels confirmation and keeps focus in nRF24 TX screen; second Esc returns to menu; third to FocusTabs.
	m = sendKey(m, "esc")
	if m.RF.NRFTXConfirm || m.RF.NRFMode != nrfModeTX {
		t.Fatalf("expected esc to cancel confirm only, got confirm=%v mode=%v", m.RF.NRFTXConfirm, m.RF.NRFMode)
	}
	m = sendKey(m, "esc")
	if m.RF.NRFMode != nrfModeMenu || m.Focus != FocusContent {
		t.Fatalf("expected esc to return to menu, got mode=%v focus=%v", m.RF.NRFMode, m.Focus)
	}
	m = sendKey(m, "esc")
	if m.Focus != FocusTabs {
		t.Fatalf("expected esc from menu to return to FocusTabs")
	}
}
