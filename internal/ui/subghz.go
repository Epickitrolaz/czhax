package ui

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/subghz"
	"github.com/czhax/czhax/internal/subghz/rolling"
	"github.com/czhax/czhax/internal/theme"
)

type subSpecView int

const (
	subSpecViewBars subSpecView = iota
	subSpecViewWaterfall
	subSpecViewCount
)

const subSpecMaxZoom = 5 // 1x..32x zoom around the cursor

// subSignalRSSI is the energy floor that counts as a real Sub-GHz burst. The
// CC1101 noise floor on the Hydra cap sits around -105..-100 dBm.
const subSignalRSSI = -90.0

// SubGHzView implements the 4-tab Sub-GHz workflow:
//
//	Spec (Bars/Waterfall) -> Read (Classic/Raw + rolling detection + RF cfg) ->
//	Play (playback + rolling decode) -> Jam (power/range/manual freq/hop/mode).
type SubGHzView struct {
	ASCII   bool
	Marquee Marquee

	BusFactory func() subghz.Bus
	Dir        string
	Frontend   subghz.SubGHzFrontend

	FreqIdx   int
	TargetMHz float64 // custom frequency set from Spec Enter or manual MHz input
	Mod       subghz.CC1101Modulation
	Power     int

	// Shared manual MHz prompt (used by both Read Freq row and Jam Freq row)
	EditingFreq  bool
	EditFreqFor  SubGHzTab
	FreqInput    string
	FreqInputErr string

	Probing  bool
	ProbeOK  bool
	ProbeErr string

	// Capture tab (Classic read & Raw read modes + rolling-code detection + RF controls)
	ReadRawMode      bool
	ReadThresholdDBm float64
	NoiseFloorDBm    float64
	ReadCursor       int
	Listening        bool
	ListSeq          int
	ListenCxl        context.CancelFunc
	ListenCh         chan subReadUpdate
	RSSI             float64
	PeakRSSI         float64
	EdgeCount        int
	HasSignal        bool
	LastRaw          []int32
	LastFreq         float64
	LastPreset       string
	LastAnalysis     subghz.SignalAnalysis
	Status           string
	StatusErr        bool

	Recording bool
	RecSeq    int
	RecCancel context.CancelFunc
	RecCh     chan subReadUpdate
	RecRaw    []int32
	RecStart  time.Time
	LastSaved string

	// Play tab (saved playback & rolling-code decode inspector)
	Files          []subghz.SubFile
	SavedIdx       int
	SavedDetail    bool
	SavedDecode    bool
	SavedTXConfirm bool
	TXPowerIdx     int // 0 = -30 dBm (default), up to +10 dBm
	SavedEmulate   bool
	SavedFrame     rolling.Frame
	SavedHasFrame  bool
	EmulateRaw     []int32
	EmulateMode    string
	Playing        bool
	PlayErr        string
	PlayMsg        string

	TXConfirm bool
	TXRaw     []int32
	TXBusy    bool
	TXErr     string
	TXDone    string

	// Spec tab (spectrum / waterfall entry tab)
	SpecActive          bool
	SpecSeq             int
	SpecCycle           int
	SpecContrast        int
	SpecPts             []subghz.CC1101SweepPoint
	SpecCursor          int
	SpecCursorMHz       float64
	SpecPendingFocusMHz float64
	SpecZoom            int
	SpecView            subSpecView
	SpecWaterfall       [][]float64
	SpecFull            bool
	SpecPreset          int
	SpecErr             string
	SpecCancel          context.CancelFunc
	SpecCh              chan subSpecUpdate
	SpecLastCols        int

	// Jam tab (TX interference with manual freq, hop interval, and -30 dBm default power)
	JamCursor   int
	JamMode     subghz.SubJamMode
	JamRangeIdx int
	JamFreqMHz  float64 // manual jam spot frequency (defaults to SKU default / cursor)
	JamHopIdx   int     // index into subghz.SubJamHopOptions (default 1 = 25ms)
	JamPowerIdx int     // 0 = -30 dBm (lowest possible)
	JamConfirm  bool
	JamActive   bool
	JamSeq      int
	JamCxl      context.CancelFunc
	JamCh       chan subJamUpdate
	JamCycles   int64
	JamCurMHz   float64
	JamStart    time.Time
	JamErr      string

	// Terminal pixel capabilities injected by AppModel for Sixel/TrueColor waterfall.
	Caps      TermCaps
	SixelRow1 int
	SixelCol1 int
}

type subReadUpdate struct {
	rssi       float64
	noiseFloor float64
	raw        []int32
	pulses     int
	err        error
}

type subSpecUpdate struct {
	pts   []subghz.CC1101SweepPoint
	cycle int
}

type subJamUpdate struct {
	cycles int64
	curMHz float64
}

// NewSubGHzView creates a Sub-GHz view with safe OOK / lowest-power defaults.
func NewSubGHzView(dir string) SubGHzView {
	f := subghz.SubGHzFrontendBySKU("424")
	return SubGHzView{
		BusFactory:       func() subghz.Bus { return subghz.NewLinuxBus() },
		Dir:              dir,
		Frontend:         f,
		FreqIdx:          subghz.NearestFreqPresetIndex(subghz.FreqPresetsForFrontend(f.SKU), f.DefaultMHz),
		Mod:              subghz.CCModOOK,
		Power:            0,
		ReadThresholdDBm: -90,
		NoiseFloorDBm:    0,
		TXPowerIdx:       0,
		JamPowerIdx:      0, // lowest possible TX power (-30 dBm)
		JamMode:          subghz.SubJamCW,
		JamFreqMHz:       f.DefaultMHz,
		JamHopIdx:        2, // 25 ms dwell/hop
		SpecPreset:       0,
		SpecContrast:     0,
	}
}

func (v SubGHzView) IsTextInput() bool { return v.EditingFreq }

func (v *SubGHzView) BeginFreqEdit(forTab SubGHzTab, curMHz float64) {
	v.EditingFreq = true
	v.EditFreqFor = forTab
	v.FreqInput = fmt.Sprintf("%.2f", curMHz)
	v.FreqInputErr = ""
}

func (v *SubGHzView) newBus() subghz.Bus {
	if v.BusFactory != nil {
		return v.BusFactory()
	}
	return subghz.NewLinuxBus()
}

