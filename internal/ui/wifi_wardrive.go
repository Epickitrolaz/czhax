package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/czhax/czhax/internal/gps"
	"github.com/czhax/czhax/internal/theme"
	"github.com/czhax/czhax/internal/wardrive"
	"github.com/czhax/czhax/internal/wifi"
)

// wardriveMode is the Ward tab's screen state.
type wardriveMode int

const (
	wardriveModeSetup wardriveMode = iota
	wardriveModeRunning
	wardriveModeDone
	wardriveModeGPS
	wardriveModePickIface
	wardriveModePickBand
	wardriveModePickFormats
)

type wardriveField int

const (
	wdFieldIfaces wardriveField = iota
	wdFieldBand
	wdFieldDwell
	wdFieldFormats
	wdFieldGPS
	wdFieldStart
)

// wardriveFormatItems are the individual export formats in the picker.
var wardriveFormatItems = []string{"CSV (WiGLE)", "GPX", "KML", "JSONL"}

// wardriveFormatPresets are the export combinations offered on the setup pane.
var wardriveFormatPresets = []wardrive.Formats{
	wardrive.DefaultFormats(),
	{CSV: true, GPX: true, KML: true},
	{CSV: true, JSONL: true},
	{CSV: true},
	{GPX: true},
	{JSONL: true},
}

// WifiWardriveView is the WiFi -> Ward tab: multi-adapter wardriving with GNSS
// stamping, WiGLE CSV / GPX / KML / JSONL export and a live GPS tester.
type WifiWardriveView struct {
	CaptureDir string

	Ifaces   []wifi.Interface
	Selected map[string]bool
	Cursor   int
	PickCur  int
	BandPick int
	FmtPick  int

	BandIdx    int
	DwellIdx   int
	Formats    wardrive.Formats
	GPSEnabled bool
	GPSDevice  string
	GPSBaud    int

	Mode     wardriveMode
	PrevMode wardriveMode
	Active   bool
	Seq      int
	Cancel   context.CancelFunc
	Runner   *wardrive.Runner
	Status   wardrive.Status
	Result   wardrive.Result
	Err      string
	Started  time.Time
	Elapsed  time.Duration
	Note     string
	NoteErr  bool

	gpsTest *gps.Reader

	ASCII   bool
	Marquee Marquee
}

// NewWifiWardriveView builds the tab with the default survey configuration.
func NewWifiWardriveView(captureDir string) WifiWardriveView {
	return WifiWardriveView{
		CaptureDir: captureDir,
		Selected:   map[string]bool{},
		Formats:    wardrive.DefaultFormats(),
		GPSEnabled: true,
		GPSDevice:  gps.DefaultDevice,
		GPSBaud:    gps.DefaultBaud,
	}
}

// SyncInterfaces refreshes the adapter list, preserving the selection and
// selecting every adapter on first use (distributed scanning is the default).
func (v *WifiWardriveView) SyncInterfaces(ifaces []wifi.Interface) {
	first := len(v.Ifaces) == 0
	v.Ifaces = append([]wifi.Interface(nil), ifaces...)
	if v.Selected == nil {
		v.Selected = map[string]bool{}
	}
	for _, iface := range ifaces {
		if first {
			v.Selected[iface.Name] = true
		}
	}
}

// IfaceNames returns the selected adapter names in display order.
func (v WifiWardriveView) IfaceNames() []string {
	var out []string
	for _, iface := range v.Ifaces {
		if v.Selected[iface.Name] {
			out = append(out, iface.Name)
		}
	}
	return out
}

func (v WifiWardriveView) ifaceSummary() string {
	names := v.IfaceNames()
	if len(names) == 0 {
		return "none"
	}
	return fmt.Sprintf("%d: %s", len(names), strings.Join(names, "+"))
}

func (v WifiWardriveView) formats() wardrive.Formats { return v.Formats }

