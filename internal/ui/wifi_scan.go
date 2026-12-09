package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/theme"
	"github.com/czhax/czhax/internal/wifi"
)

type WifiScanMode int

const (
	scanModeList WifiScanMode = iota
	scanModeActions
	scanModeDetail
	scanModePickIface
	scanModeSSID
	scanModePassword
	scanModePentest
	scanModeWPSMenu
	scanModeWPSPin
	scanModeWPSRun
)

type WifiScanAction int

const (
	wifiActConnect WifiScanAction = iota
	wifiActBoth
	wifiActHandshake
	wifiActDeauth
	wifiActWPS
	wifiActEvil
	wifiActDetail
	wifiActCount
)

// wifiActionItem is one row in the AP actions menu. Dispatch goes through the
// row's act value (never the row index), so display order and enum values can
// differ safely.
type wifiActionItem struct {
	act  WifiScanAction
	name string
	val  string
	warn bool
	ok   bool
}

var wifiActions = []wifiActionItem{
	{act: wifiActConnect, name: "Connect", val: "join", ok: true},
	{act: wifiActBoth, name: "Deauth + Capture", val: "loop", warn: true},
	{act: wifiActHandshake, name: "Handshake Capture", val: "until HS"},
	{act: wifiActDeauth, name: "Deauth AP", val: "manual", warn: true},
	{act: wifiActWPS, name: "WPS Attack (OneShot)", val: "oneshot", warn: true},
	{act: wifiActEvil, name: "Evil Twin (clone)", val: "twin", warn: true},
	{act: wifiActDetail, name: "Network Details", val: "info"},
}

// SelectedAction returns the action for the highlighted actions-menu row.
func (v WifiScanView) SelectedAction() (WifiScanAction, bool) {
	if v.ActionCursor < 0 || v.ActionCursor >= len(wifiActions) {
		return 0, false
	}
	return wifiActions[v.ActionCursor].act, true
}

type WifiScanView struct {
	Mode         WifiScanMode
	PrevMode     WifiScanMode
	DetailReturn WifiScanMode
	ASCII        bool
	Interfaces   []wifi.Interface
	ScanIface    string
	Scanning     bool
	HasScanned   bool
	ScanErr      string
	Networks     []wifi.Network
	Cursor       int
	ActionCursor int
	DetailScroll int
	ScanKey      string

	IfaceCursor  int
	ConnectIface string
	SSIDInput    string
	Password     string
	ShowPassword bool
	Connecting   bool
	ConnectErr   string

	PentestMode       wifi.PentestMode
	PentestReturn     WifiScanMode
	PentestActive     bool
	PentestStopping   bool
	PentestStarted    time.Time
	PentestDuration   time.Duration // listen window between deauth bursts (Both mode)
	PentestElapsed    time.Duration
	PentestResult     wifi.PentestResult
	PentestErr        string
	PentestCancel     context.CancelFunc
	PentestProgressCh chan wifi.PentestResult
	PentestTriggerCh  chan struct{}

	Note      string
	NoteIsErr bool
	Marquee   Marquee

	// Connected tracks the active link per interface so each adapter shows only
	// its own associated network.
	Connected map[string]wifi.Interface

	// Network coloring and OneShot integration.
	ColorMode  string
	OneShot    wifi.OneShot
	VulnList   []string
	WPSByIface map[string]map[string]wifi.WPSInfo
	WPSFetched map[string]time.Time
	WPSLoading map[string]bool
	WPSNote    string

	WPSMenuCursor int
	WPSMenuReturn WifiScanMode
	WPSPinInput   string
	WPSMethod     string
	WPSActive     bool
	WPSCancel     context.CancelFunc
	WPSScript     string
	WPSArgs       []string
	WPSLines      []string
	WPSSeq        int
	WPSElapsed    time.Duration
	WPSStarted    time.Time
	WPSProgressCh chan string
	WPSErr        string
	WPSDone       string
	WPSOutput     string

	WPSFoundPIN  string
	WPSFoundPSK  string
	WPSFoundSSID string
	UseWPSCreds  bool
}

// scanKey returns the active rescan shortcut ("s" by default, "r" in WASD mode).
func (v WifiScanView) scanKey() string {
	if v.ScanKey != "" {
		return v.ScanKey
	}
	return "s"
}

// ActiveLink reports the network associated on iface (if any).
func (v WifiScanView) ActiveLink(iface string) (wifi.Interface, bool) {
	if v.Connected == nil {
		return wifi.Interface{}, false
	}
	inf, ok := v.Connected[iface]
	if !ok || strings.TrimSpace(inf.SSID) == "" {
		return wifi.Interface{}, false
	}
	return inf, true
}

// NetworkInUse reports whether n is the network the selected interface is
// associated with. Falls back to scan-provided data when the association for
// this interface is unknown.
func (v WifiScanView) NetworkInUse(n wifi.Network) bool {
	inf, ok := v.ActiveLink(v.EffectiveScanIface())
	if !ok {
		return n.InUse
	}
	if strings.TrimSpace(inf.SSID) != "" && strings.EqualFold(strings.TrimSpace(inf.SSID), strings.TrimSpace(n.SSID)) {
		return true
	}
	return false
}

func NewWifiScanView() WifiScanView {
	return WifiScanView{
		ScanIface:    "wlan0",
		ShowPassword: true,
	}
}

func (v WifiScanView) IsTextInput() bool {
	return v.Mode == scanModePassword || v.Mode == scanModeSSID || v.Mode == scanModeWPSPin
}

