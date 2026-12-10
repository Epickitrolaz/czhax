package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/czhax/czhax/internal/theme"
	"github.com/czhax/czhax/internal/wifi"
)

// wifiCrackMode is the crack tab's screen state.
type wifiCrackMode int

const (
	crackModeSetup wifiCrackMode = iota
	crackModeRunning
	crackModeDone
	crackModePickCapture
	crackModePickWordlist
)

type wifiCrackField int

const (
	crackFieldCapture wifiCrackField = iota
	crackFieldWordlist
	crackFieldEngine
	crackFieldStart
)

// WifiCrackView is the WiFi -> Crack tab: convert a capture to hashcat 22000
// and crack it on-device with a small wordlist.
type WifiCrackView struct {
	WorkDir     string
	CaptureDir  string
	WordlistDir string

	Captures    []string
	Wordlists   []string
	CaptureIdx  int
	WordlistIdx int
	Engine      wifi.CrackEngine
	Cursor      int
	PickCursor  int

	Mode    wifiCrackMode
	Active  bool
	Seq     int
	Cancel  context.CancelFunc
	Ch      chan string
	Lines   []string
	Result  wifi.CrackResult
	Err     string
	Started time.Time
	Elapsed time.Duration
	Note    string

	ASCII   bool
	Marquee Marquee
}

func NewWifiCrackView(workDir, captureDir, wordlistDir string) WifiCrackView {
	v := WifiCrackView{WorkDir: workDir, CaptureDir: captureDir, WordlistDir: wordlistDir}
	v.Reload()
	return v
}

// Reload rescans the capture and wordlist directories while keeping the
// current selection by name.
func (v *WifiCrackView) Reload() {
	prevCap, prevList := v.CurrentCaptureName(), v.CurrentWordlistName()
	v.Captures = wifi.ListCaptures(v.CaptureDir)
	v.Wordlists = wifi.ListWordlists(v.WordlistDir)
	v.CaptureIdx = 0
	for i, n := range v.Captures {
		if n == prevCap {
			v.CaptureIdx = i
			break
		}
	}
	v.WordlistIdx = 0
	for i, n := range v.Wordlists {
		if n == prevList {
			v.WordlistIdx = i + 1
			break
		}
	}
	if v.WordlistIdx > len(v.Wordlists) {
		v.WordlistIdx = 0
	}
}

func (v WifiCrackView) CurrentCaptureName() string {
	if v.CaptureIdx >= 0 && v.CaptureIdx < len(v.Captures) {
		return v.Captures[v.CaptureIdx]
	}
	return ""
}

func (v WifiCrackView) CurrentWordlistName() string {
	if v.WordlistIdx == 0 {
		return ""
	}
	if i := v.WordlistIdx - 1; i >= 0 && i < len(v.Wordlists) {
		return v.Wordlists[i]
	}
	return ""
}

func (v WifiCrackView) wordlistLabel() string {
	if v.WordlistIdx == 0 {
		return wifi.BuiltinWordlistName
	}
	if n := v.CurrentWordlistName(); n != "" {
		return n
	}
	return "none"
}

// CurrentWordlist resolves the selected list to a path, creating the built-in
// list on first use.
func (v WifiCrackView) CurrentWordlist() (string, error) {
	if v.WordlistIdx == 0 {
		return wifi.EnsureBuiltinWordlist(v.WordlistDir)
	}
	name := v.CurrentWordlistName()
	if name == "" {
		return "", fmt.Errorf("no wordlist selected")
	}
	return filepath.Join(v.WordlistDir, name), nil
}

func (v WifiCrackView) engineLabel() string {
	if v.Engine != wifi.CrackAuto {
		return v.Engine.String()
	}
	if d := wifi.DefaultCrackEngine(); d != wifi.CrackAuto {
		return "Auto · " + d.String()
	}
	return "Auto"
}

