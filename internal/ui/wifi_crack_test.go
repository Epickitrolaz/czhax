package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/config"
	"github.com/czhax/czhax/internal/wifi"
)

func newWifiCrackTestModel(t *testing.T, w, h int) AppModel {
	t.Helper()
	root := t.TempDir()
	caps := filepath.Join(root, "captures")
	lists := filepath.Join(root, "wordlists")
	_ = os.MkdirAll(caps, 0o755)
	_ = os.MkdirAll(lists, 0o755)
	_ = os.WriteFile(filepath.Join(caps, "handshake.pcapng"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(lists, "custom.txt"), []byte("password123\n"), 0o644)

	cfg := config.Default()
	cfg.WorkDir = root
	m := NewAppModel(cfg, filepath.Join(root, "config.json"), "v0.5.43")
	next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m = next.(AppModel)
	m.ActiveView = ViewWiFi
	m.Focus = FocusContent
	m.ActiveTabs[ViewWiFi] = WiFiTabCrack
	m.WifiCrack = NewWifiCrackView(root, caps, lists)
	return m
}

func TestWifiCrackTabBoundsAndStates(t *testing.T) {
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
		m := newWifiCrackTestModel(t, sz.w, sz.h)
		if len(m.WifiCrack.Captures) != 1 || m.WifiCrack.CurrentCaptureName() != "handshake.pcapng" {
			t.Fatalf("[%s] expected capture list, got %v", sz.name, m.WifiCrack.Captures)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/Crack/Setup")

		// Cycle engine and wordlist.
		m.WifiCrack.Cursor = int(crackFieldEngine)
		m = sendKey(m, "right")
		if m.WifiCrack.Engine != wifi.CrackHashcat {
			t.Fatalf("[%s] expected hashcat engine, got %v", sz.name, m.WifiCrack.Engine)
		}
		m.WifiCrack.Cursor = int(crackFieldWordlist)
		m = sendKey(m, "right")
		if m.WifiCrack.WordlistIdx != 1 {
			t.Fatalf("[%s] expected custom wordlist selected, got %d", sz.name, m.WifiCrack.WordlistIdx)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/Crack/Custom")

		// Enter on Capture opens a picker instead of blindly cycling.
		m.WifiCrack.Cursor = int(crackFieldCapture)
		m = sendKey(m, "enter")
		if m.WifiCrack.Mode != crackModePickCapture {
			t.Fatalf("[%s] expected capture picker, got %v", sz.name, m.WifiCrack.Mode)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/Crack/PickCapture")
		m = sendKey(m, "enter")
		if m.WifiCrack.Mode != crackModeSetup {
			t.Fatalf("[%s] expected picker to return to setup", sz.name)
		}

		m.WifiCrack.Cursor = int(crackFieldWordlist)
		m.WifiCrack.WordlistIdx = 0
		m = sendKey(m, "enter")
		if m.WifiCrack.Mode != crackModePickWordlist {
			t.Fatalf("[%s] expected wordlist picker, got %v", sz.name, m.WifiCrack.Mode)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/Crack/PickWordlist")
		m = sendKey(m, "down")
		m = sendKey(m, "enter")
		if m.WifiCrack.Mode != crackModeSetup || m.WifiCrack.WordlistIdx != 1 {
			t.Fatalf("[%s] expected custom wordlist selected, got mode=%v idx=%d", sz.name, m.WifiCrack.Mode, m.WifiCrack.WordlistIdx)
		}

		// Running.
		m.WifiCrack.Mode = crackModeRunning
		m.WifiCrack.Active = true
		m.WifiCrack.Started = time.Now().Add(-3 * time.Second)
		m.WifiCrack.Lines = []string{"Hash handshake.22000", "Engine hashcat", "Status...: 120 H/s"}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/Crack/Running")

		// Done with a recovered key.
		m.WifiCrack.Active = false
		m.WifiCrack.Mode = crackModeDone
		m.WifiCrack.Result = wifi.CrackResult{Password: "hunter2", Engine: "hashcat"}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/Crack/Done")

		// Done with an error.
		m.WifiCrack.Result = wifi.CrackResult{}
		m.WifiCrack.Err = "hashcat: No devices found"
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/Crack/Error")
	}
}