func (v WifiScanView) EffectiveScanIface() string {
	if strings.TrimSpace(v.ScanIface) != "" {
		return v.ScanIface
	}
	return "wlan0"
}

func (v WifiScanView) AvailableIfaces() []wifi.Interface {
	if len(v.Interfaces) > 0 {
		return v.Interfaces
	}
	return []wifi.Interface{{Name: v.EffectiveScanIface(), Mode: "managed"}}
}

func (v *WifiScanView) SyncInterfaces(ifaces []wifi.Interface) {
	v.Interfaces = ifaces
	if v.Connected == nil {
		v.Connected = make(map[string]wifi.Interface, len(ifaces))
	}
	present := make(map[string]bool, len(ifaces))
	for _, inf := range ifaces {
		present[inf.Name] = true
		v.Connected[inf.Name] = inf
	}
	for name := range v.Connected {
		if !present[name] {
			delete(v.Connected, name)
		}
	}
	if len(ifaces) == 0 {
		if strings.TrimSpace(v.ScanIface) == "" {
			v.ScanIface = "wlan0"
		}
		v.IfaceCursor = 0
		return
	}
	foundScan := false
	hasWlan0 := false
	for _, inf := range ifaces {
		if inf.Name == v.ScanIface {
			foundScan = true
		}
		if inf.Name == "wlan0" {
			hasWlan0 = true
		}
	}
	if !foundScan {
		if hasWlan0 {
			v.ScanIface = "wlan0"
		} else {
			v.ScanIface = ifaces[0].Name
		}
	}
	v.IfaceCursor = clampIndex(v.IfaceCursor, len(ifaces))
}

func (v *WifiScanView) CycleScanIface(delta int) {
	ifaces := v.AvailableIfaces()
	if len(ifaces) <= 1 {
		return
	}
	cur := 0
	for i, inf := range ifaces {
		if inf.Name == v.EffectiveScanIface() {
			cur = i
			break
		}
	}
	next := (cur + delta + len(ifaces)) % len(ifaces)
	v.ScanIface = ifaces[next].Name
	v.ScanErr = ""
	v.Note = ""
	v.NoteIsErr = false
	v.recomputeInUse()
}

func (v *WifiScanView) StartScan() {
	v.Scanning = true
	v.ScanErr = ""
	v.Note = ""
	v.NoteIsErr = false
}

func (v *WifiScanView) SetScanResult(iface string, nets []wifi.Network, err error) {
	v.Scanning = false
	v.HasScanned = true
	if err != nil {
		v.ScanErr = err.Error()
		v.Note = err.Error()
		v.NoteIsErr = true
		return
	}
	v.ScanErr = ""
	prevBSSID := ""
	prevSSID := ""
	if v.Cursor >= 0 && v.Cursor < len(v.Networks) {
		prevBSSID = v.Networks[v.Cursor].BSSID
		prevSSID = v.Networks[v.Cursor].SSID
	}
	v.Networks = nets
	v.recomputeInUse()
	v.Cursor = 0
	if prevBSSID != "" || prevSSID != "" {
		for i, n := range nets {
			if (prevBSSID != "" && n.BSSID == prevBSSID) || (prevBSSID == "" && n.SSID == prevSSID) {
				v.Cursor = i
				break
			}
		}
	}
	v.DetailScroll = 0
}

// recomputeInUse re-marks the current list against the selected interface's
// association.
func (v *WifiScanView) recomputeInUse() {
	for i := range v.Networks {
		v.Networks[i].InUse = v.NetworkInUse(v.Networks[i])
	}
}

func (v *WifiScanView) MoveNetwork(delta int) {
	if len(v.Networks) == 0 {
		v.Cursor = 0
		return
	}
	v.Cursor = (v.Cursor + delta + len(v.Networks)) % len(v.Networks)
	v.Note = ""
	v.NoteIsErr = false
}

func (v WifiScanView) SelectedNetwork() (wifi.Network, bool) {
	if v.Cursor < 0 || v.Cursor >= len(v.Networks) {
		return wifi.Network{}, false
	}
	return v.Networks[v.Cursor], true
}