// pickerCount returns the number of rows in the open picker.
func (v WifiCrackView) pickerCount() int {
	if v.Mode == crackModePickCapture {
		return len(v.Captures)
	}
	return len(v.Wordlists) + 1
}

// MovePick moves the file picker cursor.
func (v *WifiCrackView) MovePick(delta int) {
	n := v.pickerCount()
	if n == 0 {
		v.PickCursor = 0
		return
	}
	v.PickCursor = (clampIndex(v.PickCursor, n) + delta + n) % n
}

// ConfirmPick applies the highlighted capture or wordlist.
func (v *WifiCrackView) ConfirmPick() {
	switch v.Mode {
	case crackModePickCapture:
		if v.PickCursor >= 0 && v.PickCursor < len(v.Captures) {
			v.CaptureIdx = v.PickCursor
		}
	case crackModePickWordlist:
		if v.PickCursor >= 0 && v.PickCursor <= len(v.Wordlists) {
			v.WordlistIdx = v.PickCursor
		}
	}
	v.Mode = crackModeSetup
}

// OpenPick opens the list for the highlighted setup field.
func (v *WifiCrackView) OpenPick() bool {
	f := v.fields()[clampIndex(v.Cursor, len(v.fields()))]
	switch f {
	case crackFieldCapture:
		if len(v.Captures) == 0 {
			return false
		}
		v.PickCursor = clampIndex(v.CaptureIdx, len(v.Captures))
		v.Mode = crackModePickCapture
		return true
	case crackFieldWordlist:
		v.PickCursor = clampIndex(v.WordlistIdx, len(v.Wordlists)+1)
		v.Mode = crackModePickWordlist
		return true
	}
	return false
}

func (v WifiCrackView) fields() []wifiCrackField {
	return []wifiCrackField{crackFieldCapture, crackFieldWordlist, crackFieldEngine, crackFieldStart}
}

func (v *WifiCrackView) MoveCursor(delta int) {
	n := len(v.fields())
	v.Cursor = (clampIndex(v.Cursor, n) + delta + n) % n
}

func (v *WifiCrackView) cycleValue(field wifiCrackField, delta int) {
	switch field {
	case crackFieldCapture:
		if len(v.Captures) > 0 {
			v.CaptureIdx = (clampIndex(v.CaptureIdx, len(v.Captures)) + delta + len(v.Captures)) % len(v.Captures)
		}
	case crackFieldWordlist:
		n := len(v.Wordlists) + 1
		v.WordlistIdx = (clampIndex(v.WordlistIdx, n) + delta + n) % n
	case crackFieldEngine:
		v.Engine = wifi.CycleCrackEngine(v.Engine, delta)
	}
	v.Err = ""
}

// Adjust changes the selected setup value.
func (v *WifiCrackView) Adjust(delta int) {
	v.cycleValue(v.fields()[clampIndex(v.Cursor, len(v.fields()))], delta)
}

// Start prepares one crack run.
func (v *WifiCrackView) Start() (context.Context, int, wifi.CrackConfig, chan string, error) {
	if v.Active {
		return nil, 0, wifi.CrackConfig{}, nil, fmt.Errorf("crack already running")
	}
	capture := v.CurrentCaptureName()
	if capture == "" {
		return nil, 0, wifi.CrackConfig{}, nil, fmt.Errorf("no capture selected")
	}
	list, err := v.CurrentWordlist()
	if err != nil {
		return nil, 0, wifi.CrackConfig{}, nil, err
	}
	capturePath := filepath.Join(v.CaptureDir, capture)
	ctx, cancel := context.WithCancel(context.Background())
	v.Seq++
	v.Active = true
	v.Mode = crackModeRunning
	v.Cancel = cancel
	v.Ch = make(chan string, 64)
	v.Lines = nil
	v.Result = wifi.CrackResult{}
	v.Err = ""
	v.Note = ""
	v.Started = time.Now()
	v.Elapsed = 0
	cfg := wifi.CrackConfig{
		Capture:    capturePath,
		Wordlist:   list,
		Engine:     v.Engine,
		WorkDir:    v.WorkDir,
		CaptureDir: v.CaptureDir,
	}
	return ctx, v.Seq, cfg, v.Ch, nil
}