// FreqPresets returns the manual frequency list for the selected SKU.
func (v SubGHzView) FreqPresets() []subghz.SubFreqPreset {
	return subghz.FreqPresetsForFrontend(v.Frontend.SKU)
}

// SpecPresets returns the spectrum windows allowed for the selected SKU.
func (v SubGHzView) SpecPresets() []subghz.CC1101SweepPreset {
	return subghz.SweepPresetsForFrontend(v.Frontend.SKU)
}

func (v SubGHzView) SpecPresetDef() subghz.CC1101SweepPreset {
	p := v.SpecPresets()
	i := clampInt(v.SpecPreset, 0, max(0, len(p)-1))
	if len(p) == 0 {
		return subghz.CC1101SweepPreset{Name: "Full", StartMHz: v.Frontend.MinMHz, EndMHz: v.Frontend.MaxMHz, StepMHz: 0.5}
	}
	return p[i]
}

// SetFrontend switches the physical SKU and drops anything that does not
// belong to the new band, so a 424 cannot keep sweeping 868 from an old state.
func (v *SubGHzView) SetFrontend(f subghz.SubGHzFrontend) {
	v.Frontend = f
	v.FreqIdx = subghz.NearestFreqPresetIndex(v.FreqPresets(), f.DefaultMHz)
	v.TargetMHz = 0
	v.JamFreqMHz = f.DefaultMHz
	v.SpecPreset = 0
	v.SpecZoom = 0
	v.SpecFull = false
	v.SpecPts = nil
	v.SpecWaterfall = nil
	v.SpecCursor = 0
	v.SpecCursorMHz = 0
	v.SpecPendingFocusMHz = 0
	v.SpecCycle = 0
	v.JamRangeIdx = 0
	v.HasSignal = false
	v.LastRaw = nil
	v.LastFreq = 0
	v.LastAnalysis = subghz.SignalAnalysis{}
}

// SpecZoomLabel returns the current zoom factor ("1x" at full span).
func (v SubGHzView) SpecZoomLabel() string {
	return fmt.Sprintf("%dx", 1<<uint(clampInt(v.SpecZoom, 0, subSpecMaxZoom)))
}

func (v SubGHzView) specFocusMHz() float64 {
	p := v.SpecPresetDef()
	if v.SpecPendingFocusMHz >= p.StartMHz && v.SpecPendingFocusMHz <= p.EndMHz {
		return v.SpecPendingFocusMHz
	}
	if v.SpecCursorMHz >= p.StartMHz && v.SpecCursorMHz <= p.EndMHz {
		return v.SpecCursorMHz
	}
	if len(v.SpecPts) > 0 {
		cur := clampInt(v.SpecCursor, 0, len(v.SpecPts)-1)
		return v.SpecPts[cur].FreqMHz
	}
	return (p.StartMHz + p.EndMHz) / 2
}

// SelectedFreqMHz returns the frequency currently under the spectrum/waterfall cursor.
func (v SubGHzView) SelectedFreqMHz() float64 {
	p := v.EffectiveSpecPreset()
	f := v.specFocusMHz()
	if f < p.StartMHz {
		f = p.StartMHz
	}
	if f > p.EndMHz {
		f = p.EndMHz
	}
	return math.Round(f*100) / 100
}

// EffectiveSpecPreset returns the active sweep preset narrowed around the cursor
// for the current zoom factor while staying inside the SKU preset bounds.
func (v SubGHzView) EffectiveSpecPreset() subghz.CC1101SweepPreset {
	return v.effectiveSpecPresetAt(v.SpecZoom)
}

func (v SubGHzView) effectiveSpecPresetAt(zoom int) subghz.CC1101SweepPreset {
	p := v.SpecPresetDef()
	z := clampInt(zoom, 0, subSpecMaxZoom)
	if z <= 0 {
		return p
	}
	span := p.EndMHz - p.StartMHz
	if span <= 0 {
		return p
	}
	minSpan := math.Min(span, 0.20)
	eff := span / float64(int(1)<<uint(z))
	if eff < minSpan {
		eff = minSpan
	}
	if eff >= span-1e-6 {
		return p
	}
	lo := v.specFocusMHz() - eff/2
	if lo < p.StartMHz {
		lo = p.StartMHz
	}
	if lo+eff > p.EndMHz {
		lo = p.EndMHz - eff
	}
	step := math.Round((eff/80.0)*100) / 100
	if step < 0.01 {
		step = 0.01
	}
	if p.StepMHz > 0 && step > p.StepMHz {
		step = p.StepMHz
	}
	return subghz.CC1101SweepPreset{
		Name:     p.Name,
		StartMHz: lo,
		EndMHz:   lo + eff,
		StepMHz:  step,
	}
}

// SetSpecZoom adjusts waterfall/spectrum zoom around the cursor and reports
// whether a sweep needs to re-run for the new frequency span.
func (v *SubGHzView) SetSpecZoom(delta int) (restart bool) {
	next := clampInt(v.SpecZoom+delta, 0, subSpecMaxZoom)
	if next == v.SpecZoom {
		return false
	}
	if delta > 0 {
		cur := v.effectiveSpecPresetAt(v.SpecZoom)
		nxt := v.effectiveSpecPresetAt(next)
		if (nxt.EndMHz - nxt.StartMHz) >= (cur.EndMHz-cur.StartMHz)-1e-6 {
			return false
		}
	}
	focus := v.specFocusMHz()
	v.SpecPendingFocusMHz = focus
	v.SpecCursorMHz = focus
	v.SpecZoom = next
	v.SpecWaterfall = nil
	hadPts := len(v.SpecPts) > 0
	v.SpecPts = nil
	return v.SpecActive || hadPts
}