// StartPentest begins a handshake capture and/or deauth run against the
// selected AP. The returned context is cancelled by StopPentest or Esc.
func (v *WifiScanView) StartPentest(mode wifi.PentestMode) (context.Context, wifi.PentestRequest, bool) {
	net, ok := v.SelectedNetwork()
	if !ok || v.PentestActive || strings.TrimSpace(net.BSSID) == "" {
		return nil, wifi.PentestRequest{}, false
	}
	// Both mode listens for 30s between deauth bursts; the other modes run
	// until the handshake is captured or the user stops them.
	duration := 30 * time.Second
	if mode != wifi.PentestBoth {
		duration = 0
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.PentestCancel = cancel
	v.PentestReturn = v.Mode
	v.Mode = scanModePentest
	v.PentestMode = mode
	v.PentestActive = true
	v.PentestStopping = false
	v.PentestStarted = time.Now()
	v.PentestDuration = duration
	v.PentestElapsed = 0
	v.PentestResult = wifi.PentestResult{}
	v.PentestErr = ""
	v.PentestProgressCh = make(chan wifi.PentestResult, 1)
	v.PentestTriggerCh = make(chan struct{}, 8)
	v.Note = ""
	v.NoteIsErr = false
	req := wifi.PentestRequest{
		ScanIface:     v.EffectiveScanIface(),
		BSSID:         net.BSSID,
		SSID:          net.SSID,
		Channel:       wifi.ChannelNumber(net),
		Mode:          mode,
		Duration:      duration,
		DeauthTrigger: v.PentestTriggerCh,
	}
	return ctx, req, true
}

// TriggerDeauth asks a running deauth-mode pentest to inject one burst. Keys
// held down generate repeated key events, so holding a key keeps deauthing.
func (v *WifiScanView) TriggerDeauth() bool {
	if !v.PentestActive || v.PentestMode != wifi.PentestDeauth || v.PentestTriggerCh == nil {
		return false
	}
	select {
	case v.PentestTriggerCh <- struct{}{}:
		return true
	default:
		return false
	}
}

func (v *WifiScanView) StopPentest() {
	if v.PentestCancel != nil {
		v.PentestCancel()
	}
	v.PentestStopping = true
}

func (v *WifiScanView) SetPentestProgress(res wifi.PentestResult) {
	if !v.PentestActive {
		return
	}
	v.PentestResult = res
	if !v.PentestStarted.IsZero() {
		v.PentestElapsed = time.Since(v.PentestStarted)
	}
}

func (v *WifiScanView) SetPentestResult(res wifi.PentestResult, err error) {
	v.PentestActive = false
	v.PentestStopping = false
	v.PentestProgressCh = nil
	v.PentestTriggerCh = nil
	if v.PentestCancel != nil {
		v.PentestCancel()
		v.PentestCancel = nil
	}
	v.PentestResult = res
	if !v.PentestStarted.IsZero() {
		v.PentestElapsed = time.Since(v.PentestStarted)
	}
	switch {
	case err != nil && errors.Is(err, context.Canceled):
		v.PentestErr = ""
		v.Note = "Stopped"
		v.NoteIsErr = false
	case err != nil:
		v.PentestErr = err.Error()
		v.Note = "Pentest failed"
		v.NoteIsErr = true
	case res.HandshakeComplete:
		v.Note = "Handshake captured"
		v.NoteIsErr = false
	case res.EAPOLFrames > 0:
		v.Note = fmt.Sprintf("Captured %d EAPOL frames", res.EAPOLFrames)
		v.NoteIsErr = false
	case res.DeauthFrames > 0:
		v.Note = fmt.Sprintf("Sent %d deauth frames", res.DeauthFrames)
		v.NoteIsErr = false
	default:
		v.Note = "No handshake captured"
		v.NoteIsErr = true
	}
}

func (v *WifiScanView) OpenActions() bool {
	if _, ok := v.SelectedNetwork(); !ok {
		return false
	}
	v.Mode = scanModeActions
	v.ActionCursor = 0
	v.ConnectErr = ""
	v.Note = ""
	v.NoteIsErr = false
	return true
}

func (v *WifiScanView) MoveAction(delta int) {
	v.ActionCursor = (v.ActionCursor + delta + len(wifiActions)) % len(wifiActions)
	v.Note = ""
	v.NoteIsErr = false
}

func (v *WifiScanView) OpenDetail(fromMode WifiScanMode) bool {
	if _, ok := v.SelectedNetwork(); !ok {
		return false
	}
	v.DetailReturn = fromMode
	v.Mode = scanModeDetail
	v.DetailScroll = 0
	v.ConnectErr = ""
	v.Note = ""
	v.NoteIsErr = false
	return true
}

func (v *WifiScanView) MoveDetailScroll(delta, w, h int, pal theme.Palette) {
	net, ok := v.SelectedNetwork()
	if !ok {
		v.DetailScroll = 0
		return
	}
	detailH := max(1, h-1)
	if h >= 10 {
		detailH = max(1, h-2)
	}
	total := len(v.buildDetailRows(w, pal, net))
	maxScroll := max(0, total-detailH)
	v.DetailScroll += delta
	if v.DetailScroll < 0 {
		v.DetailScroll = 0
	}
	if v.DetailScroll > maxScroll {
		v.DetailScroll = maxScroll
	}
}

// BeginConnect prepares the connect flow for the selected network. The interface
// was already chosen when the scan was started, so it is reused and the
// interface picker is not shown again.
//
// It returns true when the caller should start the connection immediately
// (open network, or WPS credentials already recovered).
func (v *WifiScanView) BeginConnect(fromMode WifiScanMode) bool {
	if _, ok := v.SelectedNetwork(); !ok || v.Connecting {
		return false
	}
	v.PrevMode = fromMode
	v.ConnectErr = ""
	v.Password = ""
	v.SSIDInput = ""
	v.ShowPassword = true
	v.Note = ""
	v.NoteIsErr = false

	// Use the interface the user scanned with; only fall back when it is gone.
	iface := strings.TrimSpace(v.EffectiveScanIface())
	if iface == "" || !v.ifaceAvailable(iface) {
		iface = strings.TrimSpace(v.ConnectIface)
	}
	if iface == "" || !v.ifaceAvailable(iface) {
		if ifaces := v.AvailableIfaces(); len(ifaces) > 0 {
			iface = ifaces[0].Name
		}
	}
	if iface == "" {
		v.ConnectErr = "No WiFi interface"
		return false
	}
	v.ConnectIface = iface
	return v.advanceConnect()
}

// ifaceAvailable reports whether name is one of the discovered interfaces.
func (v WifiScanView) ifaceAvailable(name string) bool {
	for _, inf := range v.AvailableIfaces() {
		if inf.Name == name {
			return true
		}
	}
	return false
}

// advanceConnect moves the flow past the interface choice: SSID entry for a
// hidden network, the passphrase prompt, or straight to connecting.
func (v *WifiScanView) advanceConnect() (startConnect bool) {
	net, ok := v.SelectedNetwork()
	if !ok {
		v.Mode = scanModeList
		return false
	}
	if v.UseWPSCreds && strings.TrimSpace(v.WPSFoundPSK) != "" {
		v.Password = v.WPSFoundPSK
		v.Connecting = true
		return true
	}
	if strings.TrimSpace(net.SSID) == "" {
		v.Mode = scanModeSSID
		v.SSIDInput = ""
		return false
	}
	if strings.EqualFold(net.ShortSecurity(), "Open") {
		v.Connecting = true
		return true
	}
	v.Mode = scanModePassword
	v.Password = ""
	return false
}

func (v *WifiScanView) MoveIfaceCursor(delta int) {
	ifaces := v.AvailableIfaces()
	if len(ifaces) == 0 {
		v.IfaceCursor = 0
		return
	}
	v.IfaceCursor = (v.IfaceCursor + delta + len(ifaces)) % len(ifaces)
}

// ConfirmConnectIface applies the interface chosen in the picker (kept for the
// deliberate override path) and continues the connect flow.
func (v *WifiScanView) ConfirmConnectIface() (startConnect bool) {
	ifaces := v.AvailableIfaces()
	idx := clampIndex(v.IfaceCursor, len(ifaces))
	v.ConnectIface = ifaces[idx].Name
	v.ConnectErr = ""
	return v.advanceConnect()
}

func (v *WifiScanView) HandleTextKey(msg tea.KeyMsg) (submit bool, handled bool) {
	if !v.IsTextInput() || v.Connecting {
		return false, false
	}

	switch msg.Type {
	case tea.KeyEnter:
		if v.Mode == scanModeWPSPin {
			if strings.TrimSpace(v.WPSPinInput) == "" {
				v.WPSNote = "Enter a WPS PIN first"
				return false, true
			}
			v.WPSNote = ""
			return true, true
		}
		if v.Mode == scanModeSSID {
			if strings.TrimSpace(v.SSIDInput) == "" {
				v.ConnectErr = "Enter an SSID first"
				return false, true
			}
			v.ConnectErr = ""
			net, _ := v.SelectedNetwork()
			if strings.EqualFold(net.ShortSecurity(), "Open") {
				v.Connecting = true
				return true, true
			}
			v.Mode = scanModePassword
			return false, true
		}
		v.Connecting = true
		v.ConnectErr = ""
		return true, true

	case tea.KeyTab:
		if v.Mode == scanModePassword {
			v.ShowPassword = !v.ShowPassword
		}
		return false, true

	case tea.KeyBackspace, tea.KeyDelete:
		if v.Mode == scanModeWPSPin {
			v.WPSPinInput = dropLastRune(v.WPSPinInput)
		} else if v.Mode == scanModeSSID {
			v.SSIDInput = dropLastRune(v.SSIDInput)
		} else {
			v.Password = dropLastRune(v.Password)
		}
		v.ConnectErr = ""
		return false, true

	case tea.KeyCtrlU:
		if v.Mode == scanModeWPSPin {
			v.WPSPinInput = ""
		} else if v.Mode == scanModeSSID {
			v.SSIDInput = ""
		} else {
			v.Password = ""
		}
		v.ConnectErr = ""
		return false, true

	case tea.KeySpace:
		if v.Mode == scanModeWPSPin {
			v.WPSPinInput += " "
		} else if v.Mode == scanModeSSID {
			v.SSIDInput += " "
		} else {
			v.Password += " "
		}
		v.ConnectErr = ""
		return false, true

	case tea.KeyRunes:
		s := string(msg.Runes)
		if v.Mode == scanModeWPSPin {
			v.WPSPinInput += s
		} else if v.Mode == scanModeSSID {
			v.SSIDInput += s
		} else {
			v.Password += s
		}
		v.ConnectErr = ""
		return false, true
	}

	return false, true
}

func (v WifiScanView) BuildConnectRequest() wifi.ConnectRequest {
	net, _ := v.SelectedNetwork()
	ssid := net.SSID
	hidden := false
	if strings.TrimSpace(ssid) == "" {
		if v.UseWPSCreds && strings.TrimSpace(v.WPSFoundSSID) != "" {
			ssid = strings.TrimSpace(v.WPSFoundSSID)
		} else {
			ssid = strings.TrimSpace(v.SSIDInput)
		}
		hidden = true
	}
	iface := strings.TrimSpace(v.ConnectIface)
	if iface == "" {
		iface = v.EffectiveScanIface()
	}
	return wifi.ConnectRequest{
		Iface:    iface,
		SSID:     ssid,
		BSSID:    net.BSSID,
		Password: v.Password,
		Security: net.Security,
		Hidden:   hidden,
	}
}

func (v *WifiScanView) SetConnectResult(req wifi.ConnectRequest, err error) {
	v.Connecting = false
	if err != nil {
		v.ConnectErr = err.Error()
		v.Note = err.Error()
		v.NoteIsErr = true
		return
	}
	v.UseWPSCreds = false
	v.Password = ""
	v.SSIDInput = ""
	v.ConnectErr = ""
	name := req.SSID
	if name == "" {
		name = req.BSSID
	}
	v.Note = fmt.Sprintf("Connected %s (%s)", name, req.Iface)
	v.NoteIsErr = false

	// Remember the association for this interface only: another adapter must
	// keep showing its own network as the connected one.
	if v.Connected == nil {
		v.Connected = make(map[string]wifi.Interface)
	}
	inf := v.Connected[req.Iface]
	inf.Name = req.Iface
	inf.SSID = req.SSID
	v.Connected[req.Iface] = inf
	for i := range v.Networks {
		v.Networks[i].InUse = v.NetworkInUse(v.Networks[i])
	}

	if v.PrevMode == scanModeDetail {
		v.Mode = scanModeDetail
	} else {
		v.Mode = scanModeList
	}
}

func (v *WifiScanView) HandleEsc() bool {
	switch v.Mode {
	case scanModeWPSRun:
		if v.WPSActive {
			v.StopWPSRun()
		} else {
			v.Mode = scanModeWPSMenu
			v.WPSDone = ""
		}
		return true
	case scanModeWPSPin:
		v.WPSPinInput = ""
		v.WPSNote = ""
		v.Mode = scanModeWPSMenu
		return true
	case scanModeWPSMenu:
		v.WPSNote = ""
		v.Mode = v.WPSMenuReturn
		return true
	case scanModePentest:
		if v.PentestActive {
			v.StopPentest()
			return true
		}
		v.PentestErr = ""
		v.Mode = v.PentestReturn
		return true
	case scanModePassword:
		v.Password = ""
		v.ConnectErr = ""
		v.Connecting = false
		if net, ok := v.SelectedNetwork(); ok && strings.TrimSpace(net.SSID) == "" {
			v.Mode = scanModeSSID
		} else {
			v.Mode = v.PrevMode
		}
		return true
	case scanModeSSID:
		v.SSIDInput = ""
		v.ConnectErr = ""
		v.Connecting = false
		v.Mode = v.PrevMode
		return true
	case scanModePickIface:
		v.ConnectErr = ""
		v.Connecting = false
		v.UseWPSCreds = false
		v.Mode = v.PrevMode
		return true
	case scanModeDetail:
		v.ConnectErr = ""
		if v.DetailReturn != scanModeList {
			v.Mode = v.DetailReturn
		} else {
			v.Mode = scanModeList
		}
		return true
	case scanModeActions:
		v.ConnectErr = ""
		v.Note = ""
		v.NoteIsErr = false
		v.Mode = scanModeList
		return true
	default:
		return false
	}
}

func (v WifiScanView) RenderLines(w, h int, pal theme.Palette, focused bool) []string {
	switch v.Mode {
	case scanModeActions:
		return v.renderActions(w, h, pal, focused)
	case scanModeDetail:
		return v.renderDetail(w, h, pal, focused)
	case scanModePickIface:
		return v.renderPickIface(w, h, pal, focused)
	case scanModeSSID:
		return v.renderSSIDInput(w, h, pal)
	case scanModePassword:
		return v.renderPasswordInput(w, h, pal)
	case scanModePentest:
		return v.renderPentest(w, h, pal)
	case scanModeWPSMenu:
		return v.renderWPSMenu(w, h, pal, focused)
	case scanModeWPSPin:
		return v.renderWPSPin(w, h, pal)
	case scanModeWPSRun:
		return v.renderWPSRun(w, h, pal)
	default:
		return v.renderList(w, h, pal, focused)
	}
}

func (v WifiScanView) renderList(w, h int, pal theme.Palette, focused bool) []string {
	accent := styleAccent(pal)
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)
	sel := styleSelected(pal)

	ifaces := v.AvailableIfaces()
	ifaceName := v.EffectiveScanIface()
	ifaceBands := ""
	for _, inf := range ifaces {
		if inf.Name == ifaceName {
			ifaceBands = inf.Bands
			break
		}
	}

	title := "WiFi " + ifaceName
	if len(ifaces) > 1 {
		if v.ASCII {
			title += "<>"
		} else {
			title += "◂▸"
		}
	}
	title += " · " + v.ColorModeLabel()
	if ifaceBands != "" && len(title)+1+len(ifaceBands) <= w-8 {
		title += " " + ifaceBands
	}

	var badge string
	switch {
	case v.Connecting || v.Scanning:
		badge = RenderBadge(BadgeRun, pal)
	case v.ScanErr != "":
		badge = RenderBadge(BadgeErr, pal)
	case v.HasScanned:
		badge = RenderInfoBadge(fmt.Sprintf("%d APs", len(v.Networks)), pal)
	default:
		badge = RenderBadge(BadgeIdle, pal)
	}

	header := PaneHeaderMarquee(title, badge, w, pal, v.Marquee)
	if h <= 1 {
		return v.Marquee.SplitLinesPadded([]string{header}, w, h)
	}

	hasStatus := v.Note != "" || v.WPSNote != ""
	listH := h - 1
	if hasStatus && h >= 4 {
		listH = h - 2
	}

	lines := []string{header}

	switch {
	case v.Scanning && len(v.Networks) == 0:
		lines = append(lines, " "+warn.Render(v.Marquee.Truncate("Scanning "+ifaceName+"…", max(6, w-1))))

	case v.ScanErr != "" && len(v.Networks) == 0:
		lines = append(lines, " "+danger.Render("Scan failed"))
		lines = append(lines, " "+muted.Render(v.Marquee.Truncate(v.ScanErr, max(6, w-1))))
		lines = append(lines, " "+muted.Render(v.scanKey()+": retry"))

	case len(v.Networks) == 0:
		if !v.HasScanned {
			lines = append(lines, " "+muted.Render("No scan yet"))
			lines = append(lines, " "+muted.Render(v.Marquee.Truncate(v.scanKey()+" / Ent: scan "+ifaceName, max(6, w-1))))
		} else {
			lines = append(lines, " "+muted.Render(v.Marquee.Truncate("No networks on "+ifaceName, max(6, w-1))))
			lines = append(lines, " "+muted.Render(v.scanKey()+": rescan"))
		}

	default:
		start, end := ScrollWindow(len(v.Networks), v.Cursor, listH)
		for i := start; i < end; i++ {
			n := v.Networks[i]
			selected := i == v.Cursor

			secLbl := compactSec(n.ShortSecurity(), w)
			sigTxt := fmt.Sprintf("%3d%%", n.Signal)
			rightPlain := sigTxt + " " + secLbl
			rightPlainW := lipgloss.Width(rightPlain)
			ssidW := max(4, w-3-rightPlainW-1)
			ssidTxt := v.Marquee.FitLine(n.DisplaySSID(), ssidW)
			inUse := v.NetworkInUse(n)
			ssidColor := v.NetworkColor(n, pal)
			ssidStyle := lipgloss.NewStyle().Foreground(ssidColor)

			mark := " "
			if inUse {
				mark = "*"
			}
			pfxPlain := SelectionMarker(selected, v.ASCII)
			if selected && focused {
				row := fmt.Sprintf("%s%s%s %s", pfxPlain, mark, ssidTxt, rightPlain)
				lines = append(lines, sel.Render(FitLine(row, w)))
			} else {
				pfx := pfxPlain
				if selected {
					pfx = accent.Render(pfxPlain)
				}
				markView := mark
				if inUse {
					markView = ok.Render("*")
				}
				ssidStyled := ssidStyle.Render(ssidTxt)
				if strings.TrimSpace(n.SSID) == "" {
					ssidStyled = muted.Render(ssidTxt)
				}
				sigStyle := danger
				if n.Signal >= 60 {
					sigStyle = ok
				} else if n.Signal >= 30 {
					sigStyle = warn
				}
				row := pfx + markView + ssidStyled + " " + sigStyle.Render(sigTxt) + " " + muted.Render(secLbl)
				lines = append(lines, row)
			}
		}
	}

	if hasStatus && h >= 4 {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		if v.Note != "" {
			st := ok
			if v.NoteIsErr {
				st = danger
			}
			lines = append(lines, " "+st.Render(v.Marquee.Truncate(v.Note, max(6, w-1))))
		} else if v.WPSNote != "" {
			lines = append(lines, " "+warn.Render(v.Marquee.Truncate(v.WPSNote, max(6, w-1))))
		}
	}

	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v WifiScanView) renderActions(w, h int, pal theme.Palette, focused bool) []string {
	net, ok := v.SelectedNetwork()
	if !ok {
		return v.renderList(w, h, pal, focused)
	}

	okStyle := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)

	sigStyle := danger
	if net.Signal >= 60 {
		sigStyle = okStyle
	} else if net.Signal >= 30 {
		sigStyle = warn
	}
	badge := sigStyle.Render(fmt.Sprintf("%d%%", net.Signal)) + " " + muted.Render(compactSec(net.ShortSecurity(), w))
	header := PaneHeaderMarquee(DrillTitle(net.DisplaySSID(), v.ASCII), badge, w, pal, v.Marquee)
	if h <= 1 {
		return v.Marquee.SplitLinesPadded([]string{header}, w, h)
	}

	lines := []string{header}
	if h >= 9 {
		sub := joinNonEmpty(" · ", net.BSSID, prefixIfNonEmpty("ch ", net.Channel))
		if sub == "" {
			sub = net.ShortSecurity()
		}
		lines = append(lines, " "+muted.Render(v.Marquee.Truncate(sub, max(6, w-1))))
	}

	items := wifiActions
	hasNote := v.Note != "" && h >= 4
	listH := h - len(lines)
	if hasNote {
		listH--
	}
	if listH < 1 {
		listH = 1
	}

	cursor := clampIndex(v.ActionCursor, len(items))
	start, end := ScrollWindow(len(items), cursor, listH)
	for i := start; i < end; i++ {
		it := items[i]
		valStyle := muted
		if it.ok {
			valStyle = okStyle
		} else if it.warn {
			valStyle = warn
		}
		lines = append(lines, MenuRow(it.name, it.val, i == cursor, focused, v.ASCII, valStyle, w, pal))
	}

	if hasNote {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		st := okStyle
		if v.NoteIsErr {
			st = danger
		}
		lines = append(lines, " "+st.Render(v.Marquee.Truncate(v.Note, max(6, w-1))))
	}

	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v WifiScanView) buildDetailRows(w int, pal theme.Palette, net wifi.Network) []string {
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)
	txt := styleText(pal)

	const labelW = 6
	valW := max(6, w-labelW-2)

	ssidVal := txt.Render(v.Marquee.Truncate(net.DisplaySSID(), valW))
	if strings.TrimSpace(net.SSID) == "" {
		ssidVal = muted.Render("<hidden>")
	}

	bssidVal := muted.Render("n/a")
	if net.BSSID != "" {
		bssidVal = txt.Render(v.Marquee.Truncate(net.BSSID, valW))
	}

	sigStr := fmt.Sprintf("%d%%", net.Signal)
	if net.HasRSSI {
		sigStr = fmt.Sprintf("%d%% (%d dBm)", net.Signal, net.RSSI)
	}
	sigStyle := danger
	if net.Signal >= 60 {
		sigStyle = ok
	} else if net.Signal >= 30 {
		sigStyle = warn
	}

	secStr := net.Security
	if strings.TrimSpace(secStr) == "" {
		secStr = "Open"
	}

	stateVal := muted.Render("Available")
	if v.NetworkInUse(net) {
		stateVal = ok.Render("Connected")
	}

	rows := []string{
		PaneRowStyled("SSID", ssidVal, labelW, w, pal),
		PaneRowStyled("BSSID", bssidVal, labelW, w, pal),
		PaneRowStyled("Signal", sigStyle.Render(v.Marquee.Truncate(sigStr, valW)), labelW, w, pal),
		PaneRowStyled("Sec", txt.Render(v.Marquee.Truncate(secStr, valW)), labelW, w, pal),
		PaneRowStyled("State", stateVal, labelW, w, pal),
	}

	chanStr := joinNonEmpty(" · ", prefixIfNonEmpty("ch ", net.Channel), net.Freq)
	if chanStr != "" {
		rows = append(rows, PaneRowStyled("Chan", txt.Render(v.Marquee.Truncate(chanStr, valW)), labelW, w, pal))
	}
	if net.Rate != "" {
		rows = append(rows, PaneRowStyled("Rate", txt.Render(v.Marquee.Truncate(net.Rate, valW)), labelW, w, pal))
	}
	if net.Mode != "" {
		rows = append(rows, PaneRowStyled("Mode", txt.Render(v.Marquee.Truncate(net.Mode, valW)), labelW, w, pal))
	}
	rows = append(rows, PaneRowStyled("ScanIf", muted.Render(v.Marquee.Truncate(v.EffectiveScanIface(), valW)), labelW, w, pal))
	if info, ok := v.WPSInfoFor(net); ok {
		wpsVal := info.Label()
		if !info.WPS {
			wpsVal = "not advertised"
		} else if info.Vulnerable(v.VulnList) {
			wpsVal += " · vuln"
		}
		rows = append(rows, PaneRowStyled("WPS", txt.Render(v.Marquee.Truncate(wpsVal, valW)), labelW, w, pal))
	}

	return rows
}

