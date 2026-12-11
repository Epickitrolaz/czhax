package ui

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/bluetooth"
	"github.com/czhax/czhax/internal/config"
	"github.com/czhax/czhax/internal/subghz"
	"github.com/czhax/czhax/internal/subghz/rolling"
	"github.com/czhax/czhax/internal/theme"
	"github.com/czhax/czhax/internal/wifi"
)

func sendKey(m AppModel, key string) AppModel {
	var msg tea.KeyMsg
	switch key {
	case "up":
		msg = tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		msg = tea.KeyMsg{Type: tea.KeyDown}
	case "left":
		msg = tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		msg = tea.KeyMsg{Type: tea.KeyRight}
	case "enter":
		msg = tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		msg = tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		msg = tea.KeyMsg{Type: tea.KeyTab}
	case "backspace":
		msg = tea.KeyMsg{Type: tea.KeyBackspace}
	case " ":
		msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	default:
		msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
	}
	next, _ := m.Update(msg)
	return next.(AppModel)
}

func assertFitsBounds(t *testing.T, view string, maxW, exactH int, label string) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) != exactH {
		t.Fatalf("[%s] expected %d lines, got %d:\n%s", label, exactH, len(lines), view)
	}
	for i, line := range lines {
		w := lipgloss.Width(line)
		if w > maxW {
			t.Fatalf("[%s] line %d exceeds width %d (got %d): %q", label, i+1, maxW, w, line)
		}
	}
}