// cycleFormatPresets steps through the preset combinations with ←→.
func cycleFormatPresets(cur wardrive.Formats, delta int) wardrive.Formats {
	n := len(wardriveFormatPresets)
	idx := -1
	for i, preset := range wardriveFormatPresets {
		if preset == cur {
			idx = i
			break
		}
	}
	if idx < 0 {
		idx = 0
	} else {
		idx = (idx + delta + n) % n
	}
	return wardriveFormatPresets[idx]
}

func (v WifiWardriveView) dwell() time.Duration {
	return wardrive.DwellPresets[clampIndex(v.DwellIdx, len(wardrive.DwellPresets))]
}

func (v WifiWardriveView) bandChannels() []int {
	return wardrive.PlanByIndex(v.BandIdx)
}

func (v WifiWardriveView) fields() []wardriveField {
	return []wardriveField{wdFieldIfaces, wdFieldBand, wdFieldDwell, wdFieldFormats, wdFieldGPS, wdFieldStart}
}

// MoveCursor moves the setup cursor.
func (v *WifiWardriveView) MoveCursor(delta int) {
	n := len(v.fields())
	v.Cursor = (clampIndex(v.Cursor, n) + delta + n) % n
}

// Adjust changes the highlighted setup value.
func (v *WifiWardriveView) Adjust(delta int) {
	v.Note = ""
	switch v.fields()[clampIndex(v.Cursor, len(v.fields()))] {
	case wdFieldBand:
		n := len(wardrive.BandPlans)
		v.BandIdx = (clampIndex(v.BandIdx, n) + delta + n) % n
	case wdFieldDwell:
		n := len(wardrive.DwellPresets)
		v.DwellIdx = (clampIndex(v.DwellIdx, n) + delta + n) % n
	case wdFieldFormats:
		v.Formats = cycleFormatPresets(v.Formats, delta)
	case wdFieldGPS:
		v.GPSEnabled = !v.GPSEnabled
	}
}

// Toggle opens the adapter picker or flips a boolean field.
func (v *WifiWardriveView) Toggle() {
	switch v.fields()[clampIndex(v.Cursor, len(v.fields()))] {
	case wdFieldIfaces:
		v.PrevMode = v.Mode
		v.Mode = wardriveModePickIface
		v.PickCur = 0
	case wdFieldBand:
		v.PrevMode = v.Mode
		v.Mode = wardriveModePickBand
		v.BandPick = clampIndex(v.BandIdx, len(wardrive.BandPlans))
	case wdFieldFormats:
		v.PrevMode = v.Mode
		v.Mode = wardriveModePickFormats
		v.FmtPick = 0
	case wdFieldGPS:
		v.GPSEnabled = !v.GPSEnabled
	}
}

// MovePick moves the adapter picker cursor.
func (v *WifiWardriveView) MovePick(delta int) {
	n := len(v.Ifaces)
	if n == 0 {
		v.PickCur = 0
		return
	}
	v.PickCur = (clampIndex(v.PickCur, n) + delta + n) % n
}

// TogglePick flips the highlighted adapter.
func (v *WifiWardriveView) TogglePick() {
	if len(v.Ifaces) == 0 {
		return
	}
	name := v.Ifaces[clampIndex(v.PickCur, len(v.Ifaces))].Name
	if v.Selected == nil {
		v.Selected = map[string]bool{}
	}
	v.Selected[name] = !v.Selected[name]
}

// MoveBandPick moves the channel-plan picker cursor.
func (v *WifiWardriveView) MoveBandPick(delta int) {
	n := len(wardrive.BandPlans)
	if n == 0 {
		return
	}
	v.BandPick = (clampIndex(v.BandPick, n) + delta + n) % n
}

// SelectBand applies the highlighted channel plan and closes the picker.
func (v *WifiWardriveView) SelectBand() {
	v.BandIdx = clampIndex(v.BandPick, len(wardrive.BandPlans))
	v.Mode = wardriveModeSetup
}