// AppendLine records one line of cracker output.
func (v *WifiCrackView) AppendLine(seq int, line string) {
	if seq != v.Seq {
		return
	}
	v.Lines = append(v.Lines, line)
	if len(v.Lines) > 200 {
		v.Lines = v.Lines[len(v.Lines)-200:]
	}
}

// Stop cancels the active crack.
func (v *WifiCrackView) Stop() {
	if v.Cancel != nil {
		v.Cancel()
		v.Cancel = nil
	}
}

// Finish stores the completed result.
func (v *WifiCrackView) Finish(seq int, res wifi.CrackResult, err error) {
	if seq != v.Seq {
		return
	}
	v.Active = false
	v.Cancel = nil
	if !v.Started.IsZero() {
		v.Elapsed = time.Since(v.Started)
	}
	v.Result = res
	v.Mode = crackModeDone
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "canceled") {
		v.Err = err.Error()
	}
	if res.Password != "" {
		v.Note = "Key recovered"
	} else if v.Err == "" {
		v.Note = "No key in wordlist"
	}
}

// HandleEsc closes the inner level.
func (v *WifiCrackView) HandleEsc() bool {
	switch v.Mode {
	case crackModeRunning:
		v.Stop()
		return true
	case crackModeDone:
		v.Mode = crackModeSetup
		v.Err = ""
		v.Note = ""
		return true
	case crackModePickCapture, crackModePickWordlist:
		v.Mode = crackModeSetup
		return true
	default:
		return false
	}
}

func (v WifiCrackView) RenderLines(w, h int, pal theme.Palette, focused bool) []string {
	switch v.Mode {
	case crackModeRunning:
		return v.renderRunning(w, h, pal)
	case crackModeDone:
		return v.renderDone(w, h, pal)
	case crackModePickCapture, crackModePickWordlist:
		return v.renderPicker(w, h, pal, focused)
	default:
		return v.renderSetup(w, h, pal, focused)
	}
}