// MoveSpecCursorCols shifts the spectrum/waterfall selector by deltaCols display
// columns across the active frequency window, updating SpecCursorMHz
// immediately even while a hardware sweep is still in progress.
func (v *SubGHzView) MoveSpecCursorCols(deltaCols, paneCols int) {
	preset := v.EffectiveSpecPreset()
	span := preset.EndMHz - preset.StartMHz
	if span <= 0 {
		return
	}
	cols := paneCols
	if cols <= 0 {
		cols = v.SpecLastCols
	}
	if cols < 8 {
		cols = 34
	}
	v.SpecLastCols = cols

	cur := v.specFocusMHz()
	if cur < preset.StartMHz || cur > preset.EndMHz {
		cur = (preset.StartMHz + preset.EndMHz) / 2
	}
	stepMHz := span / float64(max(1, cols-1))
	if preset.StepMHz > 0 && stepMHz < preset.StepMHz && span/preset.StepMHz <= float64(cols) {
		stepMHz = preset.StepMHz
	}
	cur += float64(deltaCols) * stepMHz
	if cur < preset.StartMHz {
		cur = preset.StartMHz
	}
	if cur > preset.EndMHz {
		cur = preset.EndMHz
	}
	v.SpecCursorMHz = cur
	if v.SpecPendingFocusMHz > 0 {
		v.SpecPendingFocusMHz = cur
	}
	if len(v.SpecPts) > 0 {
		best := 0
		bestDiff := math.Abs(v.SpecPts[0].FreqMHz - cur)
		for i, pt := range v.SpecPts {
			if d := math.Abs(pt.FreqMHz - cur); d < bestDiff {
				best, bestDiff = i, d
			}
		}
		v.SpecCursor = best
	}
}

// CaptureSelectedFreq locks TargetMHz and JamFreqMHz (within SKU bounds) from
// the current spectrum/waterfall cursor and prepares the Read capture tab.
func (v *SubGHzView) CaptureSelectedFreq() float64 {
	f := v.SelectedFreqMHz()
	if f < v.Frontend.MinMHz {
		f = v.Frontend.MinMHz
	}
	if f > v.Frontend.MaxMHz {
		f = v.Frontend.MaxMHz
	}
	v.TargetMHz = f
	v.JamFreqMHz = f
	v.FreqIdx = subghz.NearestFreqPresetIndex(v.FreqPresets(), f)
	v.ReadCursor = 0 // Action row ready for one-press Listen/Record
	v.SpecFull = false
	v.StopSpec()
	return f
}

// ToggleSpecView switches between bar graph and waterfall mode.
func (v *SubGHzView) ToggleSpecView() {
	v.SpecView = subSpecView((int(v.SpecView) + 1) % int(subSpecViewCount))
	if v.SpecView != subSpecViewWaterfall {
		v.SpecFull = false
	}
}

// ToggleSpecFullscreen toggles fullscreen waterfall mode.
func (v *SubGHzView) ToggleSpecFullscreen() bool {
	if !v.SpecActive && len(v.SpecPts) == 0 {
		v.SpecFull = false
		return false
	}
	v.SpecFull = !v.SpecFull
	return v.SpecFull
}

func (v *SubGHzView) pushSpecWaterfallRow(pts []subghz.CC1101SweepPoint) {
	if len(pts) == 0 {
		return
	}
	const maxHistory = 160
	raw := make([]float64, len(pts))
	for i, pt := range pts {
		raw[i] = pt.RSSIdBm
	}
	row := resampleBinsWithFloor(raw, min(len(raw), 320), -120)
	cp := make([]float64, len(row))
	copy(cp, row)
	v.SpecWaterfall = append([][]float64{cp}, v.SpecWaterfall...)
	if len(v.SpecWaterfall) > maxHistory {
		v.SpecWaterfall = v.SpecWaterfall[:maxHistory]
	}
}

func (v *SubGHzView) syncSpecCursorToMHz(target float64) {
	if len(v.SpecPts) == 0 {
		return
	}
	best, bestDiff := 0, math.Abs(v.SpecPts[0].FreqMHz-target)
	for i, pt := range v.SpecPts {
		if d := math.Abs(pt.FreqMHz - target); d < bestDiff {
			best, bestDiff = i, d
		}
	}
	v.SpecCursor = best
	if target <= 0 {
		v.SpecCursorMHz = v.SpecPts[best].FreqMHz
	}
}

func (v SubGHzView) specCursorColumn(cols int, preset subghz.CC1101SweepPreset) int {
	if cols <= 1 {
		return 0
	}
	if preset.EndMHz > preset.StartMHz {
		freq := v.specFocusMHz()
		if v.SpecCursorMHz <= 0 && len(v.SpecPts) > 0 {
			cur := clampInt(v.SpecCursor, 0, len(v.SpecPts)-1)
			freq = v.SpecPts[cur].FreqMHz
		}
		col := int(math.Round((freq - preset.StartMHz) / (preset.EndMHz - preset.StartMHz) * float64(cols-1)))
		return clampIndex(col, cols)
	}
	if len(v.SpecPts) <= 1 {
		return 0
	}
	cur := clampInt(v.SpecCursor, 0, len(v.SpecPts)-1)
	return clampIndex(cur*(cols-1)/(len(v.SpecPts)-1), cols)
}

func (v *SubGHzView) currentPreset() subghz.SubFreqPreset {
	presets := v.FreqPresets()
	i := clampInt(v.FreqIdx, 0, max(0, len(presets)-1))
	p := presets[i]
	if v.TargetMHz >= v.Frontend.MinMHz && v.TargetMHz <= v.Frontend.MaxMHz {
		p.MHz = v.TargetMHz
		p.Name = fmt.Sprintf("%.2f", v.TargetMHz)
	}
	p.Mod = v.Mod
	if v.Mod != subghz.CCModOOK {
		p.Preset = subghz.SubPreset2FSKDev
	}
	return p
}

func (v *SubGHzView) FreqMHz() float64 { return v.currentPreset().MHz }

func (v SubGHzView) EffectiveJamFreqMHz() float64 {
	if v.JamFreqMHz >= v.Frontend.MinMHz && v.JamFreqMHz <= v.Frontend.MaxMHz {
		return v.JamFreqMHz
	}
	return v.Frontend.DefaultMHz
}

func (v SubGHzView) JamHopMS() int {
	i := clampInt(v.JamHopIdx, 0, len(subghz.SubJamHopOptions)-1)
	return subghz.SubJamHopOptions[i]
}

func (v SubGHzView) jamRanges() []subghz.SubJamRange {
	return subghz.JamRangesForFrontend(v.Frontend.SKU, v.EffectiveJamFreqMHz())
}

func (v SubGHzView) currentJamRange() subghz.SubJamRange {
	rs := v.jamRanges()
	return rs[clampInt(v.JamRangeIdx, 0, max(0, len(rs)-1))]
}