// MoveFmtPick moves the export-format picker cursor.
func (v *WifiWardriveView) MoveFmtPick(delta int) {
	n := len(wardriveFormatItems)
	if n == 0 {
		return
	}
	v.FmtPick = (clampIndex(v.FmtPick, n) + delta + n) % n
}

// ToggleFmt flips the highlighted export format.
func (v *WifiWardriveView) ToggleFmt() {
	switch clampIndex(v.FmtPick, len(wardriveFormatItems)) {
	case 0:
		v.Formats.CSV = !v.Formats.CSV
	case 1:
		v.Formats.GPX = !v.Formats.GPX
	case 2:
		v.Formats.KML = !v.Formats.KML
	case 3:
		v.Formats.JSONL = !v.Formats.JSONL
	}
}

// OpenGPS opens the standalone GPS tester (only when no session owns the UART).
func (v *WifiWardriveView) OpenGPS() error {
	if v.Active || v.Runner != nil {
		v.PrevMode = v.Mode
		v.Mode = wardriveModeGPS
		return nil
	}
	if v.gpsTest != nil {
		v.PrevMode = v.Mode
		v.Mode = wardriveModeGPS
		return nil
	}
	device, baud := v.gpsDevice()
	if device == "" {
		return fmt.Errorf("gps disabled")
	}
	reader, err := gps.Open(device, baud)
	if err != nil {
		return err
	}
	v.gpsTest = reader
	v.PrevMode = v.Mode
	v.Mode = wardriveModeGPS
	return nil
}

func (v *WifiWardriveView) closeGPS() {
	if v.gpsTest != nil {
		_ = v.gpsTest.Close()
		v.gpsTest = nil
	}
}

func (v WifiWardriveView) gpsDevice() (string, int) {
	if !v.GPSEnabled {
		return "", 0
	}
	device := strings.TrimSpace(v.GPSDevice)
	if device == "" {
		device = gps.DefaultDevice
	}
	baud := v.GPSBaud
	if baud <= 0 {
		baud = gps.DefaultBaud
	}
	return device, baud
}

// GPSSnapshot returns the live tester snapshot, or the session's fix.
func (v WifiWardriveView) GPSSnapshot() gps.Snapshot {
	if v.gpsTest != nil {
		return v.gpsTest.Snapshot()
	}
	snap := gps.Snapshot{
		Device: v.GPSDevice,
		Baud:   v.GPSBaud,
		Fix:    v.Status.Fix,
	}
	if v.Status.GPSErr != "" {
		snap.Err = v.Status.GPSErr
	}
	snap.Open = v.Active || v.Status.Running
	return snap
}

// Start launches one survey session.
func (v *WifiWardriveView) Start() (context.Context, int, *wardrive.Runner, error) {
	if v.Active {
		return nil, 0, nil, fmt.Errorf("wardrive already running")
	}
	names := v.IfaceNames()
	if len(names) == 0 {
		return nil, 0, nil, fmt.Errorf("select at least one interface")
	}
	formats := v.formats()
	if !formats.Any() {
		return nil, 0, nil, fmt.Errorf("select an output format")
	}
	device, baud := v.gpsDevice()
	base := wardrive.OutBaseFor(v.CaptureDir, time.Now())
	cfg := wardrive.Config{
		Ifaces:    names,
		Channels:  v.bandChannels(),
		Dwell:     v.dwell(),
		OutBase:   base,
		Formats:   formats,
		GPSDevice: device,
		GPSBaud:   baud,
	}
	v.closeGPS()
	ctx, cancel := context.WithCancel(context.Background())
	v.Seq++
	v.Active = true
	v.Mode = wardriveModeRunning
	v.Cancel = cancel
	v.Runner = wardrive.New(cfg)
	v.Started = time.Now()
	v.Elapsed = 0
	v.Err = ""
	v.Note = ""
	v.NoteErr = false
	v.Result = wardrive.Result{}
	v.Status = wardrive.Status{OutBase: base, GPSDevice: device, Running: true, Started: v.Started}
	return ctx, v.Seq, v.Runner, nil
}

