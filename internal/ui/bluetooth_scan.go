package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/bluetooth"
	"github.com/czhax/czhax/internal/files"
	"github.com/czhax/czhax/internal/oui"
	"github.com/czhax/czhax/internal/theme"
	"github.com/czhax/czhax/internal/workdir"
)

type BTViewMode int

const (
	btModeList BTViewMode = iota
	btModeActions
	btModeDetail
	btModeRunning
	btModeCWMenu
	btModeCWAudio
	btModeCWRecord
	btModeCWTarget
)

type BTActionKind int

const (
	btActCarwhisperer BTActionKind = iota
	btActWhisperPair
	btActL2Flood
	btActDetail
)

type btActionItem struct {
	kind BTActionKind
	name string
	val  string
	warn bool
	ok   bool
}

type cwActionKind int

const (
	cwTap cwActionKind = iota
	cwPlayAudio
	cwRecordMessage
	cwTarget
	cwStart
	cwBack
)

type cwActionItem struct {
	kind cwActionKind
	name string
	val  string
	warn bool
	ok   bool
}

var cwActions = []cwActionItem{
	{kind: cwTap, name: "Tap (record mic)", val: "toggle"},
	{kind: cwPlayAudio, name: "Play audio", val: "select"},
	{kind: cwRecordMessage, name: "Record message", val: "temp+send", warn: true},
	{kind: cwTarget, name: "Target", val: "edit"},
	{kind: cwStart, name: "Start", val: "run", ok: true},
	{kind: cwBack, name: "Back", val: "esc"},
}

// BTActionOptions controls one Carwhisperer run.
type BTActionOptions struct {
	Record   bool
	PlayPath string
}

var btActions = []btActionItem{
	{kind: btActCarwhisperer, name: "Carwhisperer", val: "audio", warn: true},
	{kind: btActWhisperPair, name: "WhisperPair", val: "fast pair"},
	{kind: btActL2Flood, name: "l2ping Flood", val: "flood", warn: true},
	{kind: btActDetail, name: "Device Details", val: "info", ok: true},
}

// BluetoothScanView is the Bluetooth equivalent of WifiScanView: it lists
// nearby peers, exposes a per-device action menu, and streams running tool
// output.
type BluetoothScanView struct {
	Mode         BTViewMode
	PrevMode     BTViewMode
	DetailReturn BTViewMode
	ASCII        bool

	WorkDir string

	Adapters      []bluetooth.Adapter
	AdapterIdx    int
	AdapterManual bool
	ScanMode      bluetooth.ScanMode

	Scanning   bool
	HasScanned bool
	ScanErr    string
	Devices    []bluetooth.Device
	Cursor     int

	ActionCursor   int
	DetailScroll   int
	ScanKey        string
	PendingInfoFor string

	CWReturn       BTViewMode
	CWCursor       int
	CWTap          bool
	CWPlay         bool
	CWRecordMsg    bool
	CWPlayPath     string
	CWPlayName     string
	CWStartTap     bool
	CWTarget       string
	CWTargetInput  string
	CWAudio        []files.Entry
	CWAudioCur     int
	CWRecord       bool
	CWRecordSeq    int
	CWRecordAt     time.Time
	CWRecordFor    time.Duration
	CWRecordPath   string
	CWRecordCancel context.CancelFunc
	CWRecordErr    string
	CWDiscardMsg   bool

	RunKind       BTActionKind
	RunDevice     bluetooth.Device
	RunActive     bool
	RunStopping   bool
	RunSeq        int
	RunStarted    time.Time
	RunElapsed    time.Duration
	RunLines      []string
	RunErr        string
	RunRecordPath string
	RunPlayPath   string
	RunProgressCh chan string
	RunCancel     context.CancelFunc

	Note      string
	NoteIsErr bool
	Marquee   Marquee
}

func NewBluetoothScanView() BluetoothScanView {
	return BluetoothScanView{ScanMode: bluetooth.ScanBoth}
}

// scanKey returns the active rescan shortcut ("s" by default, "r" in WASD mode).
func (v BluetoothScanView) scanKey() string {
	if v.ScanKey != "" {
		return v.ScanKey
	}
	return "s"
}

func (v BluetoothScanView) IsTextInput() bool { return false }

func (v BluetoothScanView) EffectiveHCI() string {
	if len(v.Adapters) == 0 {
		return "hci0"
	}
	idx := clampIndex(v.AdapterIdx, len(v.Adapters))
	return v.Adapters[idx].Name
}

func (v BluetoothScanView) EffectiveAdapter() (bluetooth.Adapter, bool) {
	if len(v.Adapters) == 0 {
		return bluetooth.Adapter{}, false
	}
	return v.Adapters[clampIndex(v.AdapterIdx, len(v.Adapters))], true
}

func (v BluetoothScanView) EffectiveController() string {
	if a, ok := v.EffectiveAdapter(); ok {
		return strings.TrimSpace(a.Address)
	}
	return ""
}

