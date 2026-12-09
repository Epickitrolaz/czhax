package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/czhax/czhax/internal/subghz"
	"github.com/czhax/czhax/internal/theme"
)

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

	SpecActive   bool
	SpecSeq      int
	SpecCycle    int
	SpecContrast int
	SpecPts      []subghz.CC1101SweepPoint
	SpecCursor   int
	SpecPreset   int
	SpecErr      string
	SpecCancel   context.CancelFunc
	SpecCh       chan subSpecUpdate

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
	v.SpecPts = nil
	v.SpecCursor = 0
	v.SpecCycle = 0
	v.HasSignal = false
	v.LastRaw = nil
	v.LastFreq = 0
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
		lines = append(lines,
			lbl.Render("RSSI    ")+txt.Render(fmt.Sprintf("%.0f dBm", v.RSSI))+ok.Render("  peak "+fmt.Sprintf("%.0f", v.PeakRSSI)),
			ok.Render(MiniBar(ratio, max(8, w-2), v.ASCII)),
			mut.Render(Truncate(fmt.Sprintf("Listening... %d pulses", v.EdgeCount), w)),
			mut.Render("Hold the remote button now"),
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

	preset := v.SpecPresetDef()
	title := fmt.Sprintf("Sub-GHz %s", preset.Name)
	if v.SpecActive && v.SpecCycle > 0 {
		title = fmt.Sprintf("Sub-GHz %s cycle %d", preset.Name, v.SpecCycle+1)
	}
	lines := []string{subHeader(title, v.badge(v.SpecActive, pal), w, pal)}
	if v.SpecErr != "" {
		lines = append(lines, errSt.Render(Truncate(v.SpecErr, w)))
	}
	if v.SpecActive && len(v.SpecPts) == 0 {
		lines = append(lines, warn.Render(fmt.Sprintf("Sweeping %.0f-%.0f MHz...", preset.StartMHz, preset.EndMHz)))
		lines = append(lines, mut.Render("Space: stop  p: preset"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if len(v.SpecPts) == 0 {
		lines = append(lines,
			lbl.Render("Range ")+txt.Render(fmt.Sprintf("%.0f-%.0f MHz", preset.StartMHz, preset.EndMHz)),
			mut.Render("Enter/Space: start auto sweep"),
			mut.Render("p: preset  ←→: cursor"),
			mut.Render("Matching network is per-SKU (424/824/924)"),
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
	if v.SpecContrast == 0 && preset.Name != "Full" {
		lo, hi = -115, -65
	}
	vals := make([]int, len(v.SpecPts))
	for i, pt := range v.SpecPts {
		vals[i] = dbmToPercent(pt.RSSIdBm, lo, hi, gamma)
	}
	cur := clampInt(v.SpecCursor, 0, len(v.SpecPts)-1)
	rows := clampInt(h-4, 3, 8)
	bars := renderSpectrumBars(vals, max(8, w), rows, cur, v.ASCII, pal)
	peak := v.SpecPts[peakIdx]
	win := fmt.Sprintf("span %.0f/%.0f", lo, hi)
	if v.SpecContrast > 0 {
		win = fmt.Sprintf("win %.0f/%.0f", lo, hi)
	}
	lines = append(lines, lbl.Render("Peak ")+ok.Render(fmt.Sprintf("%.2fM %.0fdBm %s", peak.FreqMHz, peak.RSSIdBm, win)))
	lines = append(lines, bars...)
	hint := "←→ cur  p preset  Space stop"
	if !v.SpecActive {
		hint = "←→ cur  p preset  Space sweep"
	}
	lines = append(lines,
		lbl.Render("Curs ")+txt.Render(fmt.Sprintf("%.2f MHz %.0f dBm", v.SpecPts[cur].FreqMHz, v.SpecPts[cur].RSSIdBm)),
		mut.Render(hint),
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