func (v SubGHzView) currentJamPower() subghz.CC1101PowerLevel {
	i := clampInt(v.JamPowerIdx, 0, len(subghz.CC1101PowerPresets)-1)
	return subghz.CC1101PowerPresets[i]
}

func (v *SubGHzView) AnyActive() bool {
	return v.Listening || v.Recording || v.Playing || v.TXBusy || v.SpecActive || v.JamActive
}

func (v *SubGHzView) StopAll() {
	if v.ListenCxl != nil {
		v.ListenCxl()
		v.ListenCxl = nil
	}
	v.Listening = false
	if v.RecCancel != nil {
		v.RecCancel()
		v.RecCancel = nil
	}
	v.Recording = false
	v.Playing = false
	v.StopJam()
	v.StopSpec()
}

// StopJam cancels any running Sub-GHz jammer loop cleanly.
func (v *SubGHzView) StopJam() {
	if v.JamCxl != nil {
		v.JamCxl()
		v.JamCxl = nil
	}
	v.JamActive = false
	v.JamCh = nil
	v.JamSeq++
}

// StopSpec cancels a running streaming spectrum sweep. The next start uses a
// fresh sequence number so late frames from the old run are ignored.
func (v *SubGHzView) StopSpec() {
	if v.SpecCancel != nil {
		v.SpecCancel()
		v.SpecCancel = nil
	}
	v.SpecActive = false
	v.SpecCh = nil
	v.SpecSeq++
}

func (v *SubGHzView) RefreshFiles() {
	v.Files = subghz.ListSubFiles(v.Dir)
	if v.SavedIdx >= len(v.Files) {
		v.SavedIdx = max(0, len(v.Files)-1)
	}
}

func (v *SubGHzView) HandleEsc() bool {
	if v.EditingFreq {
		v.EditingFreq = false
		v.FreqInputErr = ""
		return true
	}
	if v.TXConfirm {
		v.TXConfirm = false
		return true
	}
	if v.SavedTXConfirm {
		v.SavedTXConfirm = false
		return true
	}
	if v.JamConfirm {
		v.JamConfirm = false
		return true
	}
	if v.Listening {
		v.StopAll()
		v.Status = "Stopped"
		return true
	}
	if v.Recording {
		v.StopAll()
		v.RecRaw = nil
		v.Status = "Stopped (not saved)"
		return true
	}
	if v.JamActive {
		v.StopJam()
		return true
	}
	if v.Playing {
		v.Playing = false
		return true
	}
	if v.SpecFull {
		v.SpecFull = false
		return true
	}
	if v.SpecActive {
		v.StopSpec()
		return true
	}
	if v.SavedDecode {
		v.SavedDecode = false
		return true
	}
	if v.SavedDetail {
		v.SavedDetail = false
		return true
	}
	if v.HasSignal || v.LastSaved != "" || v.TXDone != "" || v.TXErr != "" {
		v.HasSignal = false
		v.LastRaw = nil
		v.LastSaved = ""
		v.LastAnalysis = subghz.SignalAnalysis{}
		v.TXDone = ""
		v.TXErr = ""
		v.Status = ""
		v.StatusErr = false
		return true
	}
	return false
}

func (v SubGHzView) RenderLines(w, h int, pal theme.Palette, tab SubGHzTab, focused bool) []string {
	if v.EditingFreq {
		return v.renderFreqPrompt(w, h, pal, focused)
	}
	switch tab {
	case SubTabRead:
		return v.renderRead(w, h, pal, focused)
	case SubTabSaved:
		return v.renderSaved(w, h, pal, focused)
	case SubTabJam:
		return v.renderJam(w, h, pal, focused)
	default:
		return v.renderSpec(w, h, pal, focused)
	}
}

func (v SubGHzView) renderFreqPrompt(w, h int, pal theme.Palette, focused bool) []string {
	return RenderPrompt(PromptOpts{
		Title:    DrillTitle("Manual Freq (MHz)", v.ASCII),
		Subtitle: fmt.Sprintf("Range %.2f-%.2f MHz (%s)", v.Frontend.MinMHz, v.Frontend.MaxMHz, v.Frontend.SKU),
		Value:    v.FreqInput,
		Err:      v.FreqInputErr,
		Focused:  focused,
	}, w, h, pal, v.Marquee)
}

func (v SubGHzView) badge(running bool, pal theme.Palette) string {
	if running {
		return RenderBadge(BadgeRun, pal)
	}
	if v.ProbeOK {
		return RenderBadge(BadgeReady, pal)
	}
	if v.ProbeErr != "" {
		return RenderBadge(BadgeErr, pal)
	}
	return RenderBadge(BadgeIdle, pal)
}

func subHeader(title, badge string, w int, pal theme.Palette) string {
	return PaneHeader(title, badge, w, pal)
}

