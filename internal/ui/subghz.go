package ui

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/czhax/czhax/internal/subghz"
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

// SubGHzView is the Flipper-inspired Sub-GHz front-end: hold-to-read, read
// raw, saved signal browser and a frequency/settings list.
type SubGHzView struct {
	ASCII   bool
	Marquee Marquee

	BusFactory func() subghz.Bus
	Dir        string
	Frontend   subghz.SubGHzFrontend

	Probing  bool
	ProbeOK  bool
	ProbeErr string

	FreqIdx int
	Mod     subghz.CC1101Modulation
	Power   int

	Listening  bool
	ListSeq    int
	ListenCxl  context.CancelFunc
	ListenCh   chan subReadUpdate
	RSSI       float64
	PeakRSSI   float64
	EdgeCount  int
	HasSignal  bool
	LastRaw    []int32
	LastFreq   float64
	LastPreset string
	Status     string
	StatusErr  bool

	Recording bool
	RecSeq    int
	RecCancel context.CancelFunc
	RecCh     chan subReadUpdate
	RecRaw    []int32
	RecStart  time.Time
	LastSaved string

	Files       []subghz.SubFile
	SavedIdx    int
	SavedDetail bool
	Playing     bool
	PlayErr     string
	PlayMsg     string

	TXConfirm bool
	TXRaw     []int32
	TXBusy    bool
	TXErr     string
	TXDone    string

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

	// Terminal pixel capabilities injected by AppModel for Sixel/TrueColor waterfall.
	Caps      TermCaps
	SixelRow1 int
	SixelCol1 int

	FreqRow int
}

type subReadUpdate struct {
	rssi   float64
	raw    []int32
	pulses int
	err    error
}

type subSpecUpdate struct {
	pts   []subghz.CC1101SweepPoint
	cycle int
}

// NewSubGHzView creates a Sub-GHz view with safe OOK / lowest-power defaults.
func NewSubGHzView(dir string) SubGHzView {
	f := subghz.SubGHzFrontendBySKU("424")
	return SubGHzView{
		BusFactory:   func() subghz.Bus { return subghz.NewLinuxBus() },
		Dir:          dir,
		Frontend:     f,
		FreqIdx:      subghz.NearestFreqPresetIndex(subghz.FreqPresetsForFrontend(f.SKU), f.DefaultMHz),
		Mod:          subghz.CCModOOK,
		Power:        0,
		SpecPreset:   0,
		SpecContrast: 0,
	}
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
	v.SpecPreset = 0
	v.SpecZoom = 0
	v.SpecFull = false
	v.SpecPts = nil
	v.SpecWaterfall = nil
	v.SpecCursor = 0
	v.SpecCursorMHz = 0
	v.SpecPendingFocusMHz = 0
	v.SpecCycle = 0
	v.HasSignal = false
	v.LastRaw = nil
	v.LastFreq = 0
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
	v.SpecPendingFocusMHz = v.specFocusMHz()
	v.SpecZoom = next
	v.SpecWaterfall = nil
	hadPts := len(v.SpecPts) > 0
	v.SpecPts = nil
	return v.SpecActive || hadPts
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
	v.SpecCursorMHz = v.SpecPts[best].FreqMHz
}

func (v SubGHzView) specCursorColumn(cols int, preset subghz.CC1101SweepPreset) int {
	if cols <= 1 || len(v.SpecPts) == 0 {
		return 0
	}
	cur := clampInt(v.SpecCursor, 0, len(v.SpecPts)-1)
	if preset.EndMHz > preset.StartMHz {
		col := int(math.Round((v.SpecPts[cur].FreqMHz - preset.StartMHz) / (preset.EndMHz - preset.StartMHz) * float64(cols-1)))
		return clampIndex(col, cols)
	}
	if len(v.SpecPts) == 1 {
		return 0
	}
	return clampIndex(cur*(cols-1)/(len(v.SpecPts)-1), cols)
}

func (v *SubGHzView) currentPreset() subghz.SubFreqPreset {
	presets := v.FreqPresets()
	i := clampInt(v.FreqIdx, 0, max(0, len(presets)-1))
	p := presets[i]
	p.Mod = v.Mod
	if v.Mod != subghz.CCModOOK {
		p.Preset = subghz.SubPreset2FSKDev
	}
	return p
}

func (v *SubGHzView) FreqMHz() float64 { return v.currentPreset().MHz }