// Refresh polls the running session for a fresh status snapshot.
func (v *WifiWardriveView) Refresh() {
	if v.Runner == nil {
		return
	}
	v.Status = v.Runner.Status()
	if v.Active && !v.Started.IsZero() {
		v.Elapsed = time.Since(v.Started)
	}
}

// Stop cancels the session; the runner finishes on its own.
func (v *WifiWardriveView) Stop() {
	if v.Cancel != nil {
		v.Cancel()
		v.Cancel = nil
	}
	v.Note = "stopping"
}

// Finish stores the completed result.
func (v *WifiWardriveView) Finish(seq int, res wardrive.Result, err error) {
	if seq != v.Seq {
		return
	}
	v.Active = false
	v.Cancel = nil
	v.Runner = nil
	if !v.Started.IsZero() {
		v.Elapsed = time.Since(v.Started)
	}
	v.Result = res
	v.Mode = wardriveModeDone
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "canceled") {
		v.Err = err.Error()
	}
}

// HandleEsc unwinds one inner level; false hands focus back to the tab bar.
func (v *WifiWardriveView) HandleEsc() bool {
	switch v.Mode {
	case wardriveModeRunning:
		v.Stop()
		return true
	case wardriveModeDone:
		v.Mode = wardriveModeSetup
		v.Err = ""
		v.Note = ""
		return true
	case wardriveModeGPS:
		v.closeGPS()
		v.Mode = v.PrevMode
		return true
	case wardriveModePickIface, wardriveModePickBand, wardriveModePickFormats:
		v.Mode = wardriveModeSetup
		return true
	default:
		v.closeGPS()
		return false
	}
}

// Close releases the tester UART.
func (v *WifiWardriveView) Close() { v.closeGPS() }

// RenderLines renders the active wardrive screen.
func (v WifiWardriveView) RenderLines(w, h int, pal theme.Palette, focused bool) []string {
	switch v.Mode {
	case wardriveModeRunning:
		return v.renderRunning(w, h, pal)
	case wardriveModeDone:
		return v.renderDone(w, h, pal)
	case wardriveModeGPS:
		return v.renderGPS(w, h, pal)
	case wardriveModePickIface:
		return v.renderPickIface(w, h, pal, focused)
	case wardriveModePickBand:
		return v.renderPickBand(w, h, pal, focused)
	case wardriveModePickFormats:
		return v.renderPickFormats(w, h, pal, focused)
	default:
		return v.renderSetup(w, h, pal, focused)
	}
}