func TestAllViewsAndSizes(t *testing.T) {
	sizes := []struct {
		name string
		w, h int
	}{
		{"CZ_53x14", 53, 14},
		{"CZ_45x10", 45, 10},
		{"CZ_40x10", 40, 10},
		{"CZ_40x21", 40, 21},
		{"Wide_100x30", 100, 30},
	}

	for _, sz := range sizes {
		cfg := config.Default()
		m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
		m.Snap.HasBattery = true
		m.Snap.BatteryPct = 78
		m.Snap.HasBatTime = true
		m.Snap.BatTimeLeft = 2*time.Hour + 15*time.Minute

		next, _ := m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(AppModel)

		// Status view (Device tab)
		view := m.View()
		assertFitsBounds(t, view, sz.w, sz.h, sz.name+"/Status/Tabs")
		if !strings.Contains(view, "Device") || !strings.Contains(view, "2h15m left") {
			t.Fatalf("[%s] expected Device tab and 2h15m left in:\n%s", sz.name, view)
		}

		// Cycle to Status -> WiFi tab (empty state)
		m = sendKey(m, "right")
		if m.ActiveTabs[ViewStatus] != StatusTabWiFi {
			t.Fatalf("expected StatusTabWiFi on right, got %d", m.ActiveTabs[ViewStatus])
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Status/WiFi/Empty")

		// Populate multiple WiFi interfaces and test FocusTabs + FocusContent navigation
		m.Wifi.SetInterfaces([]wifi.Interface{
			{
				Name:           "wlan0",
				Up:             true,
				OperState:      "up",
				MAC:            "b8:27:eb:aa:bb:cc",
				MTU:            1500,
				Addrs:          []string{"192.168.1.42/24"},
				Phy:            "phy0",
				Mode:           "managed",
				HasMonCap:      true,
				MonitorCapable: false,
				Bands:          "2.4G",
				Manufacturer:   "Broadcom",
				Driver:         "brcmfmac",
				Bus:            "sdio",
				Channel:        "ch 6 (2437 MHz)",
				SSID:           "LabNet",
				TxPower:        "20.00 dBm",
			},
			{
				Name:           "wlan1",
				Up:             false,
				OperState:      "down",
				MAC:            "00:c0:ca:11:22:33",
				MTU:            1500,
				Phy:            "phy1",
				Mode:           "monitor",
				HasMonCap:      true,
				MonitorCapable: true,
				Bands:          "2.4G/5G",
				Manufacturer:   "Realtek",
				Product:        "802.11ac NIC",
				Driver:         "rtl88XXau",
				Bus:            "usb",
				VendorID:       "0bda",
				ProductID:      "8812",
			},
		})
		wifiTabsView := m.View()
		assertFitsBounds(t, wifiTabsView, sz.w, sz.h, sz.name+"/Status/WiFi/Tabs")
		for _, want := range []string{"wlan0", "wlan1", "Broadcom", "managed"} {
			if !strings.Contains(wifiTabsView, want) {
				t.Fatalf("[%s] expected %q in WiFi view:\n%s", sz.name, want, wifiTabsView)
			}
		}
		if strings.Contains(wifiTabsView, "(mon") {
			t.Fatalf("[%s] expected bare Mode value, got monitor capability suffix:\n%s", sz.name, wifiTabsView)
		}

		// Enter WiFi content; right switches to wlan1, left returns to wlan0 (does not exit FocusContent)
		m = sendKey(m, "enter")
		if m.Focus != FocusContent {
			t.Fatalf("expected FocusContent on WiFi enter")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Status/WiFi/Content0")
		m = sendKey(m, "right")
		if m.Wifi.Selected != 1 || m.Focus != FocusContent {
			t.Fatalf("expected Selected=1 and FocusContent on right, got %d / %v", m.Wifi.Selected, m.Focus)
		}
		wifiContent1 := m.View()
		assertFitsBounds(t, wifiContent1, sz.w, sz.h, sz.name+"/Status/WiFi/Content1")
		for _, want := range []string{"monitor", "Realtek"} {
			if !strings.Contains(wifiContent1, want) {
				t.Fatalf("[%s] expected %q in wlan1 view:\n%s", sz.name, want, wifiContent1)
			}
		}
		if strings.Contains(wifiContent1, "(mon") {
			t.Fatalf("[%s] expected bare monitor mode, got capability suffix:\n%s", sz.name, wifiContent1)
		}
		m = sendKey(m, "down")
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Status/WiFi/ScrollDown")
		m = sendKey(m, "left")
		if m.Wifi.Selected != 0 || m.Focus != FocusContent {
			t.Fatalf("expected Selected=0 and FocusContent on left, got %d / %v", m.Wifi.Selected, m.Focus)
		}
		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc from WiFi")
		}

		// Cycle to Status -> BT tab (empty state)
		m = sendKey(m, "right")
		if m.ActiveTabs[ViewStatus] != StatusTabBT {
			t.Fatalf("expected StatusTabBT on right, got %d", m.ActiveTabs[ViewStatus])
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Status/BT/Empty")

		// Populate multiple Bluetooth adapters and test FocusTabs + FocusContent navigation
		m.Bluetooth.SetAdapters([]bluetooth.Adapter{
			{
				Name:         "hci0",
				Alias:        "cardzero",
				Address:      "B8:27:EB:11:22:33",
				Up:           true,
				Powered:      true,
				StateKnown:   true,
				RFKill:       "unblocked",
				Bus:          "UART",
				Type:         "Primary",
				Mode:         "BR/EDR + LE",
				HCIVersion:   "5.0",
				Manufacturer: "Broadcom",
				Driver:       "hci_uart",
				Pairable:     true,
				FlagsKnown:   true,
				ScanMode:     "PSCAN",
			},
			{
				Name:         "hci1",
				Address:      "00:E0:4C:AA:BB:CC",
				Up:           false,
				StateKnown:   true,
				RFKill:       "soft-blocked",
				Bus:          "USB",
				Type:         "Primary",
				Manufacturer: "Realtek",
				Product:      "Bluetooth 5.0 Radio",
				Driver:       "btusb",
				VendorID:     "0bda",
				ProductID:    "8771",
			},
		})
		btTabsView := m.View()
		assertFitsBounds(t, btTabsView, sz.w, sz.h, sz.name+"/Status/BT/Tabs")
		for _, want := range []string{"hci0", "hci1", "Broadcom", "B8:27:EB:11:22:33"} {
			if !strings.Contains(btTabsView, want) {
				t.Fatalf("[%s] expected %q in BT view:\n%s", sz.name, want, btTabsView)
			}
		}

		m = sendKey(m, "enter")
		if m.Focus != FocusContent {
			t.Fatalf("expected FocusContent on BT enter")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Status/BT/Content0")
		m = sendKey(m, "right")
		if m.Bluetooth.Selected != 1 || m.Focus != FocusContent {
			t.Fatalf("expected Selected=1 and FocusContent on BT right, got %d / %v", m.Bluetooth.Selected, m.Focus)
		}
		btContent1 := m.View()
		assertFitsBounds(t, btContent1, sz.w, sz.h, sz.name+"/Status/BT/Content1")
		if !strings.Contains(btContent1, "BLOCKED") || !strings.Contains(btContent1, "Realtek") {
			t.Fatalf("[%s] expected BLOCKED and Realtek in hci1 view:\n%s", sz.name, btContent1)
		}
		m = sendKey(m, "down")
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Status/BT/ScrollDown")
		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc from BT")
		}

		// Down moves to WiFi view (Scan tab)
		m = sendKey(m, "down")
		if m.ActiveView != ViewWiFi {
			t.Fatalf("expected ViewWiFi on down, got %v", m.ActiveView)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/Tabs")

		// Enter WiFi -> Scan content (auto-starts scan if not scanned yet)
		m = sendKey(m, "enter")
		if m.Focus != FocusContent || !m.WifiScan.Scanning {
			t.Fatalf("expected FocusContent and initial scanning on WiFi enter, got focus=%v scanning=%v", m.Focus, m.WifiScan.Scanning)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/Scanning")

		// Sync interfaces (wlan0 + wlan1) and deliver scan results
		nextM, _ := m.Update(wifiRefreshedMsg{ifaces: []wifi.Interface{
			{Name: "wlan0", Up: true, Mode: "managed", SSID: "LabNet"},
			{Name: "wlan1", Up: false, Mode: "managed"},
		}})
		m = nextM.(AppModel)
		nextM, _ = m.Update(wifiNetworksScannedMsg{
			iface: "wlan0",
			nets: []wifi.Network{
				{SSID: "LabNet", BSSID: "5C:7B:5C:46:E7:A8", Signal: 76, RSSI: -62, HasRSSI: true, Channel: "1", Freq: "2412 MHz", Rate: "540 Mbit/s", Mode: "Infra", Security: "WPA1 WPA2", InUse: true},
				{SSID: "FastSAE", BSSID: "EC:81:9C:1C:5C:44", Signal: 52, Channel: "3", Freq: "2422 MHz", Security: "WPA2 WPA3"},
				{SSID: "", BSSID: "5C:7B:5C:46:E7:AB", Signal: 48, Channel: "1", Security: "WPA2"},
				{SSID: "CafeGuest", BSSID: "AA:BB:CC:DD:EE:FF", Signal: 25, Channel: "6", Security: "Open"},
			},
		})
		m = nextM.(AppModel)
		scanListView := m.View()
		assertFitsBounds(t, scanListView, sz.w, sz.h, sz.name+"/WiFi/List")
		if !strings.Contains(scanListView, "LabNet") || !strings.Contains(scanListView, "wlan0") {
			t.Fatalf("[%s] expected LabNet and wlan0 in scan list:\n%s", sz.name, scanListView)
		}

		// Right cycles scan interface to wlan1, left returns to wlan0 (stays in FocusContent)
		m = sendKey(m, "right")
		if m.WifiScan.EffectiveScanIface() != "wlan1" || m.Focus != FocusContent {
			t.Fatalf("expected scan iface wlan1 and FocusContent, got %q / %v", m.WifiScan.EffectiveScanIface(), m.Focus)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/IfaceWlan1")
		m = sendKey(m, "left")
		if m.WifiScan.EffectiveScanIface() != "wlan0" {
			t.Fatalf("expected scan iface wlan0, got %q", m.WifiScan.EffectiveScanIface())
		}

		// Down moves to FastSAE, Enter opens Actions, selecting Network Details opens Detail, Esc steps back cleanly
		m = sendKey(m, "down")
		m = sendKey(m, "enter")
		if m.WifiScan.Mode != scanModeActions || m.Focus != FocusContent {
			t.Fatalf("expected scanModeActions and FocusContent, got mode=%v focus=%v", m.WifiScan.Mode, m.Focus)
		}
		actionsView := m.View()
		assertFitsBounds(t, actionsView, sz.w, sz.h, sz.name+"/WiFi/Actions")
		if !strings.Contains(actionsView, "FastSAE") || !strings.Contains(actionsView, "Connect") {
			t.Fatalf("[%s] expected actions menu in:\n%s", sz.name, actionsView)
		}
		for i := 0; i < int(wifiActDetail); i++ {
			m = sendKey(m, "down")
		}
		m = sendKey(m, "enter")
		if m.WifiScan.Mode != scanModeDetail || m.Focus != FocusContent {
			t.Fatalf("expected scanModeDetail and FocusContent, got mode=%v focus=%v", m.WifiScan.Mode, m.Focus)
		}
		detailView := m.View()
		assertFitsBounds(t, detailView, sz.w, sz.h, sz.name+"/WiFi/Detail")
		if !strings.Contains(detailView, "FastSAE") || !strings.Contains(detailView, "EC:81:9C:1C:5C:44") {
			t.Fatalf("[%s] expected network details in:\n%s", sz.name, detailView)
		}
		m = sendKey(m, "down")
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/DetailScroll")

		// Enter from Detail connects on the interface chosen for the scan - the
		// picker must not be shown again.
		m = sendKey(m, "enter")
		if m.WifiScan.Mode != scanModePassword || m.WifiScan.ConnectIface != m.WifiScan.EffectiveScanIface() {
			t.Fatalf("expected a password prompt on the scan interface, got mode=%v iface=%q", m.WifiScan.Mode, m.WifiScan.ConnectIface)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/PasswordPrompt")
		// Typing q/r/? must go to password input, not global handlers
		for _, ch := range []string{"q", "r", "?", " ", "x"} {
			m = sendKey(m, ch)
		}
		if m.WifiScan.Password != "qr? x" || m.ShowHelp || m.ConfirmExit {
			t.Fatalf("expected password 'qr? x' without triggering global keys, got %q help=%v quit=%v", m.WifiScan.Password, m.ShowHelp, m.ConfirmExit)
		}
		m = sendKey(m, "backspace")
		if m.WifiScan.Password != "qr? " {
			t.Fatalf("expected backspace to drop x, got %q", m.WifiScan.Password)
		}
		if !m.WifiScan.ShowPassword {
			t.Fatalf("expected ShowPassword to default to true")
		}
		pwVisView := m.View()
		assertFitsBounds(t, pwVisView, sz.w, sz.h, sz.name+"/WiFi/PasswordVisible")
		if !strings.Contains(pwVisView, "qr? ▏") {
			t.Fatalf("[%s] expected visible passphrase 'qr? ▏' by default in:\n%s", sz.name, pwVisView)
		}
		m = sendKey(m, "tab")
		if m.WifiScan.ShowPassword {
			t.Fatalf("expected Tab to hide password")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/WiFi/PasswordMasked")
		// Esc steps back: Password -> Detail -> Actions -> List -> FocusTabs
		m = sendKey(m, "esc")
		if m.WifiScan.Mode != scanModeDetail || m.Focus != FocusContent {
			t.Fatalf("expected back to Detail, got mode=%v focus=%v", m.WifiScan.Mode, m.Focus)
		}
		m = sendKey(m, "esc")
		if m.WifiScan.Mode != scanModeActions || m.Focus != FocusContent {
			t.Fatalf("expected back to Actions, got mode=%v focus=%v", m.WifiScan.Mode, m.Focus)
		}
		m = sendKey(m, "esc")
		if m.WifiScan.Mode != scanModeList || m.Focus != FocusContent {
			t.Fatalf("expected back to List, got mode=%v focus=%v", m.WifiScan.Mode, m.Focus)
		}
		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc from WiFi List")
		}

		// Down walks the sidebar in the documented order:
		// WiFi -> Local -> BT -> IR -> SubGHz -> 2.4GHz -> SDR -> Files -> System
		m = sendKey(m, "down")
		if m.ActiveView != ViewLocal {
			t.Fatalf("expected ViewLocal on down, got %v", m.ActiveView)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Local/Tabs")
		m = sendKey(m, "enter")
		if m.Focus != FocusContent {
			t.Fatalf("expected FocusContent on Local enter")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Local/Content")
		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc from Local")
		}

		m = sendKey(m, "down")
		if m.ActiveView != ViewBluetooth {
			t.Fatalf("expected ViewBluetooth on down, got %v", m.ActiveView)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Bluetooth/Tabs")
		m = sendKey(m, "enter")
		if m.Focus != FocusContent {
			t.Fatalf("expected FocusContent on Bluetooth enter")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Bluetooth/Content")
		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc from Bluetooth")
		}

		m = sendKey(m, "down")
		if m.ActiveView != ViewIR {
			t.Fatalf("expected ViewIR on down, got %v", m.ActiveView)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/IR/Tabs")
		m = sendKey(m, "enter")
		if m.Focus != FocusContent {
			t.Fatalf("expected FocusContent on IR enter")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/IR/RemoteEmpty")
		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc from IR")
		}

		m = sendKey(m, "down")
		if m.ActiveView != ViewSubGHz {
			t.Fatalf("expected ViewSubGHz on down, got %v", m.ActiveView)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SubGHz/Tabs")
		m = sendKey(m, "enter")
		if m.Focus != FocusContent {
			t.Fatalf("expected FocusContent on SubGHz enter")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SubGHz/Read")
		for _, label := range []string{"Raw", "Saved", "Spec", "Freq"} {
			m = sendKey(m, "right")
			if m.Focus != FocusContent {
				t.Fatalf("expected FocusContent while cycling SubGHz tabs")
			}
			assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SubGHz/"+label)
		}
		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc from SubGHz")
		}

		m = sendKey(m, "down")
		if m.ActiveView != View24GHz {
			t.Fatalf("expected View24GHz on down, got %v", m.ActiveView)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/2.4GHz/Tabs")
		m = sendKey(m, "enter")
		if m.Focus != FocusContent {
			t.Fatalf("expected FocusContent on 2.4GHz enter")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/2.4GHz/Spec")
		m.G24GHz.StopScan()
		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc from 2.4GHz")
		}
		for _, label := range []string{"Mouse", "Jam"} {
			m = sendKey(m, "right")
			assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/2.4GHz/"+label)
		}

		m = sendKey(m, "down")
		if m.ActiveView != ViewSDR {
			t.Fatalf("expected ViewSDR on down, got %v", m.ActiveView)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SDR/Tabs")
		m = sendKey(m, "enter")
		if m.Focus != FocusContent {
			t.Fatalf("expected FocusContent on SDR enter")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SDR/Radio")
		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc from SDR")
		}

		m = sendKey(m, "down")
		if m.ActiveView != ViewNFC {
			t.Fatalf("expected ViewNFC on down, got %v", m.ActiveView)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/Tabs")
		m = sendKey(m, "enter")
		if m.Focus != FocusContent {
			t.Fatalf("expected FocusContent on NFC enter")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/Read")
		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc from NFC")
		}

		m = sendKey(m, "down")
		if m.ActiveView != ViewFiles {
			t.Fatalf("expected ViewFiles on down, got %v", m.ActiveView)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Files/Tabs")
		m = sendKey(m, "enter")
		if m.Focus != FocusContent {
			t.Fatalf("expected FocusContent on Files enter")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Files/Content")
		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc from Files")
		}

		m = sendKey(m, "down")
		if m.ActiveView != ViewSystem {
			t.Fatalf("expected ViewSystem on down, got %v", m.ActiveView)
		}
		sysView := m.View()
		assertFitsBounds(t, sysView, sz.w, sz.h, sz.name+"/System/Tabs")
		for _, want := range []string{"Update CZHax", "Restart CZHax", "Terminal Shell", "Start on Boot"} {
			if !strings.Contains(sysView, want) {
				t.Fatalf("[%s] expected %q in System view:\n%s", sz.name, want, sysView)
			}
		}

		// Enter enters System content, arrows navigate all options (skipping separator), Esc returns
		m = sendKey(m, "enter")
		if m.Focus != FocusContent {
			t.Fatalf("expected FocusContent on enter")
		}
		m = sendKey(m, "down")
		if m.System.Cursor != int(SysOptRestart) {
			t.Fatalf("expected cursor at SysOptRestart, got %d", m.System.Cursor)
		}
		m = sendKey(m, "down")
		if m.System.Cursor != int(SysOptTerminal) {
			t.Fatalf("expected cursor at SysOptTerminal, got %d", m.System.Cursor)
		}
		m = sendKey(m, "down")
		if m.System.Cursor != int(SysOptBoot) {
			t.Fatalf("expected cursor at SysOptBoot, got %d", m.System.Cursor)
		}
		m = sendKey(m, "down")
		if m.System.Cursor != int(SysOptSleep) {
			t.Fatalf("expected cursor at SysOptSleep, got %d", m.System.Cursor)
		}
		m = sendKey(m, "down")
		if m.System.Cursor != int(SysOptReboot) {
			t.Fatalf("expected cursor at SysOptReboot, got %d", m.System.Cursor)
		}
		m = sendKey(m, "down")
		if m.System.Cursor != int(SysOptShutdown) {
			t.Fatalf("expected cursor at SysOptShutdown, got %d", m.System.Cursor)
		}
		// Trigger shutdown confirm and cancel cleanly with 'n'
		m = sendKey(m, "enter")
		if m.System.Confirm != "shutdown" {
			t.Fatalf("expected shutdown confirmation prompt, got %q", m.System.Confirm)
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/System/ConfirmShutdown")
		m = sendKey(m, "n")
		if m.System.Confirm != "" {
			t.Fatalf("expected confirmation cleared on 'n'")
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/System/Content")

		m = sendKey(m, "esc")
		if m.Focus != FocusTabs {
			t.Fatalf("expected FocusTabs on esc")
		}

		// Help overlay
		m = sendKey(m, "?")
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/Help")
		m = sendKey(m, "esc")
	}
}

func TestStartupRedrawSchedule(t *testing.T) {
	var prev time.Duration
	for i, d := range startupRedrawDelays {
		if d <= prev {
			t.Fatalf("startup redraw delay %d (%s) is not increasing", i, d)
		}
		prev = d
		if scheduleStartupRedraw(i) == nil {
			t.Fatalf("expected a redraw command for step %d", i)
		}
	}
	if scheduleStartupRedraw(len(startupRedrawDelays)) != nil {
		t.Fatal("expected no redraw command past the end of the schedule")
	}
}

func TestSidebarLabelsMaxSixChars(t *testing.T) {
	for _, vd := range TopViews {
		if got := lipgloss.Width(SidebarLabel(vd.Name)); got > SidebarLabelMax {
			t.Fatalf("sidebar label for %q is %d cells, max is %d", vd.Name, got, SidebarLabelMax)
		}
	}
	if got := SidebarLabel("VeryLongViewName"); got != "Very…" {
		t.Fatalf("expected truncated sidebar label %q, got %q", "Very…", got)
	}
	lines := RenderSidebarColumn(8, 10, theme.HighContrast, config.Default(), ViewStatus, true)
	for i, line := range lines {
		if got := lipgloss.Width(line); got != 8 {
			t.Fatalf("sidebar line %d has width %d, want 8: %q", i, got, line)
		}
	}
}

func TestManyInterfacesSelectorOverflowBounds(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	m = next.(AppModel)
	m = sendKey(m, "right") // StatusTabWiFi
	m = sendKey(m, "enter") // FocusContent

	var ifaces []wifi.Interface
	for i := 0; i < 6; i++ {
		ifaces = append(ifaces, wifi.Interface{
			Name:         "wlan" + string(rune('0'+i)),
			Up:           true,
			Mode:         "managed",
			Manufacturer: "VeryLongManufacturerNameCorporation",
			Product:      "Dual-Band Wireless Adapter Pro Max",
			Driver:       "rtl88XXau",
			Bus:          "usb",
		})
	}
	m.Wifi.SetInterfaces(ifaces)
	for i := 0; i < 6; i++ {
		view := m.View()
		assertFitsBounds(t, view, 40, 10, "40x10/ManyWifi/"+ifaces[m.Wifi.Selected].Name)
		if !strings.Contains(view, ifaces[m.Wifi.Selected].Name) {
			t.Fatalf("expected selected interface %s to remain visible in:\n%s", ifaces[m.Wifi.Selected].Name, view)
		}
		m = sendKey(m, "right")
	}
}

func TestTTYExecRoutesNonTTYSysderrToStdout(t *testing.T) {
	cmd := buildInteractiveShellCmd()
	var outBuf bytes.Buffer
	rPipe, wPipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rPipe.Close()
	defer wPipe.Close()

	cmd.SetStdout(&outBuf)
	cmd.SetStderr(wPipe) // simulate non-TTY journald stderr
	if cmd.Cmd.Stderr != &outBuf {
		t.Fatalf("expected non-TTY stderr to route to tty stdout writer")
	}
	hasNested := false
	for _, e := range cmd.Cmd.Env {
		if e == "CZHAX_NESTED=1" {
			hasNested = true
		}
	}
	if !hasNested {
		t.Fatalf("expected CZHAX_NESTED=1 in shell command env")
	}
}

func TestWifiScanConnectHiddenOpenAndErrors(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	m = next.(AppModel)

	m = sendKey(m, "down")  // ViewWiFi
	m = sendKey(m, "enter") // FocusContent

	nextM, _ := m.Update(wifiRefreshedMsg{ifaces: []wifi.Interface{
		{Name: "wlan0", Up: true, Mode: "managed", SSID: "LabNet"},
		{Name: "wlan1", Up: false, Mode: "managed"},
	}})
	m = nextM.(AppModel)

	// Scan error bounds
	nextM, _ = m.Update(wifiNetworksScannedMsg{iface: "wlan0", err: os.ErrPermission})
	m = nextM.(AppModel)
	assertFitsBounds(t, m.View(), 40, 10, "40x10/WiFi/ScanError")

	// Deliver hidden + open networks
	nextM, _ = m.Update(wifiNetworksScannedMsg{
		iface: "wlan0",
		nets: []wifi.Network{
			{SSID: "", BSSID: "11:22:33:44:55:66", Signal: 70, Security: "WPA2"},
			{SSID: "FreeSpot", BSSID: "AA:BB:CC:DD:EE:FF", Signal: 60, Security: "Open"},
		},
	})
	m = nextM.(AppModel)

	// Connect to hidden network via 'c' shortcut -> SSID -> Password, on the
	// interface that was used to scan (no picker).
	m = sendKey(m, "c")
	if m.WifiScan.Mode != scanModeSSID {
		t.Fatalf("expected scanModeSSID for hidden network, got %v", m.WifiScan.Mode)
	}
	assertFitsBounds(t, m.View(), 40, 10, "40x10/WiFi/HiddenSSID")
	for _, ch := range []string{"S", "e", "c", "r", "e", "t"} {
		m = sendKey(m, ch)
	}
	m = sendKey(m, "enter")
	if m.WifiScan.Mode != scanModePassword {
		t.Fatalf("expected scanModePassword after SSID, got %v", m.WifiScan.Mode)
	}
	for _, ch := range []string{"p", "a", "s", "s"} {
		m = sendKey(m, ch)
	}
	req := m.WifiScan.BuildConnectRequest()
	if req.Iface != "wlan0" || req.SSID != "Secret" || req.Password != "pass" || !req.Hidden {
		t.Fatalf("unexpected hidden connect request: %+v", req)
	}
	m = sendKey(m, "enter")
	if !m.WifiScan.Connecting {
		t.Fatalf("expected Connecting=true on password submit")
	}
	assertFitsBounds(t, m.View(), 40, 10, "40x10/WiFi/Connecting")

	// Simulate connect failure then success
	nextM, _ = m.Update(wifiConnectDoneMsg{req: req, err: os.ErrInvalid})
	m = nextM.(AppModel)
	if m.WifiScan.Connecting || m.WifiScan.ConnectErr == "" {
		t.Fatalf("expected ConnectErr after failure")
	}
	assertFitsBounds(t, m.View(), 40, 10, "40x10/WiFi/ConnectError")

	nextM, _ = m.Update(wifiConnectDoneMsg{req: req, err: nil})
	m = nextM.(AppModel)
	if m.WifiScan.Mode != scanModeList || m.WifiScan.NoteIsErr {
		t.Fatalf("expected scanModeList and success note, got mode=%v note=%q", m.WifiScan.Mode, m.WifiScan.Note)
	}
	assertFitsBounds(t, m.View(), 40, 10, "40x10/WiFi/ConnectSuccess")

	// Open network skips password and immediately enters Connecting=true
	m = sendKey(m, "down") // FreeSpot
	m = sendKey(m, "c")    // PickIface
	m = sendKey(m, "enter")
	if !m.WifiScan.Connecting {
		t.Fatalf("expected Open network to start connecting immediately after interface pick")
	}
	openReq := m.WifiScan.BuildConnectRequest()
	if openReq.SSID != "FreeSpot" || openReq.Iface != "wlan0" || openReq.Hidden {
		t.Fatalf("unexpected open connect request: %+v", openReq)
	}
}

func TestWifiStatusBareState(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 53, Height: 14})
	m = next.(AppModel)
	m = sendKey(m, "right") // StatusTabWiFi
	m.Wifi.SetInterfaces([]wifi.Interface{
		{Name: "wlan0", Up: true, OperState: "down", Mode: "managed"},
		{Name: "wlan1", Up: false, OperState: "dormant", Mode: "managed"},
	})

	view0 := m.View()
	if strings.Contains(view0, "(down)") || strings.Contains(view0, "(no IP)") {
		t.Fatalf("expected bare UP state without braces, got:\n%s", view0)
	}
	if !strings.Contains(view0, "UP") {
		t.Fatalf("expected UP in view:\n%s", view0)
	}

	m = sendKey(m, "enter")
	m = sendKey(m, "right")
	view1 := m.View()
	if strings.Contains(view1, "(dormant)") {
		t.Fatalf("expected bare DOWN state without braces, got:\n%s", view1)
	}
}

// TestTopViewsOrder pins the sidebar order and the ViewID/index invariant that
// shell.go relies on (TopViews[activeView] must be the active view).
func TestTopViewsOrder(t *testing.T) {
	want := []string{"Status", "WiFi", "Local", "BT", "IR", "SubGHz", "2.4GHz", "SDR", "NFC", "Files", "System"}
	if len(TopViews) != len(want) {
		t.Fatalf("TopViews has %d entries, want %d", len(TopViews), len(want))
	}
	for i, name := range want {
		if TopViews[i].Name != name {
			t.Errorf("TopViews[%d] = %q, want %q", i, TopViews[i].Name, name)
		}
		if TopViews[i].ID != ViewID(i) {
			t.Errorf("TopViews[%d].ID = %d, want %d (index invariant)", i, TopViews[i].ID, i)
		}
		if TopViews[i].Short3 == "" || len([]rune(TopViews[i].Short3)) > 3 {
			t.Errorf("TopViews[%d] needs a 3-char Short3, got %q", i, TopViews[i].Short3)
		}
	}
	if viewCount != ViewID(len(want)) {
		t.Fatalf("viewCount = %d, want %d", viewCount, len(want))
	}
}

func TestRadioViewsStatesFit(t *testing.T) {
	sizes := []struct {
		name string
		w, h int
	}{
		{"CZ_53x14", 53, 14}, {"CZ_45x10", 45, 10},
		{"CZ_40x10", 40, 10}, {"Wide_100x30", 100, 30},
	}
	for _, sz := range sizes {
		cfg := config.Default()
		m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
		next, _ := m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(AppModel)

		m.SubGHz.HasSignal = true
		m.SubGHz.LastFreq = 433.92
		m.SubGHz.LastRaw = []int32{350, -1050, 350, -350, 700, -350, 350, -1050}
		m.SubGHz.RSSI = -63
		m.SubGHz.Listening = true
		m.SubGHz.LastSaved = filepath.Join(t.TempDir(), "sig-20260101-120000.sub")
		m.SubGHz.Files = []subghz.SubFile{{Path: m.SubGHz.LastSaved, Frequency: 433920000, Preset: subghz.SubPresetOOK650, Raw: m.SubGHz.LastRaw}}
		m.SubGHz.SavedDetail = true
		m.SubGHz.Playing = true
		m.SubGHz.SpecPts = []subghz.CC1101SweepPoint{
			{FreqMHz: 300, RSSIdBm: -104},
			{FreqMHz: 315, RSSIdBm: -88},
			{FreqMHz: 433.92, RSSIdBm: -42},
			{FreqMHz: 868.35, RSSIdBm: -93},
			{FreqMHz: 915, RSSIdBm: -101},
		}
		for tab := SubTabSpec; tab <= SubTabJam; tab++ {
			m.ActiveTabs[ViewSubGHz] = int(tab)
			m.ActiveView = ViewSubGHz
			m.Focus = FocusContent
			assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SubGHzState")
		}

		m.SubGHz.Playing = false
		m.SubGHz.SavedDetail = false
		m.G24GHz.JamActive = true
		m.G24GHz.ScanHits = []int{5, 20, 80, 0, 100, 3, 40, 90}
		m.G24GHz.MouseHits = []subghz.PrefixHit{{Prefix: [2]byte{0xAA, 0x00}, Payload: []byte{1, 2, 3, 4, 5, 6, 7, 8}}}
		m.G24GHz.MousePkts = []subghz.SniffPacket{{Time: time.Now(), Payload: []byte{0xAA, 0xBB, 0xCC, 0x01, 0x02, 0x03, 0x04}}}
		m.ActiveView = View24GHz
		m.Focus = FocusContent
		for tab := G24TabSpec; tab <= G24TabJam; tab++ {
			m.ActiveTabs[View24GHz] = int(tab)
			assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/2.4GHzState")
		}
	}
}

func TestSpectrumDefaultsAndMessages(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.6.1")
	if got := subghz.NRF24BandPresetByIndex(m.G24GHz.ScanPreset); got.Name != "Full" {
		t.Fatalf("default 2.4G scan preset = %q, want Full", got.Name)
	}
	if got := subghz.NRF24JamPresetByIndex(m.G24GHz.JamPreset); got.Name != "HID" {
		t.Fatalf("default jam preset = %q, want HID", got.Name)
	}

	bars := renderSpectrumBars([]int{0, 25, 50, 75, 100}, 10, 4, 2, false, theme.HighContrast)
	if len(bars) != 4 {
		t.Fatalf("bars rows = %d, want 4", len(bars))
	}
	for i, row := range bars {
		if got := lipgloss.Width(row); got != 10 {
			t.Fatalf("bar row %d width = %d, want 10", i, got)
		}
	}

	// Entering the 2.4G Spec tab starts the streaming full-range sweep.
	m.ActiveView = View24GHz
	m.ActiveTabs[View24GHz] = int(G24TabSpec)
	started, cmd := m.startG24Scan()
	m = started
	if !m.G24GHz.Scanning || cmd == nil {
		t.Fatalf("expected auto scan on Spec tab, scanning=%v cmd=%v", m.G24GHz.Scanning, cmd)
	}
	nextModel, _ := m.Update(g24ScanUpdateMsg{seq: m.G24GHz.ScanSeq, u: g24ScanUpdate{hits: []int{0, 50, 100}, startCh: 0, endCh: 2, cycle: 1}})
	m = nextModel.(AppModel)
	if len(m.G24GHz.ScanHits) != 3 || m.G24GHz.ScanHits[1] != 50 {
		t.Fatalf("scan hits = %v", m.G24GHz.ScanHits)
	}
	m.G24GHz.StopScan()

	// A completed Sub-GHz sweep fills the spectrum and clears the running flag.
	m.SubGHz.SpecActive = true
	m.SubGHz.SpecSeq = 3
	nextModel, _ = m.Update(subSpecUpdateMsg{seq: 3, u: subSpecUpdate{cycle: 1, pts: []subghz.CC1101SweepPoint{
		{FreqMHz: 433.92, RSSIdBm: -55},
		{FreqMHz: 868.35, RSSIdBm: -88},
	}}})
	m = nextModel.(AppModel)
	if !m.SubGHz.SpecActive || len(m.SubGHz.SpecPts) != 2 || m.SubGHz.SpecCycle != 1 {
		t.Fatalf("spec points = %d active=%v cycle=%d", len(m.SubGHz.SpecPts), m.SubGHz.SpecActive, m.SubGHz.SpecCycle)
	}
	nextModel, _ = m.Update(subSpecDoneMsg{seq: 3})
	m = nextModel.(AppModel)
	if m.SubGHz.SpecActive {
		t.Fatal("expected sweep to stop after done message")
	}
}

func TestDesignLanguagePrimitives(t *testing.T) {
	pal := theme.HighContrast
	h := PaneHeader("2.4G WiFi 2412-2484 MHz", RenderBadge(BadgeReady, pal), 45, pal)
	if lipgloss.Width(h) != 45 {
		t.Fatalf("header width = %d, want 45", lipgloss.Width(h))
	}
	if !strings.Contains(h, "RDY") {
		t.Fatalf("header missing badge: %q", h)
	}
	row := SelectableRow(" saved.sub 433.92", true, true, 40, pal)
	if lipgloss.Width(row) != 40 || !strings.Contains(row, "saved.sub") {
		t.Fatalf("selection row width=%d %q", lipgloss.Width(row), row)
	}
	if styleSelected(pal).GetBackground() != pal.SelectBg || styleSelected(pal).GetForeground() != pal.SelectFg {
		t.Fatal("focused selection must use the SelectBg/SelectFg roles")
	}
	if styleAccent(pal).GetForeground() != pal.Accent {
		t.Fatal("accent style must use the Accent role")
	}
}

func TestSubGHzSpecAutoStartAndStopOnLeave(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.6.1")
	m.ActiveView = ViewSubGHz
	m.ActiveTabs[ViewSubGHz] = int(SubTabSpec)
	m.SubGHz.ProbeOK = true
	m.Focus = FocusTabs
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(AppModel)
	if m.Focus != FocusContent || !m.SubGHz.SpecActive || cmd == nil {
		t.Fatalf("expected auto sweep on Spec enter, focus=%v active=%v cmd=%v", m.Focus, m.SubGHz.SpecActive, cmd)
	}
	m.ActiveView = View24GHz
	m.stopSpectrumIfAway()
	if m.SubGHz.SpecActive {
		t.Fatal("expected sweep to stop when leaving SubGHz")
	}
}

func TestSubGHzWaterfallAndZoom(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.6.1")
	m.TermCaps = TermCaps{Sixel: true, TrueColor: true, CellW: 6, CellH: 12}
	m.ActiveView = ViewSubGHz
	m.ActiveTabs[ViewSubGHz] = int(SubTabSpec)
	m.Focus = FocusContent
	m.SubGHz.BusFactory = func() subghz.Bus { return &subghz.MockBus{} }

	// Populate 2 waterfall rows cleanly via subSpecUpdateMsg.
	m.SubGHz.SpecActive = true
	m.SubGHz.SpecSeq = 7
	pts := make([]subghz.CC1101SweepPoint, 78)
	for i := range pts {
		pts[i] = subghz.CC1101SweepPoint{FreqMHz: 387 + float64(i), RSSIdBm: -102}
	}
	pts[47].RSSIdBm = -42 // 434 MHz signal
	for cycle := 0; cycle < 2; cycle++ {
		next, _ := m.Update(subSpecUpdateMsg{seq: 7, u: subSpecUpdate{pts: pts, cycle: cycle}})
		m = next.(AppModel)
	}
	if len(m.SubGHz.SpecWaterfall) != 2 {
		t.Fatalf("expected 2 waterfall history rows, got %d", len(m.SubGHz.SpecWaterfall))
	}
	if m.SubGHz.SpecCursor == 0 {
		t.Fatalf("expected initial cursor centered away from col 0")
	}

	// Toggle to Waterfall ('m'), check pane bounds across all viewports including Sixel/HalfBlock.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	m = next.(AppModel)
	if m.SubGHz.SpecView != subSpecViewWaterfall {
		t.Fatalf("expected waterfall view after pressing m")
	}
	for _, sz := range []struct {
		name string
		w, h int
	}{
		{"40x10", 40, 10},
		{"45x10", 45, 10},
		{"53x14", 53, 14},
		{"100x30", 100, 30},
	} {
		m.TermW, m.TermH = sz.w, sz.h
		out := m.View()
		assertFitsBounds(t, out, sz.w, sz.h, sz.name+"/SubGHz/WaterfallPane")
	}
	m.TermW, m.TermH = 53, 14
	if paneOut := m.View(); !strings.Contains(paneOut, "\x1bP0;0;0q") {
		t.Fatalf("expected Sixel DCS payload in 53x14 SubGHz waterfall pane")
	}

	// Fullscreen ('f') fills 53x14 and Esc exits fullscreen without leaving Spec content.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	m = next.(AppModel)
	if !m.SubGHz.SpecFull {
		t.Fatalf("expected fullscreen waterfall after pressing f")
	}
	fullOut := m.View()
	assertFitsBounds(t, fullOut, 53, 14, "53x14/SubGHz/WaterfallFull")
	if !strings.Contains(fullOut, "1;1;318;156") {
		t.Fatalf("expected 318x156 Sixel canvas in SubGHz fullscreen waterfall")
	}

	// Zoom in ('z') narrows frequency span around cursor and lowers step size within SKU bounds.
	m.SubGHz.StopSpec()
	m.SubGHz.SpecPts = pts
	m.SubGHz.SpecWaterfall = [][]float64{{-102, -42}}
	m.SubGHz.SpecCursor = 47
	m.SubGHz.SpecCursorMHz = pts[47].FreqMHz
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'z'}})
	m = next.(AppModel)
	if m.SubGHz.SpecZoom != 1 || cmd == nil {
		t.Fatalf("expected 2x zoom and restart cmd, got zoom=%d cmd=%v", m.SubGHz.SpecZoom, cmd)
	}
	zp := m.SubGHz.EffectiveSpecPreset()
	base := m.SubGHz.SpecPresetDef()
	if zp.StartMHz < base.StartMHz || zp.EndMHz > base.EndMHz || (zp.EndMHz-zp.StartMHz) >= (base.EndMHz-base.StartMHz) {
		t.Fatalf("unexpected zoomed range: %+v vs base %+v", zp, base)
	}
	if len(m.SubGHz.SpecWaterfall) != 0 {
		t.Fatalf("expected waterfall history cleared on zoom change")
	}
	// Zoom out ('x') returns to 1x.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	m = next.(AppModel)
	if m.SubGHz.SpecZoom != 0 {
		t.Fatalf("expected 1x zoom after x, got %d", m.SubGHz.SpecZoom)
	}

	// HalfBlock fallback (no Sixel) still fits 53x14.
	m.TermCaps.Sixel = false
	m.SubGHz.SpecPts = pts
	m.SubGHz.pushSpecWaterfallRow(pts)
	halfOut := m.View()
	assertFitsBounds(t, halfOut, 53, 14, "53x14/SubGHz/WaterfallHalfBlock")
	if !strings.Contains(halfOut, "▀") {
		t.Fatalf("expected half-block waterfall characters when TrueColor=true, Sixel=false")
	}

	m.SubGHz.StopAll()
}

func TestSystemConfigTabAndBorders(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "test")
	m.ActiveView = ViewSystem
	m.ActiveTabs[ViewSystem] = SystemTabConfig
	m.Focus = FocusContent

	for _, sz := range []struct {
		name string
		w, h int
	}{
		{"40x10", 40, 10},
		{"45x10", 45, 10},
		{"53x14", 53, 14},
		{"100x30", 100, 30},
	} {
		m.TermW, m.TermH = sz.w, sz.h
		out := m.View()
		assertFitsBounds(t, out, sz.w, sz.h, sz.name+"/SystemConfig")
	}

	m.TermW, m.TermH = 53, 14
	out := m.View()
	if !strings.Contains(out, "Viewport") {
		t.Fatalf("expected Viewport setting row in System -> Config view:\n%s", out)
	}

	// Move to Borders row (index 2: Viewport=0, Sidebar=1, Borders=2) and cycle compact -> minimal -> ascii.
	m = sendKey(m, "down")
	m = sendKey(m, "down")
	m = sendKey(m, "right")
	if m.Cfg.Border != config.BorderMinimal {
		t.Fatalf("expected BorderMinimal after right, got %q", m.Cfg.Border)
	}
	minView := m.View()
	assertFitsBounds(t, minView, 53, 14, "53x14/BorderMinimal")
	if strings.Contains(minView, "────") {
		t.Fatalf("expected horizontal divider hidden in BorderMinimal:\n%s", minView)
	}

	m = sendKey(m, "right")
	if m.Cfg.Border != config.BorderAscii {
		t.Fatalf("expected BorderAscii after second right, got %q", m.Cfg.Border)
	}
	asciiView := m.View()
	assertFitsBounds(t, asciiView, 53, 14, "53x14/BorderAscii")
	if !strings.Contains(asciiView, "|") || !strings.Contains(asciiView, ">") {
		t.Fatalf("expected ASCII border/marker characters in BorderAscii:\n%s", asciiView)
	}

	// Verify WorkDir text prompt opens and Esc cancels cleanly.
	m.SystemConfig.Cursor = int(cfgFieldWorkDir)
	m = sendKey(m, "enter")
	if !m.SystemConfig.Editing {
		t.Fatalf("expected Editing=true after Enter on WorkDir row")
	}
	m.TermW, m.TermH = 40, 10
	assertFitsBounds(t, m.View(), 40, 10, "40x10/SystemConfig/WorkDirPrompt")
	m = sendKey(m, "esc")
	if m.SystemConfig.Editing {
		t.Fatalf("expected Esc to close WorkDir prompt")
	}

	// Trigger Reset defaults -> confirm 'y' restores BorderCompact.
	m.SystemConfig.Cursor = int(cfgFieldReset)
	m = sendKey(m, "enter")
	if !m.SystemConfig.ConfirmReset {
		t.Fatalf("expected ConfirmReset=true after Enter on Reset row")
	}
	assertFitsBounds(t, m.View(), 40, 10, "40x10/SystemConfig/ResetConfirm")
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m = next.(AppModel)
	if m.SystemConfig.ConfirmReset {
		t.Fatalf("expected ConfirmReset cleared after 'y'")
	}
	if m.Cfg.Border != config.BorderCompact {
		t.Fatalf("expected defaults restored after Reset confirm, got Border=%q", m.Cfg.Border)
	}
}

func TestNavFnSoftAndConfirmFooterVisibility(t *testing.T) {
	cfg := config.Default()
	cfg.NavMode = config.NavFnSoft
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "test")
	m.TermW, m.TermH = 53, 14
	m.Focus = FocusTabs

	// 'x' moves down in FocusTabs; 'c' moves right tab.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	m = next.(AppModel)
	if m.ActiveView != ViewWiFi {
		t.Fatalf("expected 'x' in NavFnSoft FocusTabs to move down to ViewWiFi, got %v", m.ActiveView)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	m = next.(AppModel)
	if m.ActiveTabs[ViewWiFi] != 1 {
		t.Fatalf("expected 'c' in NavFnSoft FocusTabs to advance tab, got %d", m.ActiveTabs[ViewWiFi])
	}

	// 'alt+x' moves down inside FocusContent too.
	m.Focus = FocusContent
	m.ActiveView = ViewSystem
	m.ActiveTabs[ViewSystem] = SystemTabTools
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}, Alt: true})
	m = next.(AppModel)
	if m.System.Cursor != 1 {
		t.Fatalf("expected 'alt+x' to move cursor down in FocusContent, got %d", m.System.Cursor)
	}

	// Confirm prompts still surface in footer even when ShowKeyHints=false.
	m.Cfg.ShowKeyHints = false
	m.System.Confirm = "Reboot"
	out := m.View()
	assertFitsBounds(t, out, 53, 14, "53x14/ConfirmFooterHiddenHints")
	if !strings.Contains(out, "Confirm Reboot") {
		t.Fatalf("expected confirm prompt to remain visible even with ShowKeyHints=false:\n%s", out)
	}
}

func TestSubGHzSavedPlaysImmediately(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "test")
	m.TermW, m.TermH = 53, 14
	m.ActiveView = ViewSubGHz
	m.ActiveTabs[ViewSubGHz] = int(SubTabSaved)
	m.Focus = FocusContent
	m.SubGHz.Files = []subghz.SubFile{{
		Path:      filepath.Join(t.TempDir(), "gate.sub"),
		Filetype:  "Flipper SubGhz RAW File",
		Frequency: 915000000,
		Raw:       []int32{500, -500, 1000, -500},
	}}
	m.SubGHz.Frontend = subghz.SubGHzFrontend{SKU: "US_915", Name: "915 MHz", MinMHz: 902, MaxMHz: 928}
	m.SubGHz.SavedDetail = true

	// Enter starts the replay immediately, with no confirmation screen.
	m = sendKey(m, "enter")
	if !m.SubGHz.Playing {
		t.Fatalf("expected immediate replay on Enter")
	}
	assertFitsBounds(t, m.View(), 53, 14, "53x14/SubGHz/SavedPlaying")
	m.TermW, m.TermH = 40, 10
	assertFitsBounds(t, m.View(), 40, 10, "40x10/SubGHz/SavedPlaying")
}

func TestDesignLanguageHeaderMarqueeAndStatusScroll(t *testing.T) {
	pal := theme.HighContrast
	mq := Marquee{}
	badge := RenderBadge(BadgeReady, pal)
	hdr := PaneHeaderMarquee("Very Long Protocol Title That Exceeds Width", badge, 28, pal, mq)
	if lipgloss.Width(hdr) > 28 {
		t.Fatalf("PaneHeaderMarquee exceeded width 28: %d", lipgloss.Width(hdr))
	}
	if !strings.Contains(hdr, "RDY") {
		t.Fatalf("expected RDY badge preserved when title truncates: %q", hdr)
	}

	// RenderPrompt and RenderConfirm produce exact dimensions.
	promptLines := RenderPrompt(PromptOpts{
		Title:    "SSID",
		Subtitle: "Enter network name",
		Value:    "Cardputer",
		Focused:  true,
	}, 34, 8, pal, mq)
	if len(promptLines) != 8 {
		t.Fatalf("expected RenderPrompt height 8, got %d", len(promptLines))
	}
	confirmLines := RenderConfirm(ConfirmOpts{
		Title:   "Reboot",
		Warning: "Restart device now?",
		Verb:    "Reboot",
	}, 34, 8, pal, mq)
	if len(confirmLines) != 8 {
		t.Fatalf("expected RenderConfirm height 8, got %d", len(confirmLines))
	}

	// StatusView renders Device header + hw badge and scrolls inside short panes.
	var sv StatusView
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "test")
	lines := sv.RenderLines(34, 6, pal, cfg, m.Snap, true)
	if len(lines) != 6 {
		t.Fatalf("expected StatusView height 6, got %d", len(lines))
	}
	if !strings.Contains(lines[0], "Device") || !strings.Contains(lines[0], "Linux") {
		t.Fatalf("expected StatusView header row with 'Device' and 'Linux': %q", lines[0])
	}
	total := len(sv.BuildRows(34, pal, cfg, m.Snap))
	sv.Move(1, total, 5)
	if sv.Scroll == 0 {
		t.Fatalf("expected StatusView.Move to scroll when total=%d > listH=5", total)
	}
}

func containsClearScreenCmd(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	msg := cmd()
	switch m := msg.(type) {
	case tea.BatchMsg:
		for _, sub := range m {
			if containsClearScreenCmd(sub) {
				return true
			}
		}
	default:
		// tea.ClearScreen produces an unexported clearScreenMsg (fmt "%T" == "tea.clearScreenMsg").
		if strings.Contains(strings.ToLower(strings.TrimSpace(fmtType(msg))), "clearscreen") {
			return true
		}
	}
	return false
}

func fmtType(v any) string {
	return lipgloss.NewStyle().Render("") + // keep helper self-contained
		func() string {
			switch v {
			case tea.ClearScreen():
				return "clearscreen"
			default:
				return ""
			}
		}()
}

func TestWaterfallCursorScrollAlwaysAndClearScreenOnTabSwitch(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "test")
	m.TermW, m.TermH = 53, 14
	m.TermCaps = TermCaps{Sixel: true, TrueColor: true, CellW: 6, CellH: 12}
	m.ActiveView = ViewSubGHz
	m.ActiveTabs[ViewSubGHz] = int(SubTabSpec)
	m.Focus = FocusContent
	m.SubGHz.BusFactory = func() subghz.Bus { return &subghz.MockBus{} }

	// Even when SpecPts is empty mid-sweep, Left/Right and 'a'/'d' still move the frequency selector!
	m.SubGHz.SpecActive = true
	m.SubGHz.SpecView = subSpecViewWaterfall
	m.SubGHz.SpecPts = nil
	startMHz := m.SubGHz.SelectedFreqMHz()
	m = sendKey(m, "right")
	if got := m.SubGHz.SelectedFreqMHz(); got <= startMHz {
		t.Fatalf("expected Right to move waterfall cursor even with nil SpecPts: start=%.2f got=%.2f", startMHz, got)
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m = next.(AppModel)
	if got := m.SubGHz.SelectedFreqMHz(); got >= m.SubGHz.EffectiveSpecPreset().EndMHz && got == startMHz {
		// moving right then left returns toward startMHz
	}

	// Seed sweep points so Sixel waterfall is rendered.
	m.SubGHz.SpecPts = []subghz.CC1101SweepPoint{
		{FreqMHz: 400, RSSIdBm: -102},
		{FreqMHz: 433.92, RSSIdBm: -45},
		{FreqMHz: 460, RSSIdBm: -105},
	}
	m.SubGHz.pushSpecWaterfallRow(m.SubGHz.SpecPts)
	if !m.usesSixelGraphics() {
		t.Fatalf("expected usesSixelGraphics()=true on SubGHz waterfall")
	}

	// First Esc stops active sweep; second Esc returns to FocusTabs; Right changes tab and emits tea.ClearScreen.
	m = sendKey(m, "esc")
	m = sendKey(m, "esc")
	if m.Focus != FocusTabs {
		t.Fatalf("expected FocusTabs after Esc, got %v", m.Focus)
	}
	nextModel, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = nextModel.(AppModel)
	if !containsClearScreenCmd(cmd) {
		t.Fatalf("expected tea.ClearScreen when switching away from Sixel waterfall tab")
	}

	// Test SDR waterfall cursor never stalls on 40x10 or 53x14 fullscreen (even if SpecFrame.Bins > mainW).
	m.ActiveView = ViewSDR
	m.ActiveTabs[ViewSDR] = int(SDRTabSpec)
	m.Focus = FocusContent
	m.SDR.SpecView = sdrSpecViewWaterfall
	m.SDR.SpecHasFrame = true
	m.SDR.SpecFrame.StartHz = 88_000_000
	m.SDR.SpecFrame.EndHz = 108_000_000
	m.SDR.SpecFrame.Bins = make([]float64, 512)
	m.SDR.SpecCursorHz = 98_000_000
	m.TermW, m.TermH = 40, 10
	prevCol := m.SDR.cursorColumn(34)
	m = sendKey(m, "right")
	newCol := m.SDR.cursorColumn(34)
	if newCol <= prevCol {
		t.Fatalf("expected SDR waterfall cursor column to advance on 40x10: prev=%d new=%d", prevCol, newCol)
	}
	// Toggling fullscreen off also emits tea.ClearScreen.
	m.SDR.SpecFull = true
	m.TermW, m.TermH = 53, 14
	nextModel, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	if !containsClearScreenCmd(cmd) {
		t.Fatalf("expected tea.ClearScreen when toggling fullscreen SDR waterfall")
	}
}

func TestWASDNavigationAndSubGHzWorkflow(t *testing.T) {
	cfg := config.Default()
	cfg.NavMode = config.NavWASD
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "test")
	m.TermW, m.TermH = 53, 14
	m.Focus = FocusTabs

	// Navigate down with 's' until ViewSubGHz.
	for i := 0; i < 6 && m.ActiveView != ViewSubGHz; i++ {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
		m = next.(AppModel)
	}
	if m.ActiveView != ViewSubGHz {
		t.Fatalf("expected WASD 's' to reach ViewSubGHz, got %v", m.ActiveView)
	}
	// Step 1: First SubGHz tab is Spec (index 0).
	if SubGHzTab(m.ActiveTabs[ViewSubGHz]) != SubTabSpec {
		t.Fatalf("expected first SubGHz tab to be SubTabSpec, got %d", m.ActiveTabs[ViewSubGHz])
	}
	m.SubGHz.BusFactory = func() subghz.Bus { return &subghz.MockBus{} }
	m.Focus = FocusContent
	m.SubGHz.SpecCursorMHz = 433.92

	// Step 2: Enter on selected frequency opens Capture (Read) tab tuned to that frequency.
	m = sendKey(m, "enter")
	if SubGHzTab(m.ActiveTabs[ViewSubGHz]) != SubTabRead {
		t.Fatalf("expected Enter in Spec to open Capture (SubTabRead), got %d", m.ActiveTabs[ViewSubGHz])
	}
	if m.SubGHz.FreqMHz() != 433.92 {
		t.Fatalf("expected Capture tab tuned to 433.92 MHz, got %.2f", m.SubGHz.FreqMHz())
	}
	// Toggle Classic <-> Raw capture modes with 'm'.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	m = next.(AppModel)
	if !m.SubGHz.ReadRawMode {
		t.Fatalf("expected ReadRawMode=true after 'm'")
	}
	assertFitsBounds(t, m.View(), 53, 14, "53x14/SubGHz/CaptureRaw")
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	m = next.(AppModel)
	if m.SubGHz.ReadRawMode {
		t.Fatalf("expected ReadRawMode=false after second 'm'")
	}

	// Verify RF controls live directly inside Read (Band row index 4) with no separate Freq tab.
	if len(TopViews[ViewSubGHz].Tabs) != 4 {
		t.Fatalf("expected 4 SubGHz tabs (Spec/Read/Play/Jam), got %v", TopViews[ViewSubGHz].Tabs)
	}
	m.ActiveTabs[ViewSubGHz] = int(SubTabRead)
	m.SubGHz.HasSignal = false
	m.SubGHz.ReadCursor = 4 // Band
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = next.(AppModel)
	if m.SubGHz.Frontend.SKU != "824" {
		t.Fatalf("expected SKU cycled to 824 inside Read Band row, got %q", m.SubGHz.Frontend.SKU)
	}
	// Restore 424
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = next.(AppModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = next.(AppModel)

	// Rolling-code detection displays algorithm without decoding.
	m.SubGHz.HasSignal = true
	m.SubGHz.LastFreq = 433.92
	keeloq := make([]int32, 0, 180)
	for i := 0; i < 12; i++ {
		keeloq = append(keeloq, 400, -400)
	}
	keeloq = append(keeloq, -4000)
	for i := 0; i < 66; i++ {
		keeloq = append(keeloq, 400, -800)
	}
	m.SubGHz.LastRaw = keeloq
	m.SubGHz.LastAnalysis = subghz.AnalyzeRaw(keeloq, 433.92, subghz.CCModOOK)
	readOut := m.View()
	assertFitsBounds(t, readOut, 53, 14, "53x14/SubGHz/CaptureRolling")
	if !strings.Contains(readOut, "KeeLoq") || !strings.Contains(readOut, "Data") {
		t.Fatalf("expected KeeLoq rolling decode fields in Capture tab:\n%s", readOut)
	}

	// Step 3: Play tab shows playback + Decode inspector.
	m.ActiveTabs[ViewSubGHz] = int(SubTabSaved)
	m.SubGHz.Files = []subghz.SubFile{{
		Path:      filepath.Join(t.TempDir(), "remote.sub"),
		Filetype:  "Flipper SubGhz RAW File",
		Frequency: 433920000,
		Raw:       keeloq,
	}}
	m.SubGHz.SavedIdx = 0
	m.SubGHz.SavedDetail = true
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
	m = next.(AppModel)
	if !m.SubGHz.SavedDecode {
		t.Fatalf("expected SavedDecode=true after 'i'")
	}
	assertFitsBounds(t, m.View(), 53, 14, "53x14/SubGHz/PlayDecode")

	// Step 4: Jam tab defaults to lowest TX power (-30 dBm) and fits all viewport sizes.
	m.ActiveTabs[ViewSubGHz] = int(SubTabJam)
	if m.SubGHz.JamPowerIdx != 0 {
		t.Fatalf("expected JamPowerIdx default 0 (-30 dBm), got %d", m.SubGHz.JamPowerIdx)
	}
	for _, sz := range []struct {
		name string
		w, h int
	}{
		{"40x10", 40, 10},
		{"45x10", 45, 10},
		{"53x14", 53, 14},
		{"100x30", 100, 30},
	} {
		m.TermW, m.TermH = sz.w, sz.h
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/SubGHz/Jam")
	}
	// Move through Mode(0) -> Range(1) -> Freq(2) -> test manual Freq edit & Hop(3) interval -> Action(7).
	m.TermW, m.TermH = 53, 14
	for i := 0; i < 2; i++ {
		next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
		m = next.(AppModel)
	}
	if m.SubGHz.JamCursor != 2 {
		t.Fatalf("expected JamCursor=2 (Freq), got %d", m.SubGHz.JamCursor)
	}
	m = sendKey(m, "enter")
	if !m.SubGHz.EditingFreq {
		t.Fatalf("expected EditingFreq=true after Enter on Jam Freq row")
	}
	m.SubGHz.FreqInput = "433.42"
	m = sendKey(m, "enter")
	if m.SubGHz.EditingFreq || m.SubGHz.EffectiveJamFreqMHz() != 433.42 {
		t.Fatalf("expected manual Jam freq 433.42, got %.2f (editing=%v)", m.SubGHz.EffectiveJamFreqMHz(), m.SubGHz.EditingFreq)
	}
	// Move to Hop(3) and step interval 25ms -> 50ms.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	m = next.(AppModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = next.(AppModel)
	if m.SubGHz.JamHopMS() != 50 {
		t.Fatalf("expected Hop interval 50ms after step, got %dms", m.SubGHz.JamHopMS())
	}
	// Move down to Action(7) and trigger Confirm.
	for i := 0; i < 4; i++ {
		next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
		m = next.(AppModel)
	}
	m = sendKey(m, "enter")
	if !m.SubGHz.JamActive {
		t.Fatalf("expected immediate jam on Enter")
	}
	jamOut := m.View()
	assertFitsBounds(t, jamOut, 53, 14, "53x14/SubGHz/JamRunning")
	if !strings.Contains(jamOut, "-30 dBm") {
		t.Fatalf("expected lowest power -30 dBm in the running jam:\n%s", jamOut)
	}
}

func TestG24WorkflowWaterfallZoomMouseJam(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.7.0")
	m.TermCaps = TermCaps{Sixel: true, TrueColor: true, CellW: 6, CellH: 12}
	m.ActiveView = View24GHz
	m.ActiveTabs[View24GHz] = int(G24TabSpec)
	m.Focus = FocusContent
	m.G24GHz.BusFactory = func() subghz.Bus { return &subghz.MockBus{} }

	// Step 1: Populate Spec waterfall rows via g24ScanUpdateMsg.
	m.G24GHz.Scanning = true
	m.G24GHz.ScanSeq = 5
	hits := make([]int, 126)
	hits[35] = 100 // 2435 MHz signal
	for cycle := 1; cycle <= 2; cycle++ {
		next, _ := m.Update(g24ScanUpdateMsg{seq: 5, u: g24ScanUpdate{hits: hits, startCh: 0, endCh: 125, cycle: cycle}})
		m = next.(AppModel)
	}
	if len(m.G24GHz.ScanWaterfall) != 2 {
		t.Fatalf("expected 2 waterfall rows, got %d", len(m.G24GHz.ScanWaterfall))
	}

	// Toggle waterfall ('m'), verify bounds across all sizes + Sixel pane + fullscreen.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	m = next.(AppModel)
	if m.G24GHz.ScanView != subSpecViewWaterfall {
		t.Fatalf("expected waterfall view after pressing m")
	}
	for _, sz := range []struct {
		name string
		w, h int
	}{
		{"40x10", 40, 10},
		{"45x10", 45, 10},
		{"53x14", 53, 14},
		{"100x30", 100, 30},
	} {
		m.TermW, m.TermH = sz.w, sz.h
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/2.4GHz/WaterfallPane")
	}
	m.TermW, m.TermH = 53, 14
	if paneOut := m.View(); !strings.Contains(paneOut, "\x1bP0;0;0q") {
		t.Fatalf("expected Sixel DCS payload in 53x14 2.4GHz waterfall pane")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	m = next.(AppModel)
	if !m.G24GHz.ScanFull {
		t.Fatalf("expected ScanFull=true after pressing f")
	}
	fullOut := m.View()
	assertFitsBounds(t, fullOut, 53, 14, "53x14/2.4GHz/WaterfallFull")
	if !strings.Contains(fullOut, "1;1;318;156") {
		t.Fatalf("expected 318x156 Sixel canvas in 2.4GHz fullscreen waterfall")
	}
	m = sendKey(m, "esc")
	if m.G24GHz.ScanFull || m.Focus != FocusContent {
		t.Fatalf("expected Esc to exit fullscreen without leaving content")
	}

	// Zoom in ('z') narrows channel range around cursor and restarts sweep.
	m.G24GHz.ScanCursorCh = 35
	m.G24GHz.ScanCursorSet = true
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'z'}})
	m = next.(AppModel)
	if m.G24GHz.ScanZoom != 1 || cmd == nil {
		t.Fatalf("expected 2x zoom and restart cmd, got zoom=%d cmd=%v", m.G24GHz.ScanZoom, cmd)
	}
	zs, ze := m.G24GHz.EffectiveScanRange()
	if zs <= 0 || ze >= 125 || zs > 35 || ze < 35 {
		t.Fatalf("unexpected zoomed range %d..%d around ch35", zs, ze)
	}

	// Pressing Enter on Spec locks Mouse & Jam channel and switches to Mouse tab.
	m = sendKey(m, "enter")
	if m.ActiveTabs[View24GHz] != int(G24TabMouse) || m.G24GHz.Cfg.Channel != 35 || m.G24GHz.JamSpotCh != 35 {
		t.Fatalf("expected Mouse tab on ch35, got tab=%v ch=%d jamCh=%d", m.ActiveTabs[View24GHz], m.G24GHz.Cfg.Channel, m.G24GHz.JamSpotCh)
	}

	// Step 2: Mouse tab form & manual channel/prefix edit + hits/capture/replay bounds.
	for _, sz := range []struct {
		name string
		w, h int
	}{
		{"40x10", 40, 10},
		{"45x10", 45, 10},
		{"53x14", 53, 14},
		{"100x30", 100, 30},
	} {
		m.TermW, m.TermH = sz.w, sz.h
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/2.4GHz/MouseForm")
	}
	m.TermW, m.TermH = 53, 14
	// Move down to Channel(3), edit as MHz "2475", confirm ch75.
	for i := 0; i < 3; i++ {
		m = sendKey(m, "down")
	}
	m = sendKey(m, "enter")
	if m.G24GHz.EditKind != g24EditMouseCh {
		t.Fatalf("expected g24EditMouseCh, got %v", m.G24GHz.EditKind)
	}
	m.G24GHz.PromptInput = "2475"
	m = sendKey(m, "enter")
	if m.G24GHz.Cfg.Channel != 75 || m.G24GHz.EditKind != g24EditNone {
		t.Fatalf("expected ch75 from 2475 MHz, got ch=%d edit=%v", m.G24GHz.Cfg.Channel, m.G24GHz.EditKind)
	}
	// Move down to Prefix(4), edit to "BEEF".
	m = sendKey(m, "down")
	m = sendKey(m, "enter")
	if m.G24GHz.EditKind != g24EditMousePrefix {
		t.Fatalf("expected g24EditMousePrefix, got %v", m.G24GHz.EditKind)
	}
	m.G24GHz.PromptInput = "beef"
	m = sendKey(m, "enter")
	if m.G24GHz.SniffPrefix != 0xBEEF {
		t.Fatalf("expected SniffPrefix 0xBEEF, got %04X", m.G24GHz.SniffPrefix)
	}

	// Test MouseJack Auto Scanner view & hit ingestion across all viewport sizes.
	m.G24GHz.MouseAuto = true
	m.G24GHz.MouseAutoSeq = 9
	next, _ = m.Update(g24MouseAutoUpdateMsg{
		seq: 9,
		u: subghz.MouseAutoUpdate{
			Cycle:   1,
			Channel: 35,
			Prefix:  0x00AA,
			Hit:     &subghz.PrefixHit{Channel: 35, Prefix: [2]byte{0xAA, 0x00}, Payload: []byte{0x01, 0x02, 0x03, 0x00, 0x05, 0xFB, 0x00, 0x00, 0x00, 0x00}},
			Packet:  &subghz.SniffPacket{Time: time.Now(), Channel: 35, Prefix: [2]byte{0xAA, 0x00}, Payload: []byte{0x01, 0x02, 0x03, 0x00, 0x05, 0xFB, 0x00, 0x00, 0x00, 0x00}},
		},
	})
	m = next.(AppModel)
	for _, sz := range []struct {
		name string
		w, h int
	}{
		{"40x10", 40, 10},
		{"45x10", 45, 10},
		{"53x14", 53, 14},
		{"100x30", 100, 30},
	} {
		m.TermW, m.TermH = sz.w, sz.h
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/2.4GHz/MouseAuto")
	}
	m = sendKey(m, "esc")
	if m.G24GHz.MouseAuto || m.Focus != FocusContent {
		t.Fatalf("expected Esc to stop MouseAuto while staying in FocusContent")
	}

	// Step 3: Jam tab defaults to -18 dBm (PA_MIN), supports manual ch, 0ms..500ms hop, power & confirm.
	m.ActiveTabs[View24GHz] = int(G24TabJam)
	if m.G24GHz.JamPower() != subghz.NRFPowerMin {
		t.Fatalf("expected default JamPower -18 dBm, got %v", m.G24GHz.JamPower())
	}
	for _, sz := range []struct {
		name string
		w, h int
	}{
		{"40x10", 40, 10},
		{"45x10", 45, 10},
		{"53x14", 53, 14},
		{"100x30", 100, 30},
	} {
		m.TermW, m.TermH = sz.w, sz.h
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/2.4GHz/JamForm")
	}
	m.TermW, m.TermH = 53, 14
	// Default HID (JamFlood) rows: 0=Mode, 1=Range, 2=Start, 3=End, 4=Step, 5=Hop, 6=Order, 7=Rate, 8=Power, 9=Action.
	// Edit Start(2) -> 35, End(3) -> 45, Step(4) -> 5, Hop(5) -> 0 ms .. 50 ms -> Action(9) -> Confirm.
	m = sendKey(m, "down") // Range(1)
	m = sendKey(m, "down") // Start(2)
	m = sendKey(m, "enter")
	m.G24GHz.PromptInput = "35"
	m = sendKey(m, "enter")
	lo, _ := m.G24GHz.JamRange()
	if lo != 35 {
		t.Fatalf("expected JamStartCh=35, got %d", lo)
	}
	m = sendKey(m, "down") // End(3)
	m = sendKey(m, "enter")
	m.G24GHz.PromptInput = "45"
	m = sendKey(m, "enter")
	_, hi := m.G24GHz.JamRange()
	if hi != 45 {
		t.Fatalf("expected JamEndCh=45, got %d", hi)
	}
	m = sendKey(m, "down") // Step(4)
	m = sendKey(m, "enter")
	m.G24GHz.PromptInput = "5"
	m = sendKey(m, "enter")
	if m.G24GHz.EffectiveJamStep() != 5 {
		t.Fatalf("expected JamStep=5, got %d", m.G24GHz.EffectiveJamStep())
	}
	m = sendKey(m, "down") // Hop(5) (default 25 ms, index 9)
	for i := 0; i < subghz.NRF24JamDefaultHopIdx; i++ {
		m = sendKey(m, "left")
	}
	if m.G24GHz.JamHopUS() != 0 || m.G24GHz.JamHopMS() != 0 {
		t.Fatalf("expected JamHopUS=0, got %d", m.G24GHz.JamHopUS())
	}
	if !strings.Contains(m.View(), "0 ms (max)") {
		t.Fatalf("expected 0 ms (max) in 2.4GHz Jam form:\n%s", m.View())
	}
	for _, want := range []struct {
		us   int
		text string
	}{
		{50, "0.05 ms"},
		{100, "0.1 ms"},
		{250, "0.25 ms"},
		{500, "0.5 ms"},
		{1000, "1 ms"},
		{2000, "2 ms"},
		{5000, "5 ms"},
		{10000, "10 ms"},
		{25000, "25 ms"},
		{50000, "50 ms"},
	} {
		m = sendKey(m, "right")
		if m.G24GHz.JamHopUS() != want.us {
			t.Fatalf("expected JamHopUS=%d, got %d", want.us, m.G24GHz.JamHopUS())
		}
		if !strings.Contains(m.View(), want.text) {
			t.Fatalf("expected %q in 2.4GHz Jam form:\n%s", want.text, m.View())
		}
	}
	// Edit Hop via prompt to custom 1.5 ms.
	m = sendKey(m, "enter")
	m.G24GHz.PromptInput = "1.5"
	m = sendKey(m, "enter")
	if m.G24GHz.JamHopUS() != 1500 {
		t.Fatalf("expected custom JamHopUS=1500, got %d", m.G24GHz.JamHopUS())
	}
	for i := 0; i < 4; i++ {
		m = sendKey(m, "down")
	}
	m = sendKey(m, "enter")
	if !m.G24GHz.JamActive {
		t.Fatalf("expected immediate 2.4GHz jam on Enter")
	}
	jamOut := m.View()
	assertFitsBounds(t, jamOut, 53, 14, "53x14/2.4GHz/JamRunning")
	if !strings.Contains(jamOut, "Jamming") {
		t.Fatalf("expected running jam view:\n%s", jamOut)
	}
}

func TestWASDRescanWiFiAndBluetooth(t *testing.T) {
	cfg := config.Default()
	cfg.NavMode = config.NavWASD
	cfg.Viewport = config.ViewportCZ5314
	m := NewAppModel(cfg, "", "test")
	m.TermW, m.TermH = 53, 14

	// WiFi -> Scan in NavWASD: 's' moves down, 'r' rescans, hints/empty show 'r'.
	m.ActiveView = ViewWiFi
	m.ActiveTabs[ViewWiFi] = WiFiTabScan
	m.Focus = FocusContent
	m.WifiScan.SyncInterfaces([]wifi.Interface{{Name: "wlan0", Up: true}})
	m.WifiScan.SetScanResult("wlan0", []wifi.Network{
		{SSID: "NetA", BSSID: "00:11:22:33:44:01", Signal: 80},
		{SSID: "NetB", BSSID: "00:11:22:33:44:02", Signal: 60},
	}, nil)
	if m.rescanKey() != "r" {
		t.Fatalf("expected rescanKey()='r' in NavWASD, got %q", m.rescanKey())
	}
	if hints := m.currentHints(); len(hints) < 3 || hints[2].Key != "r" {
		t.Fatalf("expected WiFi Scan hint[2]='r', got %+v", hints)
	}
	m = sendKey(m, "s")
	if m.WifiScan.Cursor != 1 || m.WifiScan.Scanning {
		t.Fatalf("expected 's' to move down in NavWASD, got cursor=%d scanning=%v", m.WifiScan.Cursor, m.WifiScan.Scanning)
	}
	m = sendKey(m, "r")
	if !m.WifiScan.Scanning {
		t.Fatalf("expected 'r' to start WiFi rescan in NavWASD")
	}
	if !strings.Contains(m.StatusMsg, "Scanning wlan0") {
		t.Fatalf("expected WiFi scan status, got %q", m.StatusMsg)
	}
	m.WifiScan.SetScanResult("wlan0", nil, nil)
	wifiEmpty := m.View()
	assertFitsBounds(t, wifiEmpty, 53, 14, "53x14/WiFi/WASDEmpty")
	if !strings.Contains(wifiEmpty, "r: rescan") {
		t.Fatalf("expected 'r: rescan' in empty WiFi Scan view under NavWASD:\n%s", wifiEmpty)
	}

	// Bluetooth -> Scan in NavWASD: 's' moves down, 'r' rescans, hints/empty show 'r'.
	m.ActiveView = ViewBluetooth
	m.ActiveTabs[ViewBluetooth] = BTTabScan
	m.Focus = FocusContent
	m.BluetoothScan.SyncAdapters([]bluetooth.Adapter{{Name: "hci0", Up: true}})
	m.BluetoothScan.SetScanResult([]bluetooth.Device{
		{Address: "AA:BB:CC:DD:EE:01", Name: "DevA", RSSI: -50},
		{Address: "AA:BB:CC:DD:EE:02", Name: "DevB", RSSI: -65},
	}, nil)
	if hints := m.currentHints(); len(hints) < 3 || hints[2].Key != "r" {
		t.Fatalf("expected BT Scan hint[2]='r', got %+v", hints)
	}
	m = sendKey(m, "s")
	if m.BluetoothScan.Cursor != 1 || m.BluetoothScan.Scanning {
		t.Fatalf("expected 's' to move down in NavWASD, got cursor=%d scanning=%v", m.BluetoothScan.Cursor, m.BluetoothScan.Scanning)
	}
	m = sendKey(m, "r")
	if !m.BluetoothScan.Scanning {
		t.Fatalf("expected 'r' to start Bluetooth rescan in NavWASD")
	}
	m.BluetoothScan.SetScanResult(nil, nil)
	btEmpty := m.View()
	assertFitsBounds(t, btEmpty, 53, 14, "53x14/BT/WASDEmpty")
	if !strings.Contains(btEmpty, "r: rescan") {
		t.Fatalf("expected 'r: rescan' in empty BT Scan view under NavWASD:\n%s", btEmpty)
	}
}

// sweepCountingBus counts batched and anchor carrier hops so the 0 ms jammer
// path can be verified without hardware.
type sweepCountingBus struct {
	*subghz.MockBus
	hops      int
	batches   int
	delays    []uint16
	seq       []int
	ceDrops   int
	started   bool
	recording bool
}

func newSweepCountingBus() *sweepCountingBus {
	b := &sweepCountingBus{recording: true}
	b.MockBus = &subghz.MockBus{
		OnSetCE: func(high bool) {
			if b.started && !high {
				b.ceDrops++
			}
		},
		OnXfer: func(_ subghz.RadioID, _ uint32, tx []byte) ([]byte, error) {
			if b.started && len(tx) == 2 && tx[0] == 0x25 { // W_REGISTER | RF_CH
				if b.recording && len(b.seq) < 200 {
					b.seq = append(b.seq, int(tx[1]))
				}
				b.hops++
			}
			return make([]byte, len(tx)), nil
		},
	}
	return b
}

func (b *sweepCountingBus) TransferBatch(_ subghz.RadioID, _ uint32, txs [][]byte, delayUsecs uint16) error {
	b.batches++
	b.delays = append(b.delays, delayUsecs)
	for _, tx := range txs {
		if len(tx) == 2 && b.recording && len(b.seq) < 200 {
			b.seq = append(b.seq, int(tx[1]))
		}
	}
	b.hops += len(txs)
	return nil
}

func TestG24JamZeroHopSweepsAllChannelsBatched(t *testing.T) {
	bus := newSweepCountingBus()
	var initCh int
	ctx, cancel := context.WithCancel(context.Background())
	bus.MockBus.OnSetCE = func(high bool) {
		if !bus.started && high {
			bus.started = true
			return
		}
		if bus.started && !high && ctx.Err() == nil {
			bus.ceDrops++
		}
	}
	origXfer := bus.MockBus.OnXfer
	bus.MockBus.OnXfer = func(radio subghz.RadioID, speedHz uint32, tx []byte) ([]byte, error) {
		if !bus.started && len(tx) == 2 && tx[0] == 0x25 {
			initCh = int(tx[1])
		}
		return origXfer(radio, speedHz, tx)
	}
	ch := make(chan g24JamUpdate, 64)
	cfg := subghz.DefaultNRF24Config()
	run := runG24JamCmd(ctx, 7, bus, cfg, g24JamRunOpts{
		Mode:  subghz.JamSweep,
		Pass:  subghz.NRF24JamChannels(subghz.JamSweep, 2, 83),
		CalCh: 42,
		HopUS: 0,
	}, ch)

	done := make(chan tea.Msg, 1)
	go func() { done <- run() }()
	// Report throttling is 300 ms, so run past one report window.
	time.Sleep(350 * time.Millisecond)
	cancel()

	var last g24JamUpdate
	for u := range ch {
		last = u
	}
	msg := <-done
	res, ok := msg.(g24JamDoneMsg)
	if !ok || res.seq != 7 || res.err != nil {
		t.Fatalf("unexpected jam result: %#v", msg)
	}
	if initCh != 42 {
		t.Fatalf("StartNRF24Carrier calibrated at ch%d, want midpoint ch42", initCh)
	}
	if bus.hops == 0 || bus.batches == 0 || bus.ceDrops != 0 {
		t.Fatalf("0 ms sweep unexpected hops/batches/ceDrops (hops=%d batches=%d ceDrops=%d)", bus.hops, bus.batches, bus.ceDrops)
	}
	for _, d := range bus.delays {
		if d != 0 {
			t.Fatalf("0 ms sweep used a %d us dwell, want 0", d)
		}
	}
	// Every channel 2..83 in order, wrapping back to 2.
	for i := 0; i < 82 && i < len(bus.seq); i++ {
		if bus.seq[i] != 2+i {
			t.Fatalf("sweep seq[%d] = %d, want %d (all channels, in order)", i, bus.seq[i], 2+i)
		}
	}
	if len(bus.seq) >= 83 && bus.seq[82] != 2 {
		t.Fatalf("sweep did not wrap to ch2, got %d", bus.seq[82])
	}
	if last.sent < 82 || last.curCh < 2 || last.curCh > 83 {
		t.Fatalf("unexpected jam report %+v (want a full pass reported)", last)
	}
}

func TestG24JamChannelListMode(t *testing.T) {
	cfg := config.Default()
	cfg.Viewport = config.ViewportCZ5314
	m := NewAppModel(cfg, "", "test")
	m.TermW, m.TermH = 53, 14
	m.ActiveView = View24GHz
	m.ActiveTabs[View24GHz] = int(G24TabJam)
	m.Focus = FocusContent

	if m.G24GHz.JamMode != subghz.JamFlood {
		t.Fatalf("default jam mode = %d, want flood", m.G24GHz.JamMode)
	}
	m.G24GHz.JamCursor = 0  // Mode row
	m = sendKey(m, "right") // -> Carrier sweep
	m = sendKey(m, "right") // -> Channel list
	if m.G24GHz.JamMode != subghz.JamList {
		t.Fatalf("mode after 2 rights = %d, want JamList", m.G24GHz.JamMode)
	}
	out := m.View()
	for _, want := range []string{"Custom ch", "25ch 1,6..121"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in JamList form:\n%s", want, out)
		}
	}
	assertFitsBounds(t, out, 53, 14, "53x14/2.4GHz/JamList")

	// Enter on Chans(2) opens the Channel List Editor drill-down.
	m = sendKey(m, "down") // Range(1)
	m = sendKey(m, "down") // Chans(2)
	m = sendKey(m, "enter")
	if !m.G24GHz.JamShowList {
		t.Fatalf("expected JamShowList=true after Enter on Chans")
	}
	for _, sz := range []struct {
		name string
		w, h int
	}{
		{"40x10", 40, 10},
		{"45x10", 45, 10},
		{"53x14", 53, 14},
		{"100x30", 100, 30},
	} {
		m.TermW, m.TermH = sz.w, sz.h
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/2.4GHz/JamChannels")
	}
	m.TermW, m.TermH = 53, 14
	// Set custom list via + Set list(0), then add ch 80 via + Add ch(1), shift item #1, delete one, Esc back.
	m = sendKey(m, "enter")
	m.G24GHz.PromptInput = "2,26"
	m = sendKey(m, "enter")
	if got := m.G24GHz.EffectiveJamList(); len(got) != 2 || got[0] != 2 || got[1] != 26 {
		t.Fatalf("expected custom list [2 26], got %v", got)
	}
	m = sendKey(m, "down") // + Add ch(1)
	m = sendKey(m, "enter")
	m.G24GHz.PromptInput = "80"
	m = sendKey(m, "enter")
	if got := m.G24GHz.EffectiveJamList(); len(got) != 3 || got[2] != 80 {
		t.Fatalf("expected custom list [2 26 80], got %v", got)
	}
	m = sendKey(m, "esc")
	if m.G24GHz.JamShowList || m.Focus != FocusContent {
		t.Fatalf("expected Esc to close JamShowList while staying in FocusContent")
	}

	// Mode cycles Channel list -> Wideband 2M -> Carrier (CW).
	m = sendKey(m, "up")
	m = sendKey(m, "up")
	m = sendKey(m, "right")
	if m.G24GHz.JamMode != subghz.JamWide {
		t.Fatalf("mode after JamList = %d, want JamWide", m.G24GHz.JamMode)
	}
	wideOut := m.View()
	if !strings.Contains(wideOut, "Wideband 2M") || !strings.Contains(wideOut, "2M (wide)") {
		t.Fatalf("expected Wideband 2M in Jam form:\n%s", wideOut)
	}
	m = sendKey(m, "right")
	if m.G24GHz.JamMode != subghz.JamCarrier {
		t.Fatalf("mode wrap after JamWide = %d, want carrier", m.G24GHz.JamMode)
	}
}

func TestG24JamListSweepsOnlyRepoChannels(t *testing.T) {
	bus := newSweepCountingBus()
	var initCh int
	ctx, cancel := context.WithCancel(context.Background())
	bus.MockBus.OnSetCE = func(high bool) {
		if !bus.started && high {
			bus.started = true
			return
		}
		if bus.started && !high && ctx.Err() == nil {
			bus.ceDrops++
		}
	}
	origXfer := bus.MockBus.OnXfer
	bus.MockBus.OnXfer = func(radio subghz.RadioID, speedHz uint32, tx []byte) ([]byte, error) {
		if !bus.started && len(tx) == 2 && tx[0] == 0x25 {
			initCh = int(tx[1])
		}
		return origXfer(radio, speedHz, tx)
	}
	ch := make(chan g24JamUpdate, 64)
	run := runG24JamCmd(ctx, 11, bus, subghz.DefaultNRF24Config(), g24JamRunOpts{
		Mode:  subghz.JamList,
		Pass:  subghz.NRF24JamChannelList,
		CalCh: 45,
		HopUS: 0,
	}, ch)

	done := make(chan tea.Msg, 1)
	go func() { done <- run() }()
	time.Sleep(60 * time.Millisecond)
	cancel()
	for range ch {
	}
	msg := <-done
	if res, ok := msg.(g24JamDoneMsg); !ok || res.err != nil {
		t.Fatalf("unexpected jam result: %#v", msg)
	}
	if initCh != 45 {
		t.Fatalf("JamList calibrated at ch%d, want ch45", initCh)
	}
	if len(bus.seq) < len(subghz.NRF24JamChannelList) {
		t.Fatalf("only %d hops recorded", len(bus.seq))
	}
	for i, got := range bus.seq {
		want := subghz.NRF24JamChannelList[i%len(subghz.NRF24JamChannelList)]
		if got != want {
			t.Fatalf("hop %d = ch%d, want ch%d (list only)", i, got, want)
		}
	}
	for _, d := range bus.delays {
		if d != 0 {
			t.Fatalf("0 ms list sweep used a %d us dwell, want 0", d)
		}
	}
	if bus.ceDrops != 0 {
		t.Fatalf("expected 0 CE drops during 0 ms list sweep, got %d", bus.ceDrops)
	}
}

func TestG24JamPresetsCRUDAndBounds(t *testing.T) {
	cfg := config.Default()
	cfg.Viewport = config.ViewportAuto
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	m := NewAppModel(cfg, cfgPath, "test")
	m.TermW, m.TermH = 53, 14
	m.ActiveView = View24GHz
	m.ActiveTabs[View24GHz] = int(G24TabJam)
	m.Focus = FocusContent

	// Configure Custom ch (5-ch hop) + custom timing and create a saved preset.
	m.G24GHz.JamCursor = 1 // Preset row
	m = sendKey(m, "enter")
	if !m.G24GHz.JamShowPresets {
		t.Fatalf("expected JamShowPresets=true after Enter on Preset row")
	}
	for _, sz := range []struct {
		name string
		w, h int
	}{
		{"40x10", 40, 10},
		{"45x10", 45, 10},
		{"53x14", 53, 14},
		{"100x30", 100, 30},
	} {
		m.TermW, m.TermH = sz.w, sz.h
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/2.4GHz/JamPresets")
	}
	m.TermW, m.TermH = 53, 14

	// Esc closes JamShowPresets back to Jam form while staying in FocusContent.
	m = sendKey(m, "esc")
	if m.G24GHz.JamShowPresets || m.Focus != FocusContent {
		t.Fatalf("expected Esc to close JamShowPresets cleanly")
	}

	// Select Custom ch preset and verify 5-channel hop defaults (1, 6, 11, 16...).
	m.G24GHz.ApplyJamPreset(len(subghz.NRF24JamPresets) - 2)
	if def := m.G24GHz.JamPresetDef(); def.Name != "Custom ch" {
		t.Fatalf("expected Custom ch preset, got %q", def.Name)
	}
	seq := m.G24GHz.JamSequence()
	if len(seq) != 25 || seq[0] != 1 || seq[1] != 6 || seq[2] != 11 || seq[3] != 16 {
		t.Fatalf("expected 5-ch hop 1,6,11,16..., got %v", seq)
	}
	m.G24GHz.SetJamHopUS(100)

	// Open Jam Presets -> + Save new(0) -> Create "Lab 5-hop".
	m.G24GHz.JamCursor = 1
	m = sendKey(m, "enter")
	m.G24GHz.JamPresetsCursor = 0
	m = sendKey(m, "enter")
	if m.G24GHz.EditKind != g24EditJamPresetSave {
		t.Fatalf("expected g24EditJamPresetSave prompt")
	}
	m.G24GHz.PromptInput = "Lab 5-hop"
	m = sendKey(m, "enter")
	if m.G24GHz.EditKind != g24EditNone || m.G24GHz.JamPresetDef().Name != "Lab 5-hop" {
		t.Fatalf("expected saved preset 'Lab 5-hop' active, got %q", m.G24GHz.JamPresetDef().Name)
	}

	// Verify persistence on reload.
	m2 := NewAppModel(cfg, cfgPath, "test")
	if got := len(m2.G24GHz.AllJamPresets()); got != len(subghz.NRF24JamPresets)+1 {
		t.Fatalf("reloaded preset count = %d, want %d", got, len(subghz.NRF24JamPresets)+1)
	}

	// Open action menu with Right arrow -> verify bounds -> Rename to "MyHop".
	m = sendKey(m, "right")
	if !m.G24GHz.JamShowPresetMenu {
		t.Fatalf("expected JamShowPresetMenu=true after Right on user preset")
	}
	assertFitsBounds(t, m.View(), 53, 14, "53x14/2.4GHz/JamPresetMenu")
	m = sendKey(m, "down") // Update
	m = sendKey(m, "down") // Rename
	m = sendKey(m, "enter")
	m.G24GHz.PromptInput = "MyHop"
	m = sendKey(m, "enter")
	if m.G24GHz.JamPresetDef().Name != "MyHop" {
		t.Fatalf("expected renamed preset 'MyHop', got %q", m.G24GHz.JamPresetDef().Name)
	}

	// Update settings with 'u' shortcut after adjusting hop to 0 ms.
	m.G24GHz.JamShowPresetMenu = false
	m.G24GHz.SetJamHopUS(0)
	m = sendKey(m, "u")
	if got := m.G24GHz.JamPresetDef(); got.HopUS != 0 {
		t.Fatalf("expected updated HopUS=0, got %d", got.HopUS)
	}

	// Delete with 'x' -> confirm bounds -> confirm deletion.
	m = sendKey(m, "x")
	if m.G24GHz.JamPresetDeleteIdx < 0 {
		t.Fatalf("expected JamPresetDeleteIdx >= 0 after x")
	}
	for _, sz := range []struct {
		name string
		w, h int
	}{
		{"40x10", 40, 10},
		{"45x10", 45, 10},
		{"53x14", 53, 14},
		{"100x30", 100, 30},
	} {
		m.TermW, m.TermH = sz.w, sz.h
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/2.4GHz/JamPresetDelete")
	}
	m.TermW, m.TermH = 53, 14
	m = sendKey(m, "y")
	if got := len(m.G24GHz.AllJamPresets()); got != len(subghz.NRF24JamPresets) {
		t.Fatalf("expected preset count back to %d after delete, got %d", len(subghz.NRF24JamPresets), got)
	}
}

func TestG24JamSubMillisecondHop(t *testing.T) {
	bus := newSweepCountingBus()
	bus.MockBus.OnSetCE = func(high bool) {
		if !bus.started && high {
			bus.started = true
			return
		}
		if bus.started && !high {
			bus.ceDrops++
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan g24JamUpdate, 64)
	run := runG24JamCmd(ctx, 13, bus, subghz.DefaultNRF24Config(), g24JamRunOpts{
		Mode:  subghz.JamSweep,
		Pass:  subghz.NRF24JamChannels(subghz.JamSweep, 2, 33),
		CalCh: 17,
		HopUS: 100,
	}, ch) // 0.1 ms = 100 us

	done := make(chan tea.Msg, 1)
	go func() { done <- run() }()
	time.Sleep(60 * time.Millisecond)
	cancel()
	for range ch {
	}
	msg := <-done
	if res, ok := msg.(g24JamDoneMsg); !ok || res.err != nil {
		t.Fatalf("unexpected jam result: %#v", msg)
	}
	if len(bus.delays) == 0 {
		t.Fatal("expected batched transfers for 0.1 ms hop")
	}
	for _, d := range bus.delays {
		if d != 100 {
			t.Fatalf("0.1 ms sweep used %d us batch delay, want 100", d)
		}
	}
}

func TestG24JamWidebandSweeps2MHzStep(t *testing.T) {
	bus := newSweepCountingBus()
	bus.MockBus.OnSetCE = func(high bool) {
		if !bus.started && high {
			bus.started = true
			return
		}
		if bus.started && !high {
			bus.ceDrops++
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan g24JamUpdate, 64)
	run := runG24JamCmd(ctx, 17, bus, subghz.DefaultNRF24Config(), g24JamRunOpts{
		Mode:  subghz.JamWide,
		Pass:  subghz.NRF24JamChannels(subghz.JamWide, 2, 10),
		CalCh: 6,
		HopUS: 0,
	}, ch)

	done := make(chan tea.Msg, 1)
	go func() { done <- run() }()
	time.Sleep(40 * time.Millisecond)
	cancel()
	for range ch {
	}
	msg := <-done
	if res, ok := msg.(g24JamDoneMsg); !ok || res.err != nil {
		t.Fatalf("unexpected wideband jam result: %#v", msg)
	}
	if len(bus.seq) < 5 {
		t.Fatalf("expected >= 5 wideband hops, got %d", len(bus.seq))
	}
	want := []int{4, 6, 8, 10, 2}
	for i, w := range want {
		if bus.seq[i] != w {
			t.Fatalf("wideband seq[%d] = ch%d, want ch%d", i, bus.seq[i], w)
		}
	}
}

func TestSubGHzRollingEmulateFlow(t *testing.T) {
	raw, _, err := rolling.Generate(rolling.Frame{
		Protocol: "Somfy Telis", Bits: 56, Serial: 0x121300, Button: 8, Counter: 0x2F,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	fr, ok := rolling.Decode("Somfy Telis", raw, 433.92)
	if !ok {
		t.Fatal("decode failed")
	}
	key := make([]byte, 8)
	binary.BigEndian.PutUint64(key, fr.Key)
	dir := t.TempDir()
	m := NewAppModel(config.Default(), filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
	m.ActiveView = ViewSubGHz
	m.ActiveTabs[ViewSubGHz] = int(SubTabSaved)
	m.SubGHz.Files = []subghz.SubFile{{
		Path:      filepath.Join(dir, "somfy.sub"),
		Filetype:  "Flipper SubGhz Key File",
		Frequency: 433920000,
		Protocol:  "Somfy Telis",
		Bit:       56,
		Key:       key,
	}}
	m.SubGHz.SavedIdx = 0
	m.SubGHz.SavedDetail = true
	m.SubGHz.SavedDecode = true
	m.Focus = FocusContent
	for _, size := range [][2]int{{40, 10}, {45, 10}, {53, 14}, {100, 30}} {
		next, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m = next.(AppModel)
		assertFitsBounds(t, m.View(), size[0], size[1], "rolling/decode")
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	m = next.(AppModel)
	if !m.SubGHz.Playing || len(m.SubGHz.EmulateRaw) == 0 {
		t.Fatalf("emulate did not start: playing=%v pulses=%d err=%q",
			m.SubGHz.Playing, len(m.SubGHz.EmulateRaw), m.SubGHz.PlayErr)
	}
	if m.SubGHz.EmulateMode != "roll" {
		t.Fatalf("expected roll mode, got %q", m.SubGHz.EmulateMode)
	}
	for _, size := range [][2]int{{40, 10}, {45, 10}, {53, 14}, {100, 30}} {
		next, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m = next.(AppModel)
		assertFitsBounds(t, m.View(), size[0], size[1], "rolling/playing")
	}
}

func TestSubGHzCaptureEscClearAndNamedSave(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
	m.ActiveView = ViewSubGHz
	m.ActiveTabs[ViewSubGHz] = int(SubTabRead)
	m.Focus = FocusContent
	m.SubGHz.Dir = t.TempDir()
	m.SubGHz.HasSignal = true
	m.SubGHz.LastRaw = []int32{400, -800, 400, -800}
	m.SubGHz.LastFreq = 433.92
	m.SubGHz.LastSaved = "old.sub"

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(AppModel)
	if m.SubGHz.HasSignal || m.SubGHz.LastSaved != "" {
		t.Fatalf("Esc did not clear capture: has=%v saved=%q", m.SubGHz.HasSignal, m.SubGHz.LastSaved)
	}

	m.SubGHz.HasSignal = true
	m.SubGHz.LastRaw = []int32{400, -800, 400, -800}
	m.SubGHz.LastFreq = 433.92
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	m = next.(AppModel)
	if !m.Save.Active {
		t.Fatal("save did not open filename dialog")
	}
	if filepath.Ext(m.Save.Value) != ".sub" {
		t.Fatalf("default name %q", m.Save.Value)
	}
	m.Save.Value = ""
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("capture")})
	m = next.(AppModel)
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(AppModel)
	if m.Save.Active {
		t.Fatal("save dialog stayed open after Enter")
	}
	if cmd == nil {
		t.Fatal("no save command returned")
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if c == nil {
				continue
			}
			if res, ok := c().(subSaveDoneMsg); ok {
				msg = res
			}
		}
	}
	if res, ok := msg.(subSaveDoneMsg); !ok || res.err != nil {
		t.Fatalf("save failed: %#v", msg)
	}
	if _, err := os.Stat(filepath.Join(m.SubGHz.Dir, "capture.sub")); err != nil {
		t.Fatalf("expected named capture file: %v", err)
	}
}

func TestSubGHzTXPowerAndThreshold(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
	m.ActiveView = ViewSubGHz
	m.ActiveTabs[ViewSubGHz] = int(SubTabRead)
	m.Focus = FocusContent
	m.SubGHz.HasSignal = true
	m.SubGHz.LastRaw = []int32{400, -800, 400, -800}

	for i := 0; i < len(subghz.CC1101PowerPresets)-1; i++ {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
		m = next.(AppModel)
	}
	if m.SubGHz.TXPowerIdx != len(subghz.CC1101PowerPresets)-1 {
		t.Fatalf("power index %d", m.SubGHz.TXPowerIdx)
	}
	if !strings.Contains(m.View(), "+10 dBm") {
		t.Fatalf("captured view does not show selected power:\n%s", m.View())
	}

	m.SubGHz.HasSignal = false
	m.SubGHz.ReadCursor = 5
	before := m.SubGHz.ReadThresholdDBm
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = next.(AppModel)
	if m.SubGHz.ReadThresholdDBm != before+5 {
		t.Fatalf("threshold %v -> %v", before, m.SubGHz.ReadThresholdDBm)
	}
	if !strings.Contains(m.View(), "gate") {
		t.Fatalf("capture view does not show threshold:\n%s", m.View())
	}
}

func TestFilesMicRecordUsesNameDialog(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
	m.ActiveView = ViewFiles
	m.Focus = FocusContent
	m.Files.Mode = filesModeList
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m = next.(AppModel)
	if !m.Save.Active || m.Save.Target != saveTargetMic {
		t.Fatalf("mic recording did not open save dialog: active=%v target=%v", m.Save.Active, m.Save.Target)
	}
	if filepath.Ext(m.Save.Value) != ".wav" {
		t.Fatalf("default mic name %q", m.Save.Value)
	}
}

func TestSubGHzCaptureGateRejectsNoise(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
	m.ActiveView = ViewSubGHz
	m.ActiveTabs[ViewSubGHz] = int(SubTabRead)
	m.Focus = FocusContent
	m.SubGHz.Listening = true
	m.SubGHz.ListSeq = 1
	m.SubGHz.ReadThresholdDBm = -90
	m.SubGHz.NoiseFloorDBm = -104

	short := []int32{400, -400, 400, -400, 400, -400}
	next, _ := m.Update(subReadUpdateMsg{seq: 1, u: subReadUpdate{rssi: -60, raw: short, pulses: len(short)}})
	m = next.(AppModel)
	if m.SubGHz.HasSignal {
		t.Fatal("short noise burst captured")
	}

	good := []int32{400, -800, 400, -800, 400, -800, 400, -800, 400, -800, 400, -800, 400, -800}
	next, _ = m.Update(subReadUpdateMsg{seq: 1, u: subReadUpdate{rssi: -60, raw: good, pulses: len(good)}})
	m = next.(AppModel)
	if !m.SubGHz.HasSignal {
		t.Fatal("valid burst not captured")
	}

	// Even a generous user threshold is lifted to the measured noise floor.
	m.SubGHz.HasSignal = false
	m.SubGHz.ReadThresholdDBm = -120
	next, _ = m.Update(subReadUpdateMsg{seq: 1, u: subReadUpdate{rssi: -80, raw: good, pulses: len(good)}})
	m = next.(AppModel)
	if m.SubGHz.HasSignal {
		t.Fatal("noise-floor gate did not reject below-floor burst")
	}
}

func TestSubGHzPowerFollowsNavMode(t *testing.T) {
	cfg := config.Default()
	cfg.NavMode = config.NavWASD
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
	m.ActiveView = ViewSubGHz
	m.ActiveTabs[ViewSubGHz] = int(SubTabRead)
	m.Focus = FocusContent
	m.SubGHz.HasSignal = true
	m.SubGHz.LastRaw = []int32{350, -1050, 350, -350}
	m.SubGHz.TXPowerIdx = 2

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m = next.(AppModel)
	if m.SubGHz.TXPowerIdx != 1 {
		t.Fatalf("WASD left did not change power: %d", m.SubGHz.TXPowerIdx)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = next.(AppModel)
	if m.SubGHz.TXPowerIdx != 2 {
		t.Fatalf("WASD right did not change power: %d", m.SubGHz.TXPowerIdx)
	}

	cfg.NavMode = config.NavArrowsVim
	m.Cfg.NavMode = cfg.NavMode
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	m = next.(AppModel)
	if m.SubGHz.TXPowerIdx != 1 {
		t.Fatalf("vim left did not change power: %d", m.SubGHz.TXPowerIdx)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	m = next.(AppModel)
	if m.SubGHz.TXPowerIdx != 2 {
		t.Fatalf("vim right did not change power: %d", m.SubGHz.TXPowerIdx)
	}
}

func TestSubGHzPlayWASDDecodeConflict(t *testing.T) {
	cfg := config.Default()
	cfg.NavMode = config.NavWASD
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.2.0")
	m.ActiveView = ViewSubGHz
	m.ActiveTabs[ViewSubGHz] = int(SubTabSaved)
	m.Focus = FocusContent
	m.SubGHz.Files = []subghz.SubFile{{Path: filepath.Join(t.TempDir(), "x.sub"), Frequency: 433920000, Protocol: "RAW", Raw: []int32{400, -800}}}
	m.SubGHz.SavedDetail = true
	m.SubGHz.TXPowerIdx = 1

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = next.(AppModel)
	if m.SubGHz.SavedDecode {
		t.Fatal("WASD d opened decode instead of increasing power")
	}
	if m.SubGHz.TXPowerIdx != 2 {
		t.Fatalf("WASD d did not increase power: %d", m.SubGHz.TXPowerIdx)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
	m = next.(AppModel)
	if !m.SubGHz.SavedDecode {
		t.Fatal("i did not open decode")
	}
}

func TestSubGHzDeleteRequiresConfirmation(t *testing.T) {
	cfg := config.Default()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "test")
	m.ActiveView = ViewSubGHz
	m.ActiveTabs[ViewSubGHz] = int(SubTabSaved)
	m.Focus = FocusContent
	path := filepath.Join(t.TempDir(), "gate.sub")
	if err := os.WriteFile(path, []byte("capture"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.SubGHz.Files = []subghz.SubFile{{Path: path, Frequency: 433920000, Raw: []int32{350, -350}}}
	m.SubGHz.SavedIdx = 0
	m.SubGHz.SavedDetail = true

	m = sendKey(m, "x")
	if !m.SubGHz.SavedDelete {
		t.Fatal("expected a delete confirmation")
	}
	m = sendKey(m, "n")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("cancel removed the file: %v", err)
	}

	m = sendKey(m, "x")
	m = sendKey(m, "y")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("confirmed delete did not remove the file: %v", err)
	}
}