func (v SubGHzView) renderRead(w, h int, pal theme.Palette, focused bool) []string {
	if v.ReadRawMode && (v.Recording || v.LastSaved != "") && !v.HasSignal && !v.TXConfirm {
		return v.renderRawCapture(w, h, pal, focused)
	}
	mut := styleMuted(pal)
	ok := styleSuccess(pal)
	warn := styleWarningBold(pal)
	errSt := styleDanger(pal)

	freq := v.FreqMHz()
	if v.TXConfirm {
		return RenderConfirm(ConfirmOpts{
			Title:   fmt.Sprintf("Replay %.2f MHz", freq),
			Warning: "Transmit Sub-GHz burst",
			Detail:  fmt.Sprintf("%.2f MHz %s %s", freq, v.Mod, v.txPowerLabel()),
			Safety:  "Antenna attached · ←→/p change power",
			Verb:    "Play",
			Focused: focused,
			ASCII:   v.ASCII,
		}, w, h, pal, v.Marquee)
	}

	modeTag := "Classic"
	if v.ReadRawMode {
		modeTag = "Raw"
	}
	lines := []string{PaneHeaderMarquee(fmt.Sprintf("Capture %.2fM %s", freq, modeTag), v.badge(v.Listening || v.Recording, pal), w, pal, v.Marquee)}
	const labelW = 7

	switch {
	case v.TXBusy:
		lines = append(lines, warn.Render(" Replaying at "+subghz.CC1101PowerPresets[0].Label+"…"))
	case v.TXErr != "":
		lines = append(lines, errSt.Render(" "+Truncate(v.TXErr, max(4, w-1))))
	case v.TXDone != "":
		lines = append(lines, ok.Render(" "+Truncate(v.TXDone, max(4, w-1))))
	}

	if v.HasSignal && !v.Listening {
		dur := subghz.RawDurationUS(v.LastRaw)
		a := v.LastAnalysis
		if a.Algorithm == "" {
			a = subghz.AnalyzeRaw(v.LastRaw, v.LastFreq, v.Mod)
		}
		algoStyle := ok
		algoVal := a.Algorithm
		if a.IsRolling {
			algoStyle = warn
		}
		lines = append(lines,
			PaneRowStyled("Signal", ok.Render(fmt.Sprintf("%d pulses · %.1f ms", len(v.LastRaw), float64(dur)/1000.0)), labelW, w, pal),
			PaneRowStyled("Algo", algoStyle.Render(Truncate(algoVal, max(6, w-labelW-2))), labelW, w, pal),
		)
		if a.DecodeNote != "" {
			lines = append(lines, PaneRow("Data", Truncate(a.DecodeNote, max(6, w-labelW-2)), labelW, w, pal))
		} else {
			lines = append(lines, PaneRow("Est", strings.TrimSpace(subEstimate(v.LastRaw)), labelW, w, pal))
		}
		lines = append(lines, PaneRow("Power", v.txPowerLabel()+"  [p/←→]", labelW, w, pal))
		action := SelectionMarker(true, v.ASCII) + "[Ent] Play  [s] Save"
		lines = append(lines, SelectableRow(action, true, focused, w, pal))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.Listening {
		ratio := (v.RSSI + 120.0) / 80.0
		gate := v.CaptureThresholdDBm()
		hintLine := mut.Render(fmt.Sprintf(" Hold remote (gate %.0f dBm)", gate))
		if v.RSSI >= gate {
			hintLine = ok.Render(" Carrier detected (capturing)")
		}
		lines = append(lines,
			PaneRowStyled("RSSI", styleText(pal).Render(fmt.Sprintf("%.0f dBm", v.RSSI))+ok.Render("  peak "+fmt.Sprintf("%.0f", v.PeakRSSI)), labelW, w, pal),
			" "+ok.Render(MiniBar(ratio, max(8, w-2), v.ASCII)),
			" "+mut.Render(Truncate(fmt.Sprintf("Listening… %d pulses", v.EdgeCount), max(4, w-1))),
			hintLine,
		)
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.Status != "" {
		st := mut
		if v.StatusErr {
			st = errSt
		}
		lines = append(lines, " "+st.Render(Truncate(v.Status, max(4, w-1))))
	}

	// Interactive Capture setup rows (replaces the old Freq tab cleanly):
	txt := styleText(pal)
	actionLabel := "Listen Classic [Ent]"
	if v.ReadRawMode {
		actionLabel = "Record Raw [Ent]"
	}
	modeVal := "Classic read"
	if v.ReadRawMode {
		modeVal = "Raw read"
	}
	rows := []struct {
		lbl string
		val string
		sty lipgloss.Style
	}{
		{"Action", actionLabel, ok},
		{"Mode", modeVal, styleAccent(pal)},
		{"Freq", fmt.Sprintf("%.2f MHz", freq), txt},
		{"Mod", v.Mod.String(), txt},
		{"Band", fmt.Sprintf("%s (%s)", v.Frontend.SKU, v.Frontend.Name), txt},
		{"Thr", fmt.Sprintf("%.0f dBm · gate %.0f", v.ReadThresholdDBm, v.CaptureThresholdDBm()), txt},
	}
	avail := max(1, h-len(lines))
	cur := clampInt(v.ReadCursor, 0, len(rows)-1)
	start, end := ScrollWindow(len(rows), cur, avail)
	for i := start; i < end; i++ {
		r := rows[i]
		lines = append(lines, FormRow(r.lbl, r.val, labelW, i == cur, focused, v.ASCII, r.sty, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v SubGHzView) renderRawCapture(w, h int, pal theme.Palette, focused bool) []string {
	mut := styleMuted(pal)
	warn := styleWarningBold(pal)
	ok := styleSuccess(pal)

	lines := []string{PaneHeaderMarquee(fmt.Sprintf("Capture Raw %.2fM", v.FreqMHz()), v.badge(v.Recording, pal), w, pal, v.Marquee)}
	const labelW = 7
	if v.Recording {
		elapsed := time.Since(v.RecStart).Seconds()
		lines = append(lines,
			warn.Render(fmt.Sprintf(" Recording  %.1fs · %d pulses", elapsed, len(v.RecRaw))),
			PaneRow("RSSI", fmt.Sprintf("%.0f dBm", v.RSSI), labelW, w, pal),
			PaneRow("Buffer", fmt.Sprintf("%.1f s", float64(subghz.RawDurationUS(v.RecRaw))/1e6), labelW, w, pal),
		)
		if v.LastAnalysis.Algorithm != "" {
			st := ok
			if v.LastAnalysis.IsRolling {
				st = warn
			}
			lines = append(lines, PaneRowStyled("Algo", st.Render(Truncate(v.LastAnalysis.Algorithm, max(6, w-labelW-2))), labelW, w, pal))
		}
		lines = append(lines, SelectableRow(SelectionMarker(true, v.ASCII)+"[Ent] Stop & Save", true, focused, w, pal))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	lines = append(lines,
		PaneRowStyled("Mode", styleAccent(pal).Render("Raw read  [m: Classic]"), labelW, w, pal),
		PaneRow("Writes", "~/czhax/subghz/*.sub", labelW, w, pal),
	)
	if v.LastSaved != "" {
		lbl := filepath.Base(v.LastSaved)
		if v.LastAnalysis.IsRolling {
			lbl += " · " + v.LastAnalysis.Algorithm
		}
		lines = append(lines, PaneRowStyled("Saved", ok.Render(Truncate(lbl, max(4, w-labelW-2))), labelW, w, pal))
	} else {
		lines = append(lines, " "+mut.Render("Continuous edges + rolling detect"))
	}
	lines = append(lines, SelectableRow(SelectionMarker(true, v.ASCII)+"[Ent] Record Raw", true, focused, w, pal))
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v SubGHzView) renderSaved(w, h int, pal theme.Palette, focused bool) []string {
	mut := styleMuted(pal)
	ok := styleSuccess(pal)
	warn := styleWarningBold(pal)
	errSt := styleDanger(pal)

	if v.SavedDetail && v.SavedIdx < len(v.Files) {
		f := v.Files[v.SavedIdx]
		analysis := subghz.AnalyzeSubFile(f)
		if v.SavedTXConfirm {
			title := "Replay " + filepath.Base(f.Path)
			warning := "Transmit saved Sub-GHz file"
			detail := fmt.Sprintf("%.2f MHz · %d pulses · %s", f.FrequencyMHz(), len(f.Raw), v.txPowerLabel())
			safety := "Antenna attached · ←→/p change power"
			if v.SavedEmulate {
				title = "Emulate " + filepath.Base(f.Path)
				warning = "Transmit rolling-code frame"
				detail = fmt.Sprintf("%.2f MHz · %d pulses · %s · %s", f.FrequencyMHz(), len(v.EmulateRaw), v.EmulateMode, v.txPowerLabel())
				safety = "Counter advanced where supported · ←→/p change power"
			}
			return RenderConfirm(ConfirmOpts{
				Title:   DrillTitle(title, v.ASCII),
				Warning: warning,
				Detail:  detail,
				Safety:  safety,
				Verb:    "Play",
				Focused: focused,
				ASCII:   v.ASCII,
			}, w, h, pal, v.Marquee)
		}
		if v.SavedDecode {
			badge := ok.Render("FIX")
			algoSty := ok
			if analysis.IsRolling {
				badge = warn.Render("ROLL")
				algoSty = warn
			}
			lines := []string{
				PaneHeaderMarquee(DrillTitle("Decode · "+filepath.Base(f.Path), v.ASCII), badge, w, pal, v.Marquee),
				PaneRowStyled("Algo", algoSty.Render(Truncate(analysis.Algorithm, max(6, w-9))), 7, w, pal),
				PaneRow("Enc", fmt.Sprintf("%s · %db", analysis.Encoding, analysis.BitCount), 7, w, pal),
				PaneRowStyled("Result", styleText(pal).Render(Truncate(analysis.DecodeNote, max(6, w-9))), 7, w, pal),
			}
			fr, hasFrame := v.SavedFrame, v.SavedHasFrame
			if !hasFrame {
				fr, hasFrame = subghz.RollingFrame(f)
			}
			if hasFrame {
				mode := "replay"
				if info, ok := rolling.Lookup(fr.Protocol); ok {
					mode = info.Emulation.String()
				}
				if fr.Serial != 0 {
					lines = append(lines, PaneRow("Sn", fmt.Sprintf("%X", fr.Serial), 7, w, pal))
				}
				if fr.Button != 0 {
					lines = append(lines, PaneRow("Btn", fmt.Sprintf("%X", fr.Button), 7, w, pal))
				}
				if fr.Counter != 0 {
					lines = append(lines, PaneRow("Cnt", fmt.Sprintf("%X", fr.Counter), 7, w, pal))
				}
				lines = append(lines, PaneRow("Emul", mode, 7, w, pal))
			}
			lines = append(lines, PaneRow("Power", v.txPowerLabel()+"  [p/←→]", 7, w, pal))
			if len(f.Key) > 0 {
				lines = append(lines, PaneRow("Key", fmt.Sprintf("%X", f.Key), 7, w, pal))
			}
			if v.PlayErr != "" {
				lines = append(lines, " "+errSt.Render(Truncate(v.PlayErr, max(4, w-1))))
			}
			lines = append(lines, SelectableRow(SelectionMarker(true, v.ASCII)+"[e] Emulate  [Esc] Back", true, focused, w, pal))
			return v.Marquee.SplitLinesPadded(lines, w, h)
		}
		lines := []string{PaneHeaderMarquee(DrillTitle("Play Signal", v.ASCII), v.badge(v.Playing, pal), w, pal, v.Marquee)}
		const labelW = 7
		lines = append(lines,
			PaneRow("File", filepath.Base(f.Path), labelW, w, pal),
			PaneRow("Freq", fmt.Sprintf("%.2f MHz", f.FrequencyMHz()), labelW, w, pal),
		)
		algoStyle := ok
		if analysis.IsRolling {
			algoStyle = warn
		}
		lines = append(lines, PaneRowStyled("Algo", algoStyle.Render(Truncate(analysis.Algorithm, max(6, w-labelW-2))), labelW, w, pal))
		if f.IsRaw() {
			lines = append(lines, PaneRow("Pulses", fmt.Sprintf("%d · %.1f ms", len(f.Raw), float64(subghz.RawDurationUS(f.Raw))/1000.0), labelW, w, pal))
		} else {
			lines = append(lines, PaneRow("Bits", fmt.Sprintf("%d · TE %d", f.Bit, f.TE), labelW, w, pal))
		}
		lines = append(lines, PaneRow("Power", v.txPowerLabel()+"  [p/←→]", labelW, w, pal))
		if v.PlayErr != "" {
			lines = append(lines, " "+errSt.Render(Truncate(v.PlayErr, max(4, w-1))))
		} else if v.PlayMsg != "" {
			lines = append(lines, " "+ok.Render(Truncate(v.PlayMsg, max(4, w-1))))
		}
		if f.IsRaw() {
			lines = append(lines, SelectableRow(SelectionMarker(true, v.ASCII)+"[Ent] Play  [d] Decode  [x] Del", true, focused, w, pal))
		} else {
			lines = append(lines, SelectableRow(SelectionMarker(true, v.ASCII)+"[Ent/d] Decode  [x] Del", true, focused, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	lines := []string{PaneHeaderMarquee("Play · "+filepath.Base(v.Dir), RenderInfoBadge(fmt.Sprintf("%d·%s", len(v.Files), v.Frontend.SKU), pal), w, pal, v.Marquee)}
	if len(v.Files) == 0 {
		lines = append(lines, " "+mut.Render("No .sub files yet"))
		lines = append(lines, " "+mut.Render("Press Ent in Spec -> Read first"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	avail := h - 1
	start, end := ScrollWindow(len(v.Files), v.SavedIdx, avail)
	for i := start; i < end; i++ {
		f := v.Files[i]
		name := filepath.Base(f.Path)
		kind := "KEY"
		if f.IsRaw() {
			a := subghz.AnalyzeSubFile(f)
			if a.IsRolling {
				kind = "ROLL"
			} else {
				kind = fmt.Sprintf("%dp", len(f.Raw))
			}
		} else if subghz.AnalyzeSubFile(f).IsRolling {
			kind = "ROLL"
		}
		tag := fmt.Sprintf("%.2fM %s", f.FrequencyMHz(), kind)
		lines = append(lines, MenuRow(name, tag, i == v.SavedIdx, focused, v.ASCII, mut, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v SubGHzView) renderSpec(w, h int, pal theme.Palette, focused bool) []string {
	lbl := styleSecondary(pal)
	txt := styleText(pal)
	mut := styleMuted(pal)
	ok := styleSuccess(pal)
	warn := styleWarningBold(pal)
	errSt := styleDanger(pal)

	basePreset := v.SpecPresetDef()
	preset := v.EffectiveSpecPreset()
	zoomTag := ""
	if v.SpecZoom > 0 {
		zoomTag = " " + v.SpecZoomLabel()
	}
	title := fmt.Sprintf("Sub %s %s%s", v.Frontend.SKU, preset.Name, zoomTag)
	if v.SpecActive && v.SpecCycle > 0 {
		title = fmt.Sprintf("Sub %s %s%s c%d", v.Frontend.SKU, preset.Name, zoomTag, v.SpecCycle+1)
	}
	selMHz := v.SelectedFreqMHz()
	curRSSIStr := "--"
	if len(v.SpecPts) > 0 {
		cur := clampInt(v.SpecCursor, 0, len(v.SpecPts)-1)
		curRSSIStr = fmt.Sprintf("%.0fdB", v.SpecPts[cur].RSSIdBm)
	}

	var lines []string
	if v.SpecFull && v.SpecView == subSpecViewWaterfall && (len(v.SpecPts) > 0 || v.SpecActive) {
		dot := "■"
		headStyle := styleAccent(pal)
		if v.SpecActive {
			dot = "●"
			headStyle = ok
		}
		head := fmt.Sprintf("%s %.1f-%.1f%s %.2fM %s f:pane",
			dot, preset.StartMHz, preset.EndMHz, zoomTag, selMHz, curRSSIStr)
		lines = []string{headStyle.Render(v.Marquee.FitLine(head, w))}
	} else {
		lines = []string{subHeader(title, v.badge(v.SpecActive, pal), w, pal)}
		if v.SpecErr != "" {
			lines = append(lines, errSt.Render(Truncate(v.SpecErr, w)))
		}
	}
	if v.SpecActive && len(v.SpecPts) == 0 {
		lines = append(lines, warn.Render(v.Marquee.FitLine(fmt.Sprintf("Sweeping %.1f-%.1f MHz%s… %.2fM", preset.StartMHz, preset.EndMHz, zoomTag, selMHz), w)))
		lines = append(lines, mut.Render(v.Marquee.FitLine("Ent:capture  m:wfall  b:band", w)))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if len(v.SpecPts) == 0 {
		lines = append(lines,
			lbl.Render("Range ")+txt.Render(fmt.Sprintf("%.1f-%.1f MHz%s  %.2fM", preset.StartMHz, preset.EndMHz, zoomTag, selMHz)),
			mut.Render(v.Marquee.FitLine("Space: sweep  Ent: capture @cur", w)),
			mut.Render(v.Marquee.FitLine("m: wfall  z/x: zoom  p: preset", w)),
			mut.Render(v.Marquee.FitLine("b: band "+v.Frontend.SKU+" ("+v.Frontend.Name+")", w)),
		)
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	raw := make([]float64, len(v.SpecPts))
	peakIdx := 0
	for i, pt := range v.SpecPts {
		raw[i] = pt.RSSIdBm
		if pt.RSSIdBm > v.SpecPts[peakIdx].RSSIdBm {
			peakIdx = i
		}
	}
	lo, hi, gamma := radioContrastWindow(raw, v.SpecContrast)
	if v.SpecContrast == 0 && basePreset.Name != "Full" {
		lo, hi = -115, -65
	}
	cur := clampInt(v.SpecCursor, 0, len(v.SpecPts)-1)
	peak := v.SpecPts[peakIdx]

	if v.SpecView == subSpecViewWaterfall {
		sixel := v.Caps.Sixel && v.SixelRow1 > 0 && v.SixelCol1 > 0
		headerRows := len(lines)
		footerRows := 1
		if v.SpecFull {
			footerRows = 0
		}
		if !sixel {
			footerRows++ // cell marker row
		}
		canvasH := max(2, h-headerRows-footerRows)
		cellW := max(3, v.Caps.CellW)
		canvasRows, usedSixel := renderWaterfallCanvas(waterfallCanvasOpts{
			Width:     w,
			CanvasH:   canvasH,
			Bins:      raw,
			History:   v.SpecWaterfall,
			DefaultDB: -120,
			LoDB:      lo,
			HiDB:      hi,
			Gamma:     gamma,
			CursorCol: v.specCursorColumn(w, preset),
			CursorPx:  v.specCursorColumn(w*cellW, preset),
			Caps:      v.Caps,
			SixelRow1: v.SixelRow1 + headerRows,
			SixelCol1: v.SixelCol1,
			ASCII:     v.ASCII,
			Pal:       pal,
		})
		lines = append(lines, canvasRows...)
		if !v.SpecFull {
			modeHint := "Ent:cap f:full"
			if !usedSixel {
				modeHint = fmt.Sprintf("pk %.1fM", peak.FreqMHz)
			}
			readout := fmt.Sprintf("%.2fM %.0fdBm %s · %s", selMHz, v.SpecPts[cur].RSSIdBm, v.SpecZoomLabel(), modeHint)
			lines = append(lines, lbl.Render(v.Marquee.FitLine(readout, w)))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	vals := make([]int, len(v.SpecPts))
	for i, pt := range v.SpecPts {
		vals[i] = dbmToPercent(pt.RSSIdBm, lo, hi, gamma)
	}
	win := fmt.Sprintf("span %.0f/%.0f", lo, hi)
	if v.SpecContrast > 0 {
		win = fmt.Sprintf("win %.0f/%.0f", lo, hi)
	}
	lines = append(lines, lbl.Render("Peak ")+ok.Render(v.Marquee.FitLine(fmt.Sprintf("%.2fM %.0fdBm %s", peak.FreqMHz, peak.RSSIdBm, win), max(1, w-5))))
	rows := clampInt(h-len(lines)-2, 2, 8)
	bars := renderSpectrumBars(vals, max(8, w), rows, cur, v.ASCII, pal)
	lines = append(lines, bars...)
	hint := "a/d cur  Ent cap  m wfall  b band"
	if !v.SpecActive {
		hint = "a/d cur  Ent cap  Space sweep"
	}
	lines = append(lines,
		lbl.Render("Curs ")+txt.Render(v.Marquee.FitLine(fmt.Sprintf("%.2f MHz %.0f dBm %s", selMHz, v.SpecPts[cur].RSSIdBm, v.SpecZoomLabel()), max(1, w-5))),
		mut.Render(v.Marquee.FitLine(hint, w)),
	)
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v SubGHzView) renderJam(w, h int, pal theme.Palette, focused bool) []string {
	txt := styleText(pal)
	warn := styleWarningBold(pal)
	ok := styleSuccess(pal)
	errSt := styleDanger(pal)

	rng := v.currentJamRange()
	pwr := v.currentJamPower()
	modeName := subghz.SubJamModeName(v.JamMode)
	hopMS := v.JamHopMS()
	hopStr := fmt.Sprintf("%d ms", hopMS)
	if hopMS == 0 {
		hopStr = "0 ms (max)"
	}
	rangeDesc := fmt.Sprintf("%.2f-%.2fM", rng.StartMHz, rng.EndMHz)
	if rng.StartMHz == rng.EndMHz {
		rangeDesc = fmt.Sprintf("%.2f MHz", rng.StartMHz)
	}

	if v.JamConfirm {
		return RenderConfirm(ConfirmOpts{
			Title:   "Start Sub-GHz Jam",
			Warning: "Transmit RF interference on " + rangeDesc,
			Detail:  fmt.Sprintf("%s · %s · hop %dms", modeName, pwr.Label, hopMS),
			Safety:  "Antenna attached · Authorized testing only",
			Verb:    "Jam",
			Focused: focused,
			ASCII:   v.ASCII,
		}, w, h, pal, v.Marquee)
	}

	lines := []string{PaneHeaderMarquee("Sub-GHz Jam", v.badge(v.JamActive, pal), w, pal, v.Marquee)}
	const labelW = 7
	if v.JamActive {
		elapsed := int(time.Since(v.JamStart).Seconds())
		curMHz := v.JamCurMHz
		if curMHz <= 0 {
			curMHz = (rng.StartMHz + rng.EndMHz) / 2
		}
		lines = append(lines,
			warn.Render(fmt.Sprintf(" Jamming %s (%ds)", modeName, elapsed)),
			PaneRow("Freq", fmt.Sprintf("%.2f MHz  (%s)", curMHz, rng.Name), labelW, w, pal),
			PaneRowStyled("Power", warn.Render(fmt.Sprintf("%s · hop %dms", pwr.Label, hopMS)), labelW, w, pal),
			PaneRow("TX", fmt.Sprintf("%d frames", v.JamCycles), labelW, w, pal),
			SelectableRow(SelectionMarker(true, v.ASCII)+"[Esc] Stop jammer", true, focused, w, pal),
		)
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.JamErr != "" {
		lines = append(lines, " "+errSt.Render(Truncate(v.JamErr, max(4, w-1))))
	}
	pwrSty := ok
	if v.JamPowerIdx >= 3 {
		pwrSty = warn
	}
	rows := []struct {
		lbl string
		val string
		sty lipgloss.Style
	}{
		{"Mode", modeName, txt},
		{"Range", rng.Name + " (" + rng.Note + ")", txt},
		{"Freq", fmt.Sprintf("%.2f MHz [Ent]", v.EffectiveJamFreqMHz()), txt},
		{"Hop", hopStr, txt},
		{"Power", pwr.Label, pwrSty},
		{"Mod", v.Mod.String(), txt},
		{"Band", fmt.Sprintf("%s (%s)", v.Frontend.SKU, v.Frontend.Name), txt},
		{"Action", "Start jammer [Ent]", ok},
	}
	avail := h - len(lines)
	cur := clampInt(v.JamCursor, 0, len(rows)-1)
	start, end := ScrollWindow(len(rows), cur, avail)
	for i := start; i < end; i++ {
		r := rows[i]
		lines = append(lines, FormRow(r.lbl, r.val, labelW, i == cur, focused, v.ASCII, r.sty, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// subEstimate labels a capture from its pulse statistics. It deliberately
// stays conservative: this is a heuristic, not a protocol decoder.
func subEstimate(raw []int32) string {
	if len(raw) < 4 {
		return " short burst"
	}
	var pos, neg int
	var posN, negN int
	for _, v := range raw {
		if v > 0 {
			pos += int(v)
			posN++
		} else {
			neg -= int(v)
			negN++
		}
	}
	if posN == 0 || negN == 0 {
		return " OOK"
	}
	posAvg := pos / posN
	negAvg := neg / negN
	switch {
	case posAvg < 250 && negAvg < 250:
		return fmt.Sprintf(" OOK fast (~%dus)", posAvg)
	case posAvg > 900 || negAvg > 900:
		return fmt.Sprintf(" OOK slow (~%dus)", posAvg)
	default:
		return fmt.Sprintf(" OOK ~%d/%dus", posAvg, negAvg)
	}
}

func (v SubGHzView) CaptureThresholdDBm() float64 {
	gate := v.ReadThresholdDBm
	if v.NoiseFloorDBm < 0 && v.NoiseFloorDBm+6 > gate {
		gate = v.NoiseFloorDBm + 6
	}
	return gate
}

func (v SubGHzView) txPowerLabel() string {
	idx := clampInt(v.TXPowerIdx, 0, len(subghz.CC1101PowerPresets)-1)
	return subghz.CC1101PowerPresets[idx].Label
}

func (v *SubGHzView) cycleTXPower(delta int) {
	n := len(subghz.CC1101PowerPresets)
	v.TXPowerIdx = clampInt(v.TXPowerIdx+delta, 0, n-1)
}