func (v *BluetoothScanView) SyncAdapters(adapters []bluetooth.Adapter) {
	prevHCI := v.EffectiveHCI()
	prev := ""
	if a, ok := v.EffectiveAdapter(); ok {
		prev = a.Name
	}
	v.Adapters = adapters
	if len(adapters) == 0 {
		v.AdapterIdx = 0
		return
	}
	found := -1
	if v.AdapterManual {
		for i, a := range adapters {
			if a.Name == prev {
				found = i
				break
			}
		}
	}
	if found < 0 {
		// Prefer a USB Bluetooth card for SCO/Carwhisperer; the onboard UART
		// controller on the Cardputer often cannot establish eSCO.
		for i, a := range adapters {
			if strings.EqualFold(a.Bus, "USB") && a.Up {
				found = i
				break
			}
		}
	}
	if found < 0 {
		for i, a := range adapters {
			if a.Name == "hci0" {
				found = i
				break
			}
		}
	}
	if found < 0 {
		found = 0
	}
	v.AdapterIdx = found
	if v.Scanning && v.EffectiveHCI() != prevHCI {
		// The first scan may have started before adapters were enumerated.
		v.Scanning = false
		v.Devices = nil
		v.HasScanned = false
	}
}

func (v *BluetoothScanView) CycleAdapter(delta int) {
	if len(v.Adapters) <= 1 {
		return
	}
	v.AdapterManual = true
	v.AdapterIdx = (clampIndex(v.AdapterIdx, len(v.Adapters)) + delta + len(v.Adapters)) % len(v.Adapters)
	v.Devices = nil
	v.Cursor = 0
	v.HasScanned = false
	v.ScanErr = ""
	v.Note = ""
	v.NoteIsErr = false
	if a, ok := v.EffectiveAdapter(); ok && strings.TrimSpace(a.Name) != "" {
		v.Note = "Adapter " + a.Name
	}
}

func (v *BluetoothScanView) CycleScanMode(delta int) {
	modes := []bluetooth.ScanMode{bluetooth.ScanBoth, bluetooth.ScanLE, bluetooth.ScanClassic}
	cur := 0
	for i, m := range modes {
		if m == v.ScanMode {
			cur = i
			break
		}
	}
	v.ScanMode = modes[(cur+delta+len(modes))%len(modes)]
	v.ScanErr = ""
	v.Note = "Scan mode: " + v.ScanMode.String()
	v.NoteIsErr = false
}

func (v *BluetoothScanView) StartScan() {
	v.Scanning = true
	v.ScanErr = ""
	v.Note = ""
	v.NoteIsErr = false
}

func (v *BluetoothScanView) SetScanResult(devices []bluetooth.Device, err error) {
	v.Scanning = false
	v.HasScanned = true
	if err != nil {
		v.ScanErr = err.Error()
		v.Note = err.Error()
		v.NoteIsErr = true
		return
	}
	v.ScanErr = ""
	devices = bluetooth.SortDevices(append([]bluetooth.Device(nil), devices...))
	prevAddr := ""
	if v.Cursor >= 0 && v.Cursor < len(v.Devices) {
		prevAddr = v.Devices[v.Cursor].Address
	}
	v.Devices = devices
	if len(devices) == 0 {
		v.Cursor = 0
		v.Note = "No devices on " + v.EffectiveHCI()
		v.NoteIsErr = false
		return
	}
	found := 0
	if prevAddr != "" {
		for i, d := range devices {
			if d.Address == prevAddr {
				found = i
				break
			}
		}
	}
	v.Cursor = found
	v.Note = fmt.Sprintf("%d devices on %s", len(devices), v.EffectiveHCI())
	v.NoteIsErr = false
}

func (v *BluetoothScanView) MoveDevice(delta int) {
	if len(v.Devices) == 0 {
		v.Cursor = 0
		return
	}
	v.Cursor = (v.Cursor + delta + len(v.Devices)) % len(v.Devices)
	v.Note = ""
	v.NoteIsErr = false
}

func (v BluetoothScanView) SelectedDevice() (bluetooth.Device, bool) {
	if v.Cursor < 0 || v.Cursor >= len(v.Devices) {
		return bluetooth.Device{}, false
	}
	return v.Devices[v.Cursor], true
}

func (v *BluetoothScanView) OpenActions() bool {
	if _, ok := v.SelectedDevice(); !ok {
		return false
	}
	v.Mode = btModeActions
	v.ActionCursor = 0
	v.Note = ""
	v.NoteIsErr = false
	return true
}

func (v *BluetoothScanView) MoveAction(delta int) {
	v.ActionCursor = (v.ActionCursor + delta + len(btActions)) % len(btActions)
	v.Note = ""
	v.NoteIsErr = false
}

func (v BluetoothScanView) SelectedAction() (BTActionKind, bool) {
	if v.ActionCursor < 0 || v.ActionCursor >= len(btActions) {
		return 0, false
	}
	return btActions[v.ActionCursor].kind, true
}

func (v *BluetoothScanView) OpenCWMenu() bool {
	dev, ok := v.SelectedDevice()
	if !ok {
		return false
	}
	v.CWReturn = v.Mode
	v.Mode = btModeCWMenu
	v.CWCursor = 0
	v.CWTap = false
	v.CWPlay = false
	v.CWRecordMsg = false
	v.CWPlayPath = ""
	v.CWPlayName = ""
	v.CWTarget = dev.Address
	v.CWTargetInput = dev.Address
	if dev.Kind != "Classic" {
		for _, other := range v.Devices {
			if other.Kind != "Classic" {
				continue
			}
			if sameSuffix(dev.Address, other.Address) || (dev.DisplayName() != "" && strings.EqualFold(dev.DisplayName(), other.DisplayName())) {
				v.CWTarget = other.Address
				v.CWTargetInput = other.Address
				break
			}
		}
	}
	v.Note = ""
	v.NoteIsErr = false
	if v.CWTarget != dev.Address {
		v.Note = "Using Classic address " + v.CWTarget
	} else if dev.Kind == "BLE" {
		v.Note = "BLE address: set Target to the public Classic address if RFCOMM fails"
	}
	return true
}