func (v WifiWardriveView) renderSetup(w, h int, pal theme.Palette, focused bool) []string {
	txt := styleText(pal)
	warn := styleWarningBold(pal)
	muted := styleMuted(pal)
	danger := styleDangerBold(pal)

	badge := RenderBadge(BadgeReady, pal)
	if len(v.IfaceNames()) == 0 {
		badge = RenderInfoBadge("no if", pal)
	}
	rows := []string{PaneHeaderMarquee("Wardrive", badge, w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	cur := clampIndex(v.Cursor, len(v.fields()))
	gpsLabel := "off"
	if v.GPSEnabled {
		gpsLabel = fmt.Sprintf("%s @%d", v.GPSDevice, v.GPSBaud)
	}
	for i, f := range v.fields() {
		sel := i == cur
		switch f {
		case wdFieldIfaces:
			rows = append(rows, FormRow("Ifaces", v.ifaceSummary(), 7, sel, focused, v.ASCII, txt, w, pal))
		case wdFieldBand:
			rows = append(rows, FormRow("Band", fmt.Sprintf("%s · %d ch", wardrive.BandLabel(v.BandIdx), len(v.bandChannels())), 7, sel, focused, v.ASCII, txt, w, pal))
		case wdFieldDwell:
			rows = append(rows, FormRow("Dwell", wardrive.DwellLabel(v.dwell()), 7, sel, focused, v.ASCII, txt, w, pal))
		case wdFieldFormats:
			rows = append(rows, FormRow("Out", v.formats().Label(), 7, sel, focused, v.ASCII, txt, w, pal))
		case wdFieldGPS:
			rows = append(rows, FormRow("GPS", gpsLabel, 7, sel, focused, v.ASCII, txt, w, pal))
		case wdFieldStart:
			rows = append(rows, MenuRow("Start survey", "Enter", sel, focused, v.ASCII, warn, w, pal))
		}
	}
	if h > len(rows) {
		switch {
		case v.Err != "":
			rows = append(rows, " "+danger.Render(v.Marquee.Truncate(v.Err, max(6, w-1))))
		case v.Note != "":
			rows = append(rows, " "+muted.Render(v.Marquee.Truncate(v.Note, max(6, w-1))))
		default:
			rows = append(rows, " "+muted.Render(v.Marquee.Truncate("g: gps tester · adapters go offline", max(6, w-1))))
		}
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v WifiWardriveView) renderRunning(w, h int, pal theme.Palette) []string {
	warn := styleWarningBold(pal)
	muted := styleMuted(pal)
	txt := styleText(pal)
	ok := styleSuccessBold(pal)
	danger := styleDangerBold(pal)

	elapsed := v.Elapsed
	if v.Active && !v.Started.IsZero() {
		elapsed = time.Since(v.Started)
	}
	gpsLabel := "off"
	if v.Status.GPSDevice != "" {
		fix := v.Status.Fix
		switch {
		case v.Status.GPSErr != "":
			gpsLabel = "err"
		case fix.Valid:
			gpsLabel = fmt.Sprintf("%s · %d sats", fix.QualityLabel(), fix.Sats)
		default:
			gpsLabel = fmt.Sprintf("no fix · %d/%d sats", fix.Sats, fix.InView)
		}
	} else {
		gpsLabel = "off"
	}
	rows := []string{
		PaneHeaderMarquee("Wardrive", RenderBadge(BadgeRun, pal), w, pal, v.Marquee),
		PaneRowStyled("APs", txt.Render(fmt.Sprintf("%d", v.Status.APs))+" "+muted.Render(fmt.Sprintf("· %d hits", v.Status.Sightings)), 6, w, pal),
		PaneRow("GPS", gpsLabel, 6, w, pal),
		PaneRow("Iface", v.runningIfaceLabel(), 6, w, pal),
		PaneRowStyled("Time", warn.Render(fmt.Sprintf("%02d:%02d", int(elapsed.Minutes()), int(elapsed.Seconds())%60))+" "+muted.Render(fmt.Sprintf("· %d scan", v.Status.Scans)), 6, w, pal),
		PaneRow("Files", fmt.Sprintf("%d · %s", len(v.Status.Files), wardrive.BaseName(v.Status.OutBase)), 6, w, pal),
	}
	if v.Status.Errors > 0 {
		rows = append(rows, " "+danger.Render(v.Marquee.Truncate(fmt.Sprintf("%d scan errors", v.Status.Errors), max(6, w-1))))
	} else if v.Note != "" {
		rows = append(rows, " "+muted.Render(v.Marquee.Truncate(v.Note, max(6, w-1))))
	} else if len(v.Status.Files) == 0 {
		rows = append(rows, " "+muted.Render(v.Marquee.Truncate("no output file", max(6, w-1))))
	} else if v.Status.GPSDevice != "" && !v.Status.Fix.Valid {
		rows = append(rows, " "+warn.Render(v.Marquee.Truncate("no fix · CSV waits for position", max(6, w-1))))
	} else {
		rows = append(rows, " "+ok.Render(v.Marquee.Truncate("logging position", max(6, w-1))))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v WifiWardriveView) runningIfaceLabel() string {
	if len(v.Status.Ifaces) == 0 {
		return "none"
	}
	var parts []string
	for _, st := range v.Status.Ifaces {
		label := st.Name
		if st.Freq > 0 {
			label += " " + fmt.Sprintf("%d", st.Freq)
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, " · ")
}

func (v WifiWardriveView) renderDone(w, h int, pal theme.Palette) []string {
	ok := styleSuccessBold(pal)
	muted := styleMuted(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)

	badge := RenderBadge(BadgeReady, pal)
	if v.Err != "" {
		badge = RenderBadge(BadgeErr, pal)
	}
	rows := []string{PaneHeaderMarquee("Wardrive", badge, w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	rows = append(rows, PaneRowStyled("APs", ok.Render(fmt.Sprintf("%d", v.Result.APs))+" "+muted.Render(fmt.Sprintf("· %d hits", v.Result.Sightings)), 6, w, pal))
	rows = append(rows, PaneRow("Time", fmt.Sprintf("%02d:%02d", int(v.Result.Duration.Minutes()), int(v.Result.Duration.Seconds())%60), 6, w, pal))
	rows = append(rows, PaneRow("Files", fmt.Sprintf("%d", len(v.Result.Files)), 6, w, pal))
	if v.Err != "" {
		rows = append(rows, " "+danger.Render(v.Marquee.Truncate(v.Err, max(6, w-1))))
	} else if len(v.Result.Files) > 0 {
		rows = append(rows, " "+txtLine(pal, v.Marquee.Truncate(wardrive.BaseName(v.Result.OutBase), max(6, w-1))))
	} else {
		rows = append(rows, " "+muted.Render("no file written"))
	}
	rows = append(rows, " "+warn.Render(v.Marquee.Truncate("Enter: again · Esc: setup", max(6, w-1))))
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func txtLine(pal theme.Palette, s string) string {
	return styleText(pal).Render(s)
}

func (v WifiWardriveView) renderGPS(w, h int, pal theme.Palette) []string {
	snap := v.GPSSnapshot()
	ok := styleSuccessBold(pal)
	muted := styleMuted(pal)
	danger := styleDangerBold(pal)

	badge := RenderBadge(BadgeIdle, pal)
	switch {
	case snap.Err != "":
		badge = RenderBadge(BadgeErr, pal)
	case snap.Fix.Valid:
		badge = RenderBadge(BadgeRun, pal)
	case snap.Open && snap.Total > 0:
		badge = RenderBadge(BadgeReady, pal)
	}
	rows := []string{PaneHeaderMarquee("GPS "+snap.Device, badge, w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	fix := snap.Fix
	fixVal := muted.Render("no fix")
	if fix.Valid {
		fixVal = ok.Render(fix.QualityLabel()) + " " + muted.Render(fmt.Sprintf("· %d sats", fix.Sats))
	}
	rows = append(rows, PaneRowStyled("Fix", fixVal, 6, w, pal))
	if fix.HasPos {
		rows = append(rows, PaneRow("Lat", fmt.Sprintf("%+.6f", fix.Lat), 6, w, pal))
		rows = append(rows, PaneRow("Lon", fmt.Sprintf("%+.6f", fix.Lon), 6, w, pal))
	} else {
		rows = append(rows, PaneRow("Lat", "no position", 6, w, pal))
		rows = append(rows, PaneRow("Lon", "—", 6, w, pal))
	}
	alt := "—"
	if fix.HasAlt {
		alt = fmt.Sprintf("%.0f m", fix.AltM)
	}
	rows = append(rows, PaneRowStyled("Alt", txtLine(pal, alt)+" "+muted.Render(fmt.Sprintf("· %.1f km/h", fix.SpeedKmh)), 6, w, pal))
	rows = append(rows, PaneRow("DOP", fmt.Sprintf("h %.1f · v %.1f · p %.1f", fix.HDOP, fix.VDOP, fix.PDOP), 6, w, pal))
	sent := fmt.Sprintf("%d · bad %d", snap.Total, snap.Bad)
	style := muted
	if snap.Err != "" {
		sent = snap.Err
		style = danger
	}
	rows = append(rows, PaneRowStyled("Sent", style.Render(v.Marquee.Truncate(sent, max(6, w-6))), 6, w, pal))
	if h > len(rows) {
		view := fmt.Sprintf("%d/%d sats · %s", fix.Sats, fix.InView, fix.Antenna)
		if fix.Antenna == "" {
			view = fmt.Sprintf("%d/%d sats", fix.Sats, fix.InView)
		}
		rows = append(rows, " "+muted.Render(v.Marquee.Truncate(view, max(6, w-1))))
	}
	if h > len(rows) && !fix.UTC.IsZero() {
		rows = append(rows, " "+muted.Render(v.Marquee.Truncate("utc "+fix.UTC.Format("15:04:05"), max(6, w-1))))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v WifiWardriveView) renderPickIface(w, h int, pal theme.Palette, focused bool) []string {
	muted := styleMuted(pal)
	ok := styleSuccessBold(pal)
	rows := []string{PaneHeaderMarquee(DrillTitle("Interfaces", v.ASCII), RenderInfoBadge(fmt.Sprintf("%d", len(v.IfaceNames())), pal), w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	if len(v.Ifaces) == 0 {
		rows = append(rows, " "+muted.Render("no wireless interface"))
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	avail := max(0, h-1)
	cursor := clampIndex(v.PickCur, len(v.Ifaces))
	start, end := ScrollWindow(len(v.Ifaces), cursor, avail)
	for i := start; i < end; i++ {
		iface := v.Ifaces[i]
		tag := "off"
		tagStyle := muted
		if v.Selected[iface.Name] {
			tag = "ON"
			tagStyle = ok
		}
		label := iface.Name
		if iface.Mode != "" {
			label += " · " + iface.Mode
		}
		rows = append(rows, MenuRow(label, tag, i == cursor, focused, v.ASCII, tagStyle, w, pal))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v WifiWardriveView) renderPickBand(w, h int, pal theme.Palette, focused bool) []string {
	muted := styleMuted(pal)
	ok := styleSuccessBold(pal)
	rows := []string{PaneHeaderMarquee(DrillTitle("Channels", v.ASCII), RenderInfoBadge(fmt.Sprintf("%d ch", len(v.bandChannels())), pal), w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	avail := max(0, h-1)
	cursor := clampIndex(v.BandPick, len(wardrive.BandPlans))
	start, end := ScrollWindow(len(wardrive.BandPlans), cursor, avail)
	for i := start; i < end; i++ {
		plan := wardrive.BandPlans[i]
		tag := fmt.Sprintf("%d ch", len(plan.Channels))
		tagStyle := muted
		if i == v.BandIdx {
			tagStyle = ok
		}
		rows = append(rows, MenuRow(plan.Label, tag, i == cursor, focused, v.ASCII, tagStyle, w, pal))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v WifiWardriveView) renderPickFormats(w, h int, pal theme.Palette, focused bool) []string {
	muted := styleMuted(pal)
	ok := styleSuccessBold(pal)
	enabled := 0
	for _, on := range []bool{v.Formats.CSV, v.Formats.GPX, v.Formats.KML, v.Formats.JSONL} {
		if on {
			enabled++
		}
	}
	rows := []string{PaneHeaderMarquee(DrillTitle("Formats", v.ASCII), RenderInfoBadge(fmt.Sprintf("%d", enabled), pal), w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	cursor := clampIndex(v.FmtPick, len(wardriveFormatItems))
	avail := max(0, h-1)
	start, end := ScrollWindow(len(wardriveFormatItems), cursor, avail)
	states := []bool{v.Formats.CSV, v.Formats.GPX, v.Formats.KML, v.Formats.JSONL}
	for i := start; i < end; i++ {
		tag := "off"
		tagStyle := muted
		if states[i] {
			tag = "ON"
			tagStyle = ok
		}
		rows = append(rows, MenuRow(wardriveFormatItems[i], tag, i == cursor, focused, v.ASCII, tagStyle, w, pal))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}