func (v *SubGHzView) AnyActive() bool {
	return v.Listening || v.Recording || v.Playing || v.TXBusy || v.SpecActive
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
	v.StopSpec()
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
	if v.TXConfirm {
		v.TXConfirm = false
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
	if v.SavedDetail {
		v.SavedDetail = false
		return true
	}
	return false
}

func (v SubGHzView) RenderLines(w, h int, pal theme.Palette, tab SubGHzTab, focused bool) []string {
	switch tab {
	case SubTabRaw:
		return v.renderRaw(w, h, pal, focused)
	case SubTabSaved:
		return v.renderSaved(w, h, pal, focused)
	case SubTabSpec:
		return v.renderSpec(w, h, pal, focused)
	case SubTabFreq:
		return v.renderFreq(w, h, pal, focused)
	default:
		return v.renderRead(w, h, pal, focused)
	}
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
	lbl := styleSecondary(pal)
	txt := styleText(pal)
	mut := styleMuted(pal)
	ok := styleSuccess(pal)
	warn := styleWarningBold(pal)
	errSt := styleDanger(pal)
	sel := styleSelected(pal)

	freq := v.FreqMHz()
	lines := []string{subHeader(fmt.Sprintf("Read %.2f MHz", freq), v.badge(v.Listening, pal), w, pal)}

	switch {
	case v.TXConfirm:
		detail := fmt.Sprintf("%.2f MHz %s %s", freq, v.Mod, subghz.CC1101PowerPresets[0].Label)
		lines = append(lines,
			warn.Render(Truncate("! TX CONFIRM", w)),
			txt.Render(Truncate("Antenna attached, PA_MIN only", w)),
			mut.Render(Truncate(detail, w)),
			sel.Render(FitLine(" [y/Enter] Play   [n/Esc] Back", w)),
		)
		return v.Marquee.SplitLinesPadded(lines, w, h)
	case v.TXBusy:
		lines = append(lines, warn.Render("Replaying at "+subghz.CC1101PowerPresets[0].Label+"..."))
	case v.TXErr != "":
		lines = append(lines, errSt.Render(Truncate(v.TXErr, w)))
	case v.TXDone != "":
		lines = append(lines, ok.Render(Truncate(v.TXDone, w)))
	}

	if v.HasSignal && !v.Listening {
		dur := subghz.RawDurationUS(v.LastRaw)
		lines = append(lines,
			ok.Render(fmt.Sprintf("Signal  %d pulses", len(v.LastRaw))),
			lbl.Render("Length  ")+txt.Render(fmt.Sprintf("%.1f ms  %.2f MHz", float64(dur)/1000.0, v.LastFreq)),
			lbl.Render("Estimate")+txt.Render(subEstimate(v.LastRaw)),
		)
		if focused {
			lines = append(lines, sel.Render(FitLine(" [Enter] Play  [s] Save  [Esc] Clear", w)))
		} else {
			lines = append(lines, mut.Render("[Enter] Play  [s] Save  [Esc] Clear"))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.Listening {
		ratio := (v.RSSI + 120.0) / 80.0
		hintLine := mut.Render("Hold the remote button now")
		if v.RSSI >= subSignalRSSI {
			hintLine = ok.Render("Carrier detected (listening)")
		}
		lines = append(lines,
			lbl.Render("RSSI    ")+txt.Render(fmt.Sprintf("%.0f dBm", v.RSSI))+ok.Render("  peak "+fmt.Sprintf("%.0f", v.PeakRSSI)),
			ok.Render(MiniBar(ratio, max(8, w-2), v.ASCII)),
			mut.Render(Truncate(fmt.Sprintf("Listening... %d pulses", v.EdgeCount), w)),
			hintLine,
		)
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	lines = append(lines,
		lbl.Render("Frequency ")+txt.Render(fmt.Sprintf("%.2f MHz", freq)),
		lbl.Render("Mode      ")+txt.Render(fmt.Sprintf("%s  %s", v.Mod, subghz.CC1101PowerPresets[0].Label)),
	)
	if v.Status != "" {
		st := mut
		if v.StatusErr {
			st = errSt
		}
		lines = append(lines, st.Render(Truncate(v.Status, w)))
	}
	lines = append(lines, "")
	if focused {
		lines = append(lines, sel.Render(FitLine(" [Enter] Listen", w)))
	} else {
		lines = append(lines, mut.Render("Enter to listen"))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v SubGHzView) renderRaw(w, h int, pal theme.Palette, focused bool) []string {
	lbl := styleSecondary(pal)
	txt := styleText(pal)
	mut := styleMuted(pal)
	warn := styleWarningBold(pal)
	ok := styleSuccess(pal)
	sel := styleSelected(pal)

	lines := []string{subHeader(fmt.Sprintf("Read Raw %.2f MHz", v.FreqMHz()), v.badge(v.Recording, pal), w, pal)}
	if v.Recording {
		elapsed := time.Since(v.RecStart).Seconds()
		lines = append(lines,
			warn.Render(fmt.Sprintf("Recording  %.1fs  %d pulses", elapsed, len(v.RecRaw))),
			lbl.Render("RSSI    ")+txt.Render(fmt.Sprintf("%.0f dBm", v.RSSI)),
			lbl.Render("Buffer  ")+txt.Render(fmt.Sprintf("%.1f s of signal", float64(subghz.RawDurationUS(v.RecRaw))/1e6)),
			mut.Render("Press Enter to stop & save"),
		)
		if focused {
			lines = append(lines, sel.Render(FitLine(" [Enter] Stop & Save", w)))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	lines = append(lines,
		lbl.Render("Writes  ")+txt.Render("~/czhax/subghz/*.sub"),
	)
	if v.LastSaved != "" {
		lines = append(lines, ok.Render(Truncate("Saved "+filepath.Base(v.LastSaved), w)))
	} else {
		lines = append(lines, mut.Render("No raw capture yet"))
	}
	lines = append(lines, mut.Render("Records every edge above noise"))
	lines = append(lines, "")
	if focused {
		lines = append(lines, sel.Render(FitLine(" [Enter] Start recording", w)))
	} else {
		lines = append(lines, mut.Render("Enter to record"))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v SubGHzView) renderSaved(w, h int, pal theme.Palette, focused bool) []string {
	lbl := styleSecondary(pal)
	txt := styleText(pal)
	mut := styleMuted(pal)
	sel := styleSelected(pal)
	ok := styleSuccess(pal)
	errSt := styleDanger(pal)

	if v.SavedDetail && v.SavedIdx < len(v.Files) {
		f := v.Files[v.SavedIdx]
		lines := []string{subHeader("Saved Signal", v.badge(v.Playing, pal), w, pal)}
		lines = append(lines,
			lbl.Render("File  ")+txt.Render(Truncate(filepath.Base(f.Path), max(8, w-6))),
			lbl.Render("Freq  ")+txt.Render(fmt.Sprintf("%.2f MHz", f.FrequencyMHz())),
		)
		if f.IsRaw() {
			lines = append(lines,
				lbl.Render("Pulses")+txt.Render(fmt.Sprintf(" %d  %.1f ms", len(f.Raw), float64(subghz.RawDurationUS(f.Raw))/1000.0)),
				lbl.Render("Format")+txt.Render(" "+f.Preset),
			)
		} else {
			lines = append(lines,
				lbl.Render("Proto ")+txt.Render(" "+orDefault(f.Protocol, "key")),
				lbl.Render("Bits  ")+txt.Render(fmt.Sprintf(" %d  TE %d", f.Bit, f.TE)),
			)
		}
		if v.PlayErr != "" {
			lines = append(lines, errSt.Render(Truncate(v.PlayErr, w)))
		} else if v.PlayMsg != "" {
			lines = append(lines, ok.Render(Truncate(v.PlayMsg, w)))
		}
		if f.IsRaw() {
			lines = append(lines, mut.Render("Enter Play  x Delete  Esc Back"))
		} else {
			lines = append(lines, mut.Render("Key file: view only  Esc Back"))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	lines := []string{subHeader("Saved  "+v.Dir, v.badge(false, pal), w, pal)}
	if len(v.Files) == 0 {
		lines = append(lines, mut.Render("No .sub files yet"))
		lines = append(lines, mut.Render("Use Read / Read Raw first"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	avail := h - 1
	start, end := ScrollWindow(len(v.Files), v.SavedIdx, avail)
	for i := start; i < end; i++ {
		f := v.Files[i]
		name := filepath.Base(f.Path)
		kind := "KEY"
		if f.IsRaw() {
			kind = fmt.Sprintf("%dp", len(f.Raw))
		}
		row := fmt.Sprintf(" %-20s %7.2f %s", Truncate(name, max(8, w-16)), f.FrequencyMHz(), kind)
		if i == v.SavedIdx && focused {
			lines = append(lines, sel.Render(FitLine(row, w)))
		} else if i == v.SavedIdx {
			lines = append(lines, txt.Bold(true).Render(FitLine(row, w)))
		} else {
			lines = append(lines, txt.Render(FitLine(row, w)))
		}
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
	title := fmt.Sprintf("Sub-GHz %s%s", preset.Name, zoomTag)
	if v.SpecActive && v.SpecCycle > 0 {
		title = fmt.Sprintf("Sub-GHz %s%s c%d", preset.Name, zoomTag, v.SpecCycle+1)
	}
	var lines []string
	if v.SpecFull && v.SpecView == subSpecViewWaterfall && len(v.SpecPts) > 0 {
		cur := clampInt(v.SpecCursor, 0, len(v.SpecPts)-1)
		dot := "■"
		headStyle := styleAccent(pal)
		if v.SpecActive {
			dot = "●"
			headStyle = ok
		}
		head := fmt.Sprintf("%s %.1f-%.1f%s %.2fM %.0fdB f:pane",
			dot, preset.StartMHz, preset.EndMHz, zoomTag,
			v.SpecPts[cur].FreqMHz, v.SpecPts[cur].RSSIdBm)
		lines = []string{headStyle.Render(v.Marquee.FitLine(head, w))}
	} else {
		lines = []string{subHeader(title, v.badge(v.SpecActive, pal), w, pal)}
		if v.SpecErr != "" {
			lines = append(lines, errSt.Render(Truncate(v.SpecErr, w)))
		}
	}
	if v.SpecActive && len(v.SpecPts) == 0 {
		lines = append(lines, warn.Render(v.Marquee.FitLine(fmt.Sprintf("Sweeping %.1f-%.1f MHz%s...", preset.StartMHz, preset.EndMHz, zoomTag), w)))
		lines = append(lines, mut.Render(v.Marquee.FitLine("Space: stop  m: wfall  z/x: zoom", w)))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if len(v.SpecPts) == 0 {
		lines = append(lines,
			lbl.Render("Range ")+txt.Render(fmt.Sprintf("%.1f-%.1f MHz%s", preset.StartMHz, preset.EndMHz, zoomTag)),
			mut.Render(v.Marquee.FitLine("Enter/Space: start auto sweep", w)),
			mut.Render(v.Marquee.FitLine("m: wfall  z/x: zoom  p: preset", w)),
			mut.Render(v.Marquee.FitLine("Matching network is per-SKU (424/824/924)", w)),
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
			modeHint := "f:full"
			if !usedSixel {
				modeHint = fmt.Sprintf("pk %.1fM", peak.FreqMHz)
			}
			readout := fmt.Sprintf("%.2fM %.0fdBm %s · %s", v.SpecPts[cur].FreqMHz, v.SpecPts[cur].RSSIdBm, v.SpecZoomLabel(), modeHint)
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
	hint := "←→ cur  m wfall  z/x zoom  p preset"
	if !v.SpecActive {
		hint = "←→ cur  m wfall  z/x zoom  Space go"
	}
	lines = append(lines,
		lbl.Render("Curs ")+txt.Render(v.Marquee.FitLine(fmt.Sprintf("%.2f MHz %.0f dBm %s", v.SpecPts[cur].FreqMHz, v.SpecPts[cur].RSSIdBm, v.SpecZoomLabel()), max(1, w-5))),
		mut.Render(v.Marquee.FitLine(hint, w)),
	)
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v SubGHzView) renderFreq(w, h int, pal theme.Palette, focused bool) []string {
	lbl := styleSecondary(pal)
	txt := styleText(pal)
	mut := styleMuted(pal)
	sel := styleSelected(pal)

	rows := []struct{ K, V string }{
		{"Band", v.Frontend.SKU + " (" + v.Frontend.Name + ")"},
		{"Frequency", fmt.Sprintf("%.2f MHz", v.FreqMHz())},
		{"Modulation", v.Mod.String()},
		{"Preset", v.currentPreset().Preset},
		{"TX power", subghz.CC1101PowerPresets[0].Label + " (safe)"},
	}
	lines := []string{subHeader("Sub-GHz Settings", v.badge(false, pal), w, pal)}
	avail := h - 1
	start, end := ScrollWindow(len(rows)+1, v.FreqRow, avail)
	for i := start; i < end; i++ {
		if i == len(rows) {
			if i == v.FreqRow && focused {
				lines = append(lines, sel.Render(FitLine(" [<] Prev freq   [>] Next freq", w)))
			} else {
				lines = append(lines, mut.Render("< > change band / frequency"))
			}
			continue
		}
		r := rows[i]
		line := fmt.Sprintf(" %-10s %s", r.K, r.V)
		if i == v.FreqRow && focused {
			lines = append(lines, sel.Render(FitLine(line, w)))
		} else {
			lines = append(lines, lbl.Render(fmt.Sprintf(" %-10s ", r.K))+txt.Render(Truncate(r.V, max(4, w-12))))
		}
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