func (v *BluetoothScanView) MoveCW(delta int) {
	v.CWCursor = (v.CWCursor + delta + len(cwActions)) % len(cwActions)
	v.Note = ""
	v.NoteIsErr = false
}

func (v BluetoothScanView) SelectedCW() (cwActionKind, bool) {
	if v.CWCursor < 0 || v.CWCursor >= len(cwActions) {
		return 0, false
	}
	return cwActions[v.CWCursor].kind, true
}

func (v *BluetoothScanView) StartCWTargetEdit() {
	v.CWTargetInput = v.CWTarget
	v.Mode = btModeCWTarget
	v.Note = ""
	v.NoteIsErr = false
}

func (v *BluetoothScanView) HandleCWTargetKey(msg tea.KeyMsg) {
	switch msg.Type {
	case tea.KeyBackspace, tea.KeyDelete:
		v.CWTargetInput = dropLastRune(v.CWTargetInput)
	case tea.KeyCtrlU:
		v.CWTargetInput = ""
	case tea.KeySpace:
		v.CWTargetInput += " "
	case tea.KeyRunes:
		v.CWTargetInput += string(msg.Runes)
	}
}

func (v *BluetoothScanView) ConfirmCWTarget() bool {
	addr := strings.ToUpper(strings.TrimSpace(v.CWTargetInput))
	addr = strings.ReplaceAll(addr, "-", ":")
	if !bluetooth.IsBDAddr(addr) {
		v.Note = "Enter a valid AA:BB:CC:DD:EE:FF address"
		v.NoteIsErr = true
		return false
	}
	// If the user pasted the BLE random address (no IEEE OUI), prefer a
	// visible Classic peer with the same last-5 octets.
	if oui.Lookup(addr) == "" {
		for _, other := range v.Devices {
			if other.Kind == "Classic" && sameSuffix(addr, other.Address) {
				addr = other.Address
				break
			}
		}
	}
	v.CWTarget = addr
	v.Mode = btModeCWMenu
	v.Note = "Target: " + addr
	if oui.Lookup(addr) == "" {
		v.Note += " (not a public OUI)"
		v.NoteIsErr = true
	}
	return true
}