func (v WifiScanView) renderDetail(w, h int, pal theme.Palette, focused bool) []string {
	net, ok := v.SelectedNetwork()
	if !ok {
		return v.renderList(w, h, pal, focused)
	}

	okStyle := styleSuccessBold(pal)
	danger := styleDangerBold(pal)

	header := PaneHeaderMarquee(DrillTitle(net.DisplaySSID(), v.ASCII), RenderInfoBadge(compactSec(net.ShortSecurity(), w), pal), w, pal, v.Marquee)
	if h <= 1 {
		return v.Marquee.SplitLinesPadded([]string{header}, w, h)
	}

	hasNote := v.Note != "" && h >= 4
	detailH := h - 1
	if hasNote {
		detailH = h - 2
	}

	rows := v.buildDetailRows(w, pal, net)
	maxS := max(0, len(rows)-detailH)
	sc := min(v.DetailScroll, maxS)
	end := min(len(rows), sc+detailH)

	lines := []string{header}
	lines = append(lines, rows[sc:end]...)

	if hasNote {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		st := okStyle
		if v.NoteIsErr {
			st = danger
		}
		lines = append(lines, " "+st.Render(v.Marquee.Truncate(v.Note, max(6, w-1))))
	}

	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v WifiScanView) renderPickIface(w, h int, pal theme.Palette, focused bool) []string {
	net, _ := v.SelectedNetwork()
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)

	badge := RenderBadge(BadgeIdle, pal)
	if v.Connecting {
		badge = RenderBadge(BadgeRun, pal)
	}
	lines := []string{
		PaneHeaderMarquee(DrillTitle("Connect · "+net.DisplaySSID(), v.ASCII), badge, w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.Connecting {
		lines = append(lines, " "+warn.Render(v.Marquee.Truncate("Connecting via "+v.ConnectIface+"…", max(6, w-1))))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	hasErr := v.ConnectErr != "" && h >= 4
	listH := h - 1
	if hasErr {
		listH--
	}

	ifaces := v.AvailableIfaces()
	cursor := clampIndex(v.IfaceCursor, len(ifaces))
	start, end := ScrollWindow(len(ifaces), cursor, max(1, listH))
	for i := start; i < end; i++ {
		inf := ifaces[i]
		stPlain := "DOWN"
		stStyle := danger
		if inf.Up {
			stStyle = ok
			if inf.SSID != "" {
				stPlain = "UP:" + inf.SSID
			} else {
				stPlain = "UP"
			}
		} else if strings.EqualFold(inf.Mode, "monitor") {
			stPlain = "MON"
			stStyle = warn
		}
		stPlain = v.Marquee.Truncate(stPlain, max(4, w/2-1))
		lines = append(lines, MenuRow(inf.Name, stPlain, i == cursor, focused, v.ASCII, stStyle, w, pal))
	}

	if hasErr {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		lines = append(lines, " "+danger.Render(v.Marquee.Truncate(v.ConnectErr, max(6, w-1))))
	}

	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v WifiScanView) renderSSIDInput(w, h int, pal theme.Palette) []string {
	warn := styleWarningBold(pal)
	net, _ := v.SelectedNetwork()
	if v.Connecting {
		return v.Marquee.SplitLinesPadded([]string{
			PaneHeaderMarquee(DrillTitle("Hidden AP ("+v.ConnectIface+")", v.ASCII), RenderBadge(BadgeRun, pal), w, pal, v.Marquee),
			" " + warn.Render(v.Marquee.Truncate("Connecting via "+v.ConnectIface+"…", max(6, w-1))),
		}, w, h)
	}
	extra := ""
	if net.BSSID != "" {
		extra = "BSSID: " + net.BSSID
	}
	return RenderPrompt(PromptOpts{
		Title:    DrillTitle("Hidden AP ("+v.ConnectIface+")", v.ASCII),
		Subtitle: "Enter SSID:",
		Value:    v.SSIDInput,
		Extra:    extra,
		Err:      v.ConnectErr,
		Focused:  true,
	}, w, h, pal, v.Marquee)
}

func (v WifiScanView) renderPasswordInput(w, h int, pal theme.Palette) []string {
	net, _ := v.SelectedNetwork()
	warn := styleWarningBold(pal)

	ssid := net.SSID
	if strings.TrimSpace(ssid) == "" {
		ssid = v.SSIDInput
	}
	title := DrillTitle(ssid+" ("+v.ConnectIface+")", v.ASCII)
	if v.Connecting {
		return v.Marquee.SplitLinesPadded([]string{
			PaneHeaderMarquee(title, RenderBadge(BadgeRun, pal), w, pal, v.Marquee),
			" " + warn.Render(v.Marquee.Truncate("Connecting "+ssid+"…", max(6, w-1))),
			PaneRow("Iface", v.ConnectIface, 6, w, pal),
		}, w, h)
	}

	disp := v.Password
	if !v.ShowPassword {
		disp = strings.Repeat("•", utf8.RuneCountInString(v.Password))
	}
	return RenderPrompt(PromptOpts{
		Title:    title,
		Subtitle: "Password (blank=saved):",
		Value:    disp,
		Extra:    "Sec: " + net.ShortSecurity(),
		Err:      v.ConnectErr,
		Focused:  true,
	}, w, h, pal, v.Marquee)
}

func (v WifiScanView) renderPentest(w, h int, pal theme.Palette) []string {
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)
	txt := styleText(pal)

	net, _ := v.SelectedNetwork()
	res := v.PentestResult

	badge := RenderBadge(BadgeIdle, pal)
	switch {
	case v.PentestActive:
		badge = RenderBadge(BadgeRun, pal)
	case v.PentestErr != "":
		badge = RenderBadge(BadgeErr, pal)
	case res.HandshakeComplete || res.EAPOLFrames > 0 || res.DeauthFrames > 0:
		badge = RenderBadge(BadgeReady, pal)
	}

	lines := []string{
		PaneHeaderMarquee(DrillTitle("Pentest · "+v.PentestMode.String(), v.ASCII), badge, w, pal, v.Marquee),
	}
	const labelW = 6
	valW := max(6, w-labelW-2)

	ssid := net.DisplaySSID()
	if strings.TrimSpace(net.SSID) == "" {
		ssid = "<hidden>"
	}
	lines = append(lines, PaneRow("AP", ssid, labelW, w, pal))

	if h >= 4 {
		iface := res.MonitorIface
		if iface == "" {
			iface = v.EffectiveScanIface()
		}
		ch := res.Channel
		if ch == 0 {
			ch = wifi.ChannelNumber(net)
		}
		radio := iface
		if ch > 0 {
			radio += fmt.Sprintf(" · ch %d", ch)
		}
		lines = append(lines, PaneRow("Radio", radio, labelW, w, pal))
	}

	if h >= 5 {
		state := muted.Render("done")
		phase := ""
		switch {
		case v.PentestActive && v.PentestStopping:
			state = warn.Render("stopping…")
		case v.PentestActive:
			elapsed := v.PentestElapsed
			if elapsed <= 0 && !v.PentestStarted.IsZero() {
				elapsed = time.Since(v.PentestStarted)
			}
			switch v.PentestMode {
			case wifi.PentestDeauth:
				state = warn.Render("ready")
				phase = "any key = deauth"
			case wifi.PentestBoth:
				state = warn.Render("listening")
				window := v.PentestDuration
				if window <= 0 {
					window = 30 * time.Second
				}
				next := window - (elapsed % window)
				phase = fmt.Sprintf("deauth in %ds", int(next.Seconds()+0.5))
			default:
				state = warn.Render("listening")
				phase = "until handshake"
			}
			phase = fmt.Sprintf("%ds · %s", int(elapsed.Seconds()), phase)
		case v.PentestErr != "":
			state = danger.Render("failed")
		case res.HandshakeComplete:
			state = ok.Render("handshake")
		case res.EAPOLFrames > 0:
			state = ok.Render("eapol")
		case res.DeauthFrames > 0:
			state = ok.Render("sent")
		case v.Note == "Stopped":
			state = muted.Render("stopped")
		case v.Note == "No handshake captured":
			state = warn.Render("no capture")
		}
		line := state
		if phase != "" {
			line += " " + muted.Render(v.Marquee.Truncate(phase, max(6, valW-lipgloss.Width(state)-1)))
		}
		lines = append(lines, PaneRowStyled("State", line, labelW, w, pal))
	}

	if h >= 6 {
		stat := fmt.Sprintf("EAPOL %d", res.EAPOLFrames)
		if v.PentestMode != wifi.PentestHandshake || res.DeauthFrames > 0 {
			stat += fmt.Sprintf(" · Deauth %d", res.DeauthFrames)
		}
		lines = append(lines, PaneRowStyled("Count", txt.Render(stat), labelW, w, pal))
	}

	if v.PentestErr != "" {
		lines = append(lines, " "+danger.Render(v.Marquee.Truncate(v.PentestErr, max(6, w-1))))
	} else if res.CapturePath != "" && !v.PentestActive {
		lines = append(lines, PaneRowStyled("Saved", ok.Render(v.Marquee.Truncate(filepath.Base(res.CapturePath), valW)), labelW, w, pal))
	}

	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func compactSec(s string, w int) string {
	if s == "WPA2/3" && w < 40 {
		return "W2/3"
	}
	return Truncate(s, 6)
}

func prefixIfNonEmpty(prefix, s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return prefix + s
}

func dropLastRune(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return ""
	}
	return string(r[:len(r)-1])
}

func tailWindow(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[len(r)-maxRunes:])
}