func (v WifiCrackView) renderPicker(w, h int, pal theme.Palette, focused bool) []string {
	muted := styleMuted(pal)
	ok := styleSuccessBold(pal)
	title := "Captures"
	count := len(v.Captures)
	if v.Mode == crackModePickWordlist {
		title = "Wordlists"
		count = len(v.Wordlists) + 1
	}
	rows := []string{PaneHeaderMarquee(DrillTitle(title, v.ASCII), RenderInfoBadge(fmt.Sprintf("%d", count), pal), w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	if count == 0 {
		msg := "No captures in captures/"
		if v.Mode == crackModePickWordlist {
			msg = "No wordlists"
		}
		rows = append(rows, " "+muted.Render(v.Marquee.Truncate(msg, max(6, w-1))))
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	avail := max(0, h-1)
	cursor := clampIndex(v.PickCursor, count)
	start, end := ScrollWindow(count, cursor, avail)
	for i := start; i < end; i++ {
		var label, detail string
		if v.Mode == crackModePickCapture {
			label = v.Captures[i]
		} else if i == 0 {
			label = wifi.BuiltinWordlistName
			detail = "generated"
		} else {
			label = v.Wordlists[i-1]
		}
		rows = append(rows, MenuRow(label, detail, i == cursor, focused, v.ASCII, ok, w, pal))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v WifiCrackView) renderSetup(w, h int, pal theme.Palette, focused bool) []string {
	muted := styleMuted(pal)
	txt := styleText(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)

	badge := RenderBadge(BadgeReady, pal)
	if len(v.Captures) == 0 {
		badge = RenderInfoBadge("no cap", pal)
	}
	rows := []string{PaneHeaderMarquee("WPA crack", badge, w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	cur := clampIndex(v.Cursor, len(v.fields()))
	capName := v.CurrentCaptureName()
	if capName == "" {
		capName = "none found"
	}
	for i, f := range v.fields() {
		switch f {
		case crackFieldCapture:
			rows = append(rows, FormRow("Capture", capName, 8, i == cur, focused, v.ASCII, txt, w, pal))
		case crackFieldWordlist:
			rows = append(rows, FormRow("Wordlist", v.wordlistLabel(), 8, i == cur, focused, v.ASCII, txt, w, pal))
		case crackFieldEngine:
			rows = append(rows, FormRow("Engine", v.engineLabel(), 8, i == cur, focused, v.ASCII, txt, w, pal))
		case crackFieldStart:
			rows = append(rows, MenuRow("Start", "Enter", i == cur, focused, v.ASCII, warn, w, pal))
		}
	}
	if h > len(rows) {
		switch {
		case v.Err != "":
			rows = append(rows, " "+danger.Render(v.Marquee.Truncate(v.Err, max(6, w-1))))
		case len(v.Captures) == 0:
			rows = append(rows, " "+muted.Render(v.Marquee.Truncate("No pcap in captures/ (WiFi > Evil)", max(6, w-1))))
		default:
			rows = append(rows, " "+muted.Render(v.Marquee.Truncate("Own captures · hashcat needs 1 GB RAM", max(6, w-1))))
		}
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v WifiCrackView) renderRunning(w, h int, pal theme.Palette) []string {
	warn := styleWarningBold(pal)
	muted := styleMuted(pal)
	txt := styleText(pal)
	danger := styleDangerBold(pal)

	elapsed := v.Elapsed
	if v.Active && !v.Started.IsZero() {
		elapsed = time.Since(v.Started)
	}
	rows := []string{
		PaneHeaderMarquee("Crack · "+v.CurrentCaptureName(), RenderBadge(BadgeRun, pal), w, pal, v.Marquee),
		PaneRow("Engine", v.engineLabel(), 7, w, pal),
		PaneRowStyled("State", warn.Render("cracking")+" "+muted.Render(fmt.Sprintf("%ds", int(elapsed.Seconds()))), 7, w, pal),
	}
	avail := max(0, h-len(rows))
	if v.Err != "" && avail > 0 {
		rows = append(rows, " "+danger.Render(v.Marquee.Truncate(v.Err, max(6, w-1))))
		avail--
	}
	tail := v.Lines
	if len(tail) > avail {
		tail = tail[len(tail)-avail:]
	}
	for _, ln := range tail {
		rows = append(rows, " "+txt.Render(v.Marquee.Truncate(ln, max(6, w-1))))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v WifiCrackView) renderDone(w, h int, pal theme.Palette) []string {
	ok := styleSuccessBold(pal)
	muted := styleMuted(pal)
	txt := styleText(pal)
	danger := styleDangerBold(pal)

	badge := RenderInfoBadge("no key", pal)
	if v.Result.Password != "" {
		badge = ok.Render("KEY")
	} else if v.Err != "" {
		badge = RenderBadge(BadgeErr, pal)
	}
	rows := []string{PaneHeaderMarquee("Crack · "+v.CurrentCaptureName(), badge, w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	switch {
	case v.Result.Password != "":
		rows = append(rows, PaneRowStyled("Key", ok.Render(v.Result.Password), 6, w, pal))
		rows = append(rows, PaneRow("Engine", v.Result.Engine, 6, w, pal))
	case v.Err != "":
		rows = append(rows, " "+danger.Render(v.Marquee.Truncate(v.Err, max(6, w-1))))
	default:
		rows = append(rows, " "+muted.Render("No key in wordlist"))
	}
	avail := max(0, h-len(rows))
	tail := v.Lines
	if len(tail) > avail {
		tail = tail[len(tail)-avail:]
	}
	for _, ln := range tail {
		rows = append(rows, " "+txt.Render(v.Marquee.Truncate(ln, max(6, w-1))))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}