func (v *BluetoothScanView) OpenCWAudio() bool {
	root := v.workRoot()
	_ = workdir.Ensure(root)
	out := []files.Entry{}
	// user/audio first (on top), then user/recordings.
	if entries, err := files.ListAudio(workdir.Audio(root)); err == nil {
		for _, e := range entries {
			e.Rel = "audio/" + e.Rel
			out = append(out, e)
		}
	}
	if entries, err := files.ListAudio(workdir.Recordings(root)); err == nil {
		for _, e := range entries {
			e.Rel = "rec/" + e.Rel
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		v.Note = "No audio in user/audio or user/recordings"
		v.NoteIsErr = true
	}
	v.CWAudio = out
	v.CWAudioCur = 0
	v.Mode = btModeCWAudio
	if len(out) > 0 {
		v.Note = ""
		v.NoteIsErr = false
	}
	return true
}

func (v BluetoothScanView) workRoot() string {
	root := v.WorkDir
	if strings.TrimSpace(root) == "" {
		root = workdir.Resolve("")
	}
	return root
}

func (v *BluetoothScanView) MoveCWAudio(delta int) {
	if len(v.CWAudio) == 0 {
		v.CWAudioCur = 0
		return
	}
	v.CWAudioCur = (v.CWAudioCur + delta + len(v.CWAudio)) % len(v.CWAudio)
}

func (v BluetoothScanView) SelectedCWAudio() (files.Entry, bool) {
	if v.CWAudioCur < 0 || v.CWAudioCur >= len(v.CWAudio) {
		return files.Entry{}, false
	}
	return v.CWAudio[v.CWAudioCur], true
}

func (v *BluetoothScanView) SetCWAudio(e files.Entry) {
	v.CWPlay = true
	v.CWPlayPath = e.Path
	v.CWPlayName = e.Rel
	v.Mode = btModeCWMenu
	v.Note = "Audio: " + e.Rel
	v.NoteIsErr = false
}

func (v *BluetoothScanView) ToggleCW(kind cwActionKind) {
	switch kind {
	case cwTap:
		v.CWTap = !v.CWTap
	case cwPlayAudio:
		v.CWPlay = !v.CWPlay
		if v.CWPlay {
			v.CWRecordMsg = false
		} else {
			v.CWPlayPath = ""
			v.CWPlayName = ""
		}
	case cwRecordMessage:
		v.CWRecordMsg = !v.CWRecordMsg
		if v.CWRecordMsg {
			v.CWPlay = false
			v.CWPlayPath = ""
			v.CWPlayName = ""
		}
	}
}

func (v BluetoothScanView) CWOptions() BTActionOptions {
	return BTActionOptions{
		Record:   v.CWTap,
		PlayPath: v.CWPlayPath,
	}
}

func (v *BluetoothScanView) StartCWRecord() (context.Context, int, string, bool) {
	if v.CWRecord {
		return nil, 0, "", false
	}
	root := v.workRoot()
	ctx, cancel := context.WithCancel(context.Background())
	v.CWRecordSeq++
	v.CWStartTap = v.CWTap
	// Recorded messages are throwaway payloads for the SCO link: keep them in
	// temp/ so nothing is left behind in the user's library.
	v.CWRecordPath = filepath.Join(workdir.Temp(root), "cw-message.wav")
	_ = os.MkdirAll(workdir.Temp(root), 0o755)
	_ = os.Remove(v.CWRecordPath)
	v.CWRecord = true
	v.CWRecordAt = time.Now()
	v.CWRecordFor = 0
	v.CWRecordErr = ""
	v.CWDiscardMsg = false
	v.CWRecordCancel = cancel
	v.Mode = btModeCWRecord
	return ctx, v.CWRecordSeq, v.CWRecordPath, true
}

// CleanupCWMessage removes the temporary recorded message and converted PCM so
// no artifacts are left on disk.
func (v *BluetoothScanView) CleanupCWMessage() {
	root := v.workRoot()
	paths := []string{
		v.CWRecordPath,
		filepath.Join(workdir.Temp(root), "cw-message.wav"),
		v.ConvertPath(),
	}
	for _, p := range paths {
		if strings.TrimSpace(p) != "" {
			_ = os.Remove(p)
		}
	}
	v.CWRecordPath = ""
}

func (v *BluetoothScanView) StopCWRecord() {
	if v.CWRecordCancel != nil {
		v.CWRecordCancel()
	}
}

func (v *BluetoothScanView) FinishCWRecord(seq int, err error) {
	if seq != v.CWRecordSeq {
		return
	}
	v.CWRecord = false
	v.CWRecordCancel = nil
	if !v.CWRecordAt.IsZero() {
		v.CWRecordFor = time.Since(v.CWRecordAt)
	}
	if err != nil {
		v.CWRecordErr = err.Error()
		v.Note = "Mic recording failed"
		v.NoteIsErr = true
		v.Mode = btModeCWMenu
		return
	}
	v.Mode = btModeCWMenu
}

func (v *BluetoothScanView) ConvertPath() string {
	return filepath.Join(workdir.Temp(v.workRoot()), "playback.raw")
}

func (v *BluetoothScanView) OpenDetail(fromMode BTViewMode) bool {
	dev, ok := v.SelectedDevice()
	if !ok {
		return false
	}
	v.DetailReturn = fromMode
	v.Mode = btModeDetail
	v.DetailScroll = 0
	v.PendingInfoFor = dev.Address
	v.Note = ""
	v.NoteIsErr = false
	return true
}

func (v *BluetoothScanView) MoveDetailScroll(delta, w, h int, pal theme.Palette) {
	dev, ok := v.SelectedDevice()
	if !ok {
		v.DetailScroll = 0
		return
	}
	detailH := max(1, h-1)
	if h >= 10 {
		detailH = max(1, h-2)
	}
	total := len(v.buildDetailRows(w, pal, dev))
	maxScroll := max(0, total-detailH)
	v.DetailScroll += delta
	if v.DetailScroll < 0 {
		v.DetailScroll = 0
	}
	if v.DetailScroll > maxScroll {
		v.DetailScroll = maxScroll
	}
}

func (v *BluetoothScanView) MergeDeviceInfo(info bluetooth.Device) {
	if strings.TrimSpace(info.Address) == "" {
		return
	}
	for i := range v.Devices {
		if !strings.EqualFold(v.Devices[i].Address, info.Address) {
			continue
		}
		d := v.Devices[i]
		if info.Name != "" {
			d.Name = info.Name
		}
		if info.Alias != "" {
			d.Alias = info.Alias
		}
		if info.HasRSSI {
			d.RSSI = info.RSSI
			d.HasRSSI = true
		}
		if info.Kind != "" && d.Kind == "" {
			d.Kind = info.Kind
		}
		if info.Class != "" {
			d.Class = info.Class
		}
		if info.Icon != "" {
			d.Icon = info.Icon
		}
		if len(info.UUIDs) > 0 {
			d.UUIDs = info.UUIDs
		}
		d.Paired = d.Paired || info.Paired
		d.Trusted = d.Trusted || info.Trusted
		d.Connected = d.Connected || info.Connected
		d.FastPair = d.FastPair || info.FastPair
		v.Devices[i] = d
		return
	}
}

func (v *BluetoothScanView) StartAttack(kind BTActionKind, opts ...BTActionOptions) (context.Context, bluetooth.AttackRequest, int, chan string, bool) {
	dev, ok := v.SelectedDevice()
	if !ok || v.RunActive {
		return nil, bluetooth.AttackRequest{}, 0, nil, false
	}
	opt := BTActionOptions{}
	if len(opts) > 0 {
		opt = opts[0]
	}
	var backendKind bluetooth.AttackKind
	switch kind {
	case btActCarwhisperer:
		backendKind = bluetooth.AttackCarwhisperer
	case btActWhisperPair:
		backendKind = bluetooth.AttackWhisperPair
	case btActL2Flood:
		backendKind = bluetooth.AttackL2Flood
	default:
		return nil, bluetooth.AttackRequest{}, 0, nil, false
	}

	ctx, cancel := context.WithCancel(context.Background())
	v.PrevMode = v.Mode
	v.Mode = btModeRunning
	v.RunKind = kind
	v.RunDevice = dev
	if kind == btActCarwhisperer && bluetooth.IsBDAddr(v.CWTarget) {
		v.RunDevice.Address = strings.ToUpper(strings.TrimSpace(v.CWTarget))
	}
	v.RunActive = true
	v.RunStopping = false
	v.RunSeq++
	v.RunStarted = time.Now()
	v.RunElapsed = 0
	v.RunLines = nil
	v.RunErr = ""
	v.RunRecordPath = ""
	v.RunPlayPath = ""
	if kind == btActCarwhisperer {
		root := v.WorkDir
		if strings.TrimSpace(root) == "" {
			root = workdir.Resolve("")
		}
		if opt.Record {
			v.RunRecordPath = bluetooth.CarwhispererRecordPathIn(root, dev.Address)
		}
		v.RunPlayPath = opt.PlayPath
	}
	v.RunProgressCh = make(chan string, 64)
	v.RunCancel = cancel
	v.Note = ""
	v.NoteIsErr = false

	req := bluetooth.AttackRequest{
		Kind:       backendKind,
		HCI:        v.EffectiveHCI(),
		Address:    v.RunDevice.Address,
		AddrType:   dev.AddrType,
		Name:       dev.DisplayName(),
		Record:     opt.Record,
		RecordPath: v.RunRecordPath,
		PlayPath:   v.RunPlayPath,
		FastPair:   dev.FastPair,
		ModelID:    dev.ModelID,
	}
	return ctx, req, v.RunSeq, v.RunProgressCh, true
}

func (v *BluetoothScanView) ApplyAttackLine(seq int, line string) {
	if !v.RunActive || seq != v.RunSeq {
		return
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	v.RunLines = append(v.RunLines, line)
	if len(v.RunLines) > 500 {
		v.RunLines = append([]string(nil), v.RunLines[len(v.RunLines)-500:]...)
	}
	if !v.RunStarted.IsZero() {
		v.RunElapsed = time.Since(v.RunStarted)
	}
}

func (v *BluetoothScanView) DrainRunLines(seq int) {
	ch := v.RunProgressCh
	if ch == nil {
		return
	}
	for {
		select {
		case line, ok := <-ch:
			if !ok {
				return
			}
			v.ApplyAttackLine(seq, line)
		default:
			return
		}
	}
}

func (v *BluetoothScanView) FinishAttack(seq int, err error) {
	if seq != v.RunSeq {
		return
	}
	v.RunActive = false
	v.RunStopping = false
	v.RunProgressCh = nil
	if v.RunCancel != nil {
		v.RunCancel()
		v.RunCancel = nil
	}
	if !v.RunStarted.IsZero() {
		v.RunElapsed = time.Since(v.RunStarted)
	}
	switch {
	case err != nil && errors.Is(err, context.Canceled):
		v.RunErr = ""
		v.Note = "Stopped"
		v.NoteIsErr = false
	case err != nil:
		v.RunErr = err.Error()
		v.Note = "Attack failed"
		v.NoteIsErr = true
	default:
		v.RunErr = ""
		v.Note = v.attackLabel() + " done"
		v.NoteIsErr = false
	}
}

func (v *BluetoothScanView) StopAttack() {
	if v.RunCancel != nil {
		v.RunCancel()
	}
	v.RunStopping = true
}

func (v BluetoothScanView) attackLabel() string {
	if v.RunKind < 0 || int(v.RunKind) >= len(btActions) {
		return "Attack"
	}
	return btActions[v.RunKind].name
}

func (v *BluetoothScanView) HandleEsc() bool {
	switch v.Mode {
	case btModeCWTarget:
		v.Mode = btModeCWMenu
		return true
	case btModeCWRecord:
		if v.CWRecord {
			// Esc discards the take instead of sending it.
			v.CWDiscardMsg = true
			v.StopCWRecord()
			return true
		}
		v.Mode = btModeCWMenu
		return true
	case btModeCWAudio:
		v.Mode = btModeCWMenu
		return true
	case btModeCWMenu:
		v.Mode = v.CWReturn
		return true
	case btModeRunning:
		if v.RunActive {
			v.StopAttack()
			return true
		}
		v.RunErr = ""
		v.Mode = v.PrevMode
		return true
	case btModeDetail:
		if v.DetailReturn != btModeList {
			v.Mode = v.DetailReturn
		} else {
			v.Mode = btModeList
		}
		return true
	case btModeActions:
		v.Note = ""
		v.NoteIsErr = false
		v.Mode = btModeList
		return true
	default:
		return false
	}
}

func (v BluetoothScanView) RenderLines(w, h int, pal theme.Palette, focused bool) []string {
	switch v.Mode {
	case btModeActions:
		return v.renderActions(w, h, pal, focused)
	case btModeDetail:
		return v.renderDetail(w, h, pal, focused)
	case btModeRunning:
		return v.renderRunning(w, h, pal)
	case btModeCWMenu:
		return v.renderCWMenu(w, h, pal, focused)
	case btModeCWAudio:
		return v.renderCWAudio(w, h, pal, focused)
	case btModeCWRecord:
		return v.renderCWRecord(w, h, pal)
	case btModeCWTarget:
		return v.renderCWTarget(w, h, pal)
	default:
		return v.renderList(w, h, pal, focused)
	}
}

func (v BluetoothScanView) renderList(w, h int, pal theme.Palette, focused bool) []string {
	accent := styleAccent(pal)
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)
	sel := styleSelected(pal)

	hci := v.EffectiveHCI()
	title := "BT " + hci
	if len(v.Adapters) > 1 {
		if v.ASCII {
			title += "<>"
		} else {
			title += "◂▸"
		}
	}
	title += " · " + v.ScanMode.Short()

	var badge string
	switch {
	case v.Scanning:
		badge = RenderBadge(BadgeRun, pal)
	case v.ScanErr != "":
		badge = RenderBadge(BadgeErr, pal)
	case v.HasScanned:
		badge = RenderInfoBadge(fmt.Sprintf("%d devs", len(v.Devices)), pal)
	default:
		badge = RenderBadge(BadgeIdle, pal)
	}

	header := PaneHeaderMarquee(title, badge, w, pal, v.Marquee)
	if h <= 1 {
		return v.Marquee.SplitLinesPadded([]string{header}, w, h)
	}

	hasBottom := (v.Note != "" || v.ScanErr != "") && h >= 4
	listH := h - 1
	if hasBottom {
		listH = h - 2
	}

	lines := []string{header}

	switch {
	case v.Scanning && len(v.Devices) == 0:
		lines = append(lines, " "+warn.Render(v.Marquee.Truncate("Scanning "+hci+" ("+v.ScanMode.String()+")…", max(6, w-1))))

	case v.ScanErr != "" && len(v.Devices) == 0:
		lines = append(lines, " "+danger.Render("Scan failed"))
		lines = append(lines, " "+muted.Render(v.Marquee.Truncate(v.ScanErr, max(6, w-1))))
		lines = append(lines, " "+muted.Render(v.scanKey()+": retry"))

	case len(v.Devices) == 0:
		if !v.HasScanned {
			lines = append(lines, " "+muted.Render("No scan yet"))
			lines = append(lines, " "+muted.Render(v.Marquee.Truncate(v.scanKey()+" / Ent: scan "+hci, max(6, w-1))))
		} else {
			lines = append(lines, " "+muted.Render(v.Marquee.Truncate("No devices on "+hci, max(6, w-1))))
			lines = append(lines, " "+muted.Render(v.scanKey()+": rescan"))
		}

	default:
		start, end := ScrollWindow(len(v.Devices), v.Cursor, listH)
		for i := start; i < end; i++ {
			d := v.Devices[i]
			selected := i == v.Cursor

			kind := d.ShortKind()
			if d.FastPair {
				kind = "FP"
			}
			signal := d.SignalLabel()
			mark := " "
			if d.Connected {
				mark = "*"
			}
			rightPlain := fmt.Sprintf("%4s %s%s", signal, kind, mark)
			rightW := lipgloss.Width(rightPlain)
			nameW := max(4, w-3-rightW-1)
			nameTxt := v.Marquee.FitLine(d.DisplayName(), nameW)
			pfxPlain := SelectionMarker(selected, v.ASCII)

			if selected && focused {
				row := fmt.Sprintf("%s%s%s %s", pfxPlain, mark, nameTxt, rightPlain)
				lines = append(lines, sel.Render(FitLine(row, w)))
			} else {
				pfx := pfxPlain
				if selected {
					pfx = accent.Render(pfxPlain)
				}
				sigStyle := danger
				if d.HasRSSI {
					if d.RSSI >= -60 {
						sigStyle = ok
					} else if d.RSSI >= -80 {
						sigStyle = warn
					}
				} else {
					sigStyle = muted
				}
				kindStyle := muted
				switch {
				case d.FastPair:
					kindStyle = warn
				case d.Kind == "BLE":
					kindStyle = ok
				}
				markStyle := muted
				if d.Connected {
					markStyle = ok
				}
				row := pfx + markStyle.Render(mark) + nameTxt + " " + sigStyle.Render(fmt.Sprintf("%4s", signal)) + " " + kindStyle.Render(kind)
				lines = append(lines, row)
			}
		}
	}

	if hasBottom {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		if v.Note != "" {
			st := ok
			if v.NoteIsErr {
				st = danger
			}
			lines = append(lines, " "+st.Render(v.Marquee.Truncate(v.Note, max(6, w-1))))
		} else {
			lines = append(lines, " "+danger.Render(v.Marquee.Truncate(v.ScanErr, max(6, w-1))))
		}
	}

	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v BluetoothScanView) renderActions(w, h int, pal theme.Palette, focused bool) []string {
	dev, okDev := v.SelectedDevice()
	if !okDev {
		return v.renderList(w, h, pal, focused)
	}

	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)

	header := PaneHeaderMarquee(DrillTitle(dev.DisplayName(), v.ASCII), RenderInfoBadge(dev.Kind, pal), w, pal, v.Marquee)
	if h <= 1 {
		return v.Marquee.SplitLinesPadded([]string{header}, w, h)
	}

	lines := []string{header}
	if h >= 9 {
		sig := "n/a"
		if dev.HasRSSI {
			sig = fmt.Sprintf("%d dBm", dev.RSSI)
		}
		sub := joinNonEmpty(" · ", dev.Address, sig, dev.Kind)
		lines = append(lines, " "+muted.Render(v.Marquee.Truncate(sub, max(6, w-1))))
	}

	items := btActions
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
			valStyle = ok
		} else if it.warn {
			valStyle = warn
		}
		lines = append(lines, MenuRow(it.name, it.val, i == cursor, focused, v.ASCII, valStyle, w, pal))
	}

	if hasNote {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		st := ok
		if v.NoteIsErr {
			st = danger
		}
		lines = append(lines, " "+st.Render(v.Marquee.Truncate(v.Note, max(6, w-1))))
	}

	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v BluetoothScanView) buildDetailRows(w int, pal theme.Palette, d bluetooth.Device) []string {
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	muted := styleMuted(pal)
	txt := styleText(pal)

	const labelW = 7
	valW := max(6, w-labelW-2)
	val := func(s string) string {
		if strings.TrimSpace(s) == "" {
			return muted.Render("n/a")
		}
		return txt.Render(v.Marquee.Truncate(s, valW))
	}
	kind := d.Kind
	if kind == "" {
		kind = "BT"
	}

	rows := []string{
		PaneRowStyled("Name", val(d.DisplayName()), labelW, w, pal),
		PaneRowStyled("Address", val(d.Address), labelW, w, pal),
	}
	sig := "n/a"
	if d.HasRSSI {
		sig = fmt.Sprintf("%d dBm", d.RSSI)
	}
	rows = append(rows,
		PaneRowStyled("Signal", val(sig), labelW, w, pal),
		PaneRowStyled("Kind", val(kind), labelW, w, pal),
	)
	if d.Class != "" {
		rows = append(rows, PaneRowStyled("Class", val(d.Class), labelW, w, pal))
	}
	if d.Icon != "" {
		rows = append(rows, PaneRowStyled("Icon", val(d.Icon), labelW, w, pal))
	}
	fp := "no"
	if d.FastPair {
		fp = "yes"
		if d.HasModelID {
			fp = "yes · " + d.ModelIDString()
		}
	}
	fpStyle := muted
	if d.FastPair {
		fpStyle = warn
	}
	rows = append(rows, PaneRowStyled("FastPr", fpStyle.Render(v.Marquee.Truncate(fp, valW)), labelW, w, pal))
	if len(d.ServiceData) > 0 {
		rows = append(rows, PaneRowStyled("SvcData", muted.Render(fmt.Sprintf("%d bytes", len(d.ServiceData))), labelW, w, pal))
	}
	var flags []string
	if d.Paired {
		flags = append(flags, "paired")
	}
	if d.Trusted {
		flags = append(flags, "trusted")
	}
	if d.Connected {
		flags = append(flags, "connected")
	}
	flagStyle := muted
	if len(flags) > 0 {
		flagStyle = ok
	}
	rows = append(rows,
		PaneRowStyled("Flags", flagStyle.Render(v.Marquee.Truncate(joinNonEmpty(" · ", flags...), valW)), labelW, w, pal),
		PaneRowStyled("HCI", val(v.EffectiveHCI()), labelW, w, pal),
		PaneRowStyled("Mode", val(v.ScanMode.String()), labelW, w, pal),
	)
	for _, u := range d.UUIDs {
		rows = append(rows, PaneRowStyled("UUID", muted.Render(v.Marquee.Truncate(u, valW)), labelW, w, pal))
	}
	return rows
}

func (v BluetoothScanView) renderCWMenu(w, h int, pal theme.Palette, focused bool) []string {
	dev, okDev := v.SelectedDevice()
	if !okDev {
		return v.renderList(w, h, pal, focused)
	}
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)

	header := PaneHeaderMarquee(DrillTitle("Carwhisperer · "+dev.DisplayName(), v.ASCII), RenderInfoBadge(v.EffectiveHCI(), pal), w, pal, v.Marquee)
	if h <= 1 {
		return v.Marquee.SplitLinesPadded([]string{header}, w, h)
	}
	lines := []string{header}
	if h >= 9 {
		lines = append(lines, PaneRow("Target", v.CWTarget, 7, w, pal))
	}
	hasNote := v.Note != "" && h >= 4
	listH := h - len(lines)
	if hasNote {
		listH--
	}
	if listH < 1 {
		listH = 1
	}
	cursor := clampIndex(v.CWCursor, len(cwActions))
	start, end := ScrollWindow(len(cwActions), cursor, listH)
	for i := start; i < end; i++ {
		it := cwActions[i]
		check := ""
		switch it.kind {
		case cwTap:
			check = checkbox(v.CWTap)
		case cwPlayAudio:
			check = checkbox(v.CWPlay)
		case cwRecordMessage:
			check = checkbox(v.CWRecordMsg)
		}
		name := check + it.name
		val := it.val
		if it.kind == cwPlayAudio && v.CWPlay && v.CWPlayName != "" {
			val = filepath.Base(v.CWPlayName)
		}
		if it.kind == cwTarget && v.CWTarget != "" {
			val = v.CWTarget
		}
		valStyle := muted
		if it.ok {
			valStyle = ok
		} else if it.warn {
			valStyle = warn
		}
		lines = append(lines, MenuRow(name, val, i == cursor, focused, v.ASCII, valStyle, w, pal))
	}
	if hasNote {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		st := ok
		if v.NoteIsErr {
			st = danger
		}
		lines = append(lines, " "+st.Render(v.Marquee.Truncate(v.Note, max(6, w-1))))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func sameSuffix(a, b string) bool {
	pa := strings.Split(strings.ToUpper(a), ":")
	pb := strings.Split(strings.ToUpper(b), ":")
	if len(pa) != 6 || len(pb) != 6 {
		return false
	}
	return strings.Join(pa[1:], ":") == strings.Join(pb[1:], ":")
}

func checkbox(on bool) string {
	if on {
		return "[x] "
	}
	return "[ ] "
}

func (v BluetoothScanView) renderCWAudio(w, h int, pal theme.Palette, focused bool) []string {
	muted := styleMuted(pal)
	danger := styleDangerBold(pal)

	lines := []string{PaneHeaderMarquee(DrillTitle("Play Audio", v.ASCII), RenderInfoBadge(fmt.Sprintf("%d", len(v.CWAudio)), pal), w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	hasNote := v.Note != "" && h >= 4
	listH := h - 1
	if hasNote {
		listH--
	}
	if len(v.CWAudio) == 0 {
		root := v.WorkDir
		if strings.TrimSpace(root) == "" {
			root = workdir.Resolve("")
		}
		lines = append(lines, " "+muted.Render("No audio files in user/audio"))
		lines = append(lines, " "+muted.Render(v.Marquee.Truncate("Put audio in "+workdir.Audio(root), max(6, w-1))))
	} else {
		cursor := clampIndex(v.CWAudioCur, len(v.CWAudio))
		start, end := ScrollWindow(len(v.CWAudio), cursor, max(1, listH))
		for i := start; i < end; i++ {
			e := v.CWAudio[i]
			right := files.HumanSize(e.Size)
			lines = append(lines, MenuRow(e.Rel, right, i == cursor, focused, v.ASCII, muted, w, pal))
		}
	}
	if hasNote {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		lines = append(lines, " "+danger.Render(v.Marquee.Truncate(v.Note, max(6, w-1))))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v BluetoothScanView) renderCWTarget(w, h int, pal theme.Palette) []string {
	errMsg := ""
	if v.NoteIsErr {
		errMsg = v.Note
	}
	return RenderPrompt(PromptOpts{
		Title:    DrillTitle("Carwhisperer Target", v.ASCII),
		Subtitle: "AA:BB:CC:DD:EE:FF",
		Value:    v.CWTargetInput,
		Err:      errMsg,
		Focused:  true,
	}, w, h, pal, v.Marquee)
}

func (v BluetoothScanView) renderCWRecord(w, h int, pal theme.Palette) []string {
	warn := styleWarningBold(pal)
	muted := styleMuted(pal)
	lines := []string{
		PaneHeaderMarquee(DrillTitle("Record Message", v.ASCII), RenderBadge(BadgeRun, pal), w, pal, v.Marquee),
		PaneRow("Target", v.CWTarget, 7, w, pal),
		" " + warn.Render(fmt.Sprintf("● REC %s", formatClock(int(v.CWRecordFor.Seconds())))),
		" " + muted.Render(v.Marquee.Truncate("Temp only · not saved", max(6, w-1))),
	}
	if v.CWRecordErr != "" {
		lines = append(lines, " "+styleDangerBold(pal).Render(v.Marquee.Truncate(v.CWRecordErr, max(6, w-1))))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v BluetoothScanView) renderDetail(w, h int, pal theme.Palette, focused bool) []string {
	dev, ok := v.SelectedDevice()
	if !ok {
		return v.renderList(w, h, pal, focused)
	}

	okStyle := styleSuccessBold(pal)
	danger := styleDangerBold(pal)

	header := PaneHeaderMarquee(DrillTitle(dev.DisplayName(), v.ASCII), RenderInfoBadge(dev.Kind, pal), w, pal, v.Marquee)
	if h <= 1 {
		return v.Marquee.SplitLinesPadded([]string{header}, w, h)
	}

	hasNote := v.Note != "" && h >= 4
	detailH := h - 1
	if hasNote {
		detailH = h - 2
	}

	rows := v.buildDetailRows(w, pal, dev)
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

func (v BluetoothScanView) renderRunning(w, h int, pal theme.Palette) []string {
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)

	label := v.attackLabel()
	badge := RenderBadge(BadgeRun, pal)
	if !v.RunActive {
		switch {
		case v.RunErr != "":
			badge = RenderBadge(BadgeErr, pal)
		case v.Note == "Stopped":
			badge = RenderBadge(BadgeIdle, pal)
		default:
			badge = RenderBadge(BadgeReady, pal)
		}
	}
	lines := []string{
		PaneHeaderMarquee(DrillTitle("Attack · "+label, v.ASCII), badge, w, pal, v.Marquee),
	}
	target := v.RunDevice.DisplayName() + " · " + v.RunDevice.Address
	const labelW = 6
	valW := max(6, w-labelW-2)
	lines = append(lines, PaneRow("Target", target, labelW, w, pal))

	if h >= 4 {
		state := muted.Render("done")
		phase := ""
		switch {
		case v.RunActive && v.RunStopping:
			state = warn.Render("stopping…")
		case v.RunActive:
			state = warn.Render("running")
			phase = fmt.Sprintf("%ds", int(v.RunElapsed.Seconds()))
		case v.RunErr != "":
			state = danger.Render("failed")
		case v.Note == "Stopped":
			state = muted.Render("stopped")
		default:
			state = ok.Render("done")
		}
		line := state
		if phase != "" {
			line += " " + muted.Render(v.Marquee.Truncate(phase, max(4, valW-lipgloss.Width(state)-1)))
		}
		lines = append(lines, PaneRowStyled("State", line, labelW, w, pal))
	}

	if v.RunRecordPath != "" && h >= 5 {
		lines = append(lines, PaneRowStyled("Record", muted.Render(v.Marquee.Truncate(v.RunRecordPath, valW)), labelW, w, pal))
	}
	if v.RunPlayPath != "" && h >= 6 {
		lines = append(lines, PaneRowStyled("Play", muted.Render(v.Marquee.Truncate(filepath.Base(v.RunPlayPath), valW)), labelW, w, pal))
	}
	if v.RunErr != "" {
		lines = append(lines, " "+danger.Render(v.Marquee.Truncate(v.RunErr, max(6, w-1))))
	}

	outH := h - len(lines)
	if outH > 0 {
		if len(v.RunLines) == 0 {
			lines = append(lines, " "+muted.Render("Starting…"))
		} else {
			start := max(0, len(v.RunLines)-outH)
			for _, raw := range v.RunLines[start:] {
				lines = append(lines, " "+muted.Render(v.Marquee.Truncate(raw, max(6, w-1))))
			}
		}
	}

	return v.Marquee.SplitLinesPadded(lines, w, h)
}
