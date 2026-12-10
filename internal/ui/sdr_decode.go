package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/sdr"
	"github.com/czhax/czhax/internal/theme"
)

// sdrDecField is a row in the Decoder tab setup form.
type sdrDecField int

const (
	sdrDecFieldMode sdrDecField = iota
	sdrDecFieldGain
	sdrDecFieldStart
)

const sdrDecMaxEvents = 80

func (v SDRView) decFields() []sdrDecField {
	return []sdrDecField{sdrDecFieldMode, sdrDecFieldGain, sdrDecFieldStart}
}

func (v SDRView) decGain() int {
	idx := clampIndex(v.DecGainIdx, len(sdr.GainOptions))
	return sdr.GainOptions[idx]
}

// MoveDecCursor moves the setup selection.
func (v *SDRView) MoveDecCursor(delta int) {
	v.DecCursor = (clampIndex(v.DecCursor, len(v.decFields())) + delta + len(v.decFields())) % len(v.decFields())
}

// AdjustDec changes the selected setup value.
func (v *SDRView) AdjustDec(delta int) {
	switch v.decFields()[clampIndex(v.DecCursor, len(v.decFields()))] {
	case sdrDecFieldMode:
		v.DecMode = sdr.CycleDecodeMode(v.DecMode, delta)
		v.DecEvents = nil
		v.DecDetail = false
		v.DecErr = ""
		if v.DecMode != sdr.DecodeADSB {
			v.DecMap = false
		}
	case sdrDecFieldGain:
		v.DecGainIdx = (clampIndex(v.DecGainIdx, len(sdr.GainOptions)) + delta + len(sdr.GainOptions)) % len(sdr.GainOptions)
	}
}

// StartDecode launches the selected demodulator/decoder pair.
func (v *SDRView) StartDecode() (context.Context, int, sdr.DecodeConfig, chan sdr.DecodeEvent) {
	ctx, cancel := context.WithCancel(context.Background())
	v.DecSeq++
	v.DecActive = true
	v.DecCancel = cancel
	v.DecCh = make(chan sdr.DecodeEvent, 64)
	v.DecStarted = time.Now()
	v.DecElapsed = 0
	v.DecCount = 0
	v.DecErr = ""
	v.DecStatus = ""
	v.DecDetail = false
	v.DecMenu = false
	v.DecCursorEv = 0
	cfg := sdr.DecodeConfig{
		Mode:        v.DecMode,
		DeviceIndex: v.EffectiveDevice(),
		GainDB:      v.decGain(),
		FreqHz:      sdr.DecodeFreqHz(v.DecMode),
	}
	return ctx, v.DecSeq, cfg, v.DecCh
}

// ApplyDecodeEvent upserts one decoded message. Repeated transmitters update
// their existing row instead of appending a duplicate.
func (v *SDRView) ApplyDecodeEvent(seq int, ev sdr.DecodeEvent) {
	if !v.DecActive || seq != v.DecSeq {
		return
	}
	v.DecCount++
	key := ev.Key()
	for i := range v.DecEvents {
		if v.DecEvents[i].Key() == key {
			v.DecEvents[i] = mergeDecodeEvent(v.DecEvents[i], ev)
			return
		}
	}
	v.DecEvents = append([]sdr.DecodeEvent{ev}, v.DecEvents...)
	if len(v.DecEvents) > sdrDecMaxEvents {
		v.DecEvents = v.DecEvents[:sdrDecMaxEvents]
	}
	if v.DecCursorEv >= len(v.DecEvents) {
		v.DecCursorEv = max(0, len(v.DecEvents)-1)
	}
}

func mergeDecodeEvent(old, ev sdr.DecodeEvent) sdr.DecodeEvent {
	out := ev
	if !out.HasPos && old.HasPos {
		out.Lat, out.Lon, out.HasPos = old.Lat, old.Lon, true
	}
	if out.AltFt == 0 {
		out.AltFt = old.AltFt
	}
	if out.SpeedKt == 0 {
		out.SpeedKt = old.SpeedKt
	}
	if out.TrackDeg == 0 {
		out.TrackDeg = old.TrackDeg
	}
	if out.VertRate == 0 {
		out.VertRate = old.VertRate
	}
	if out.Name == "" {
		out.Name = old.Name
	}
	if out.Callsign == "" {
		out.Callsign = old.Callsign
	}
	if out.Info == "" {
		out.Info = old.Info
	}
	return out
}

// FinishDecode handles decoder shutdown.
func (v *SDRView) FinishDecode(seq int, err error) {
	if seq != v.DecSeq {
		return
	}
	v.DecActive = false
	v.DecCancel = nil
	if err != nil && !isSdrCanceled(err) {
		v.DecErr = err.Error()
	}
}

// MoveDecEvent moves the results selection.
func (v *SDRView) MoveDecEvent(delta int) {
	n := len(v.DecEvents)
	if n == 0 {
		v.DecCursorEv = 0
		return
	}
	v.DecCursorEv = (clampIndex(v.DecCursorEv, n) + delta + n) % n
}

func (v SDRView) selectedDecEvent() (sdr.DecodeEvent, bool) {
	if v.DecCursorEv < 0 || v.DecCursorEv >= len(v.DecEvents) {
		return sdr.DecodeEvent{}, false
	}
	return v.DecEvents[v.DecCursorEv], true
}

func (v SDRView) renderDecode(w, h int, pal theme.Palette, focused bool) []string {
	if v.DecDetail {
		return v.renderDecodeDetail(w, h, pal)
	}
	if v.DecMenu {
		return v.renderDecodeSetup(w, h, pal, focused)
	}
	if v.DecMap && v.DecMode == sdr.DecodeADSB {
		return v.renderDecodeMap(w, h, pal)
	}
	if v.DecActive {
		return v.renderDecodeLive(w, h, pal, focused)
	}
	if len(v.DecEvents) > 0 {
		return v.renderDecodeResults(w, h, pal, focused)
	}
	return v.renderDecodeSetup(w, h, pal, focused)
}

// renderDecodeMap paints the embedded world land mask and every ADS-B
// position fix, with the selected aircraft marked in inverse video.
func (v SDRView) renderDecodeMap(w, h int, pal theme.Palette) []string {
	count := 0
	for _, ev := range v.DecEvents {
		if ev.HasPos {
			count++
		}
	}
	var badge string
	switch {
	case v.DecActive:
		badge = RenderBadge(BadgeRun, pal)
	case count > 0:
		badge = RenderInfoBadge(fmt.Sprintf("%d", count), pal)
	default:
		badge = RenderBadge(BadgeIdle, pal)
	}
	rows := []string{PaneHeaderMarquee("ADS-B map", badge, w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	info := v.decodeMapInfo(w, pal)
	if h == 2 {
		rows = append(rows, info)
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	mapH := h - 2
	markers := make(map[int]int, len(v.DecEvents))
	for i, ev := range v.DecEvents {
		if !ev.HasPos {
			continue
		}
		x, y := sdr.ProjectLatLon(ev.Lat, ev.Lon, w, mapH)
		markers[y*w+x] = i
	}
	if sel, ok := v.selectedDecEvent(); ok && sel.HasPos {
		x, y := sdr.ProjectLatLon(sel.Lat, sel.Lon, w, mapH)
		markers[y*w+x] = v.DecCursorEv
	}
	for y := 0; y < mapH; y++ {
		rows = append(rows, v.renderMapRow(y, w, mapH, markers, pal))
	}
	rows = append(rows, info)
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v SDRView) renderMapRow(y, w, mapH int, markers map[int]int, pal theme.Palette) string {
	const (
		runWater = iota
		runLand
		runAircraft
		runSelected
	)
	styleFor := func(class int) lipgloss.Style {
		switch class {
		case runLand:
			return styleMuted(pal)
		case runAircraft:
			return styleSuccessBold(pal)
		case runSelected:
			return styleSelected(pal)
		default:
			return styleText(pal)
		}
	}
	var b strings.Builder
	var run strings.Builder
	cur := -1
	flush := func() {
		if run.Len() == 0 {
			return
		}
		b.WriteString(styleFor(cur).Render(run.String()))
		run.Reset()
	}
	for x := 0; x < w; x++ {
		class := runWater
		ch := ' '
		if idx, ok := markers[y*w+x]; ok {
			ch = '▲'
			class = runAircraft
			if idx == v.DecCursorEv {
				ch = '▸'
				class = runSelected
			}
		} else {
			mx := x * sdr.WorldMaskWidth / max(1, w)
			my := y * sdr.WorldMaskHeight / max(1, mapH)
			if sdr.WorldLand(mx, my) {
				ch = '░'
				class = runLand
			}
		}
		if class != cur {
			flush()
			cur = class
		}
		run.WriteRune(ch)
	}
	flush()
	return b.String()
}

func (v SDRView) decodeMapInfo(w int, pal theme.Palette) string {
	muted := styleMuted(pal)
	danger := styleDangerBold(pal)
	labelW := 3
	if v.DecErr != "" {
		return PaneRowStyled("Sel", danger.Render(v.Marquee.Truncate(v.DecErr, max(6, w-labelW-2))), labelW, w, pal)
	}
	if ev, ok := v.selectedDecEvent(); ok {
		name := ev.Callsign
		if name == "" {
			name = ev.Source
		}
		if name == "" {
			name = ev.Title()
		}
		parts := []string{name}
		if ev.AltFt >= 18000 {
			parts = append(parts, fmt.Sprintf("FL%d", ev.AltFt/100))
		} else if ev.AltFt != 0 {
			parts = append(parts, sdr.FormatFeet(ev.AltFt))
		}
		if ev.SpeedKt > 0 {
			parts = append(parts, sdr.FormatKnots(ev.SpeedKt))
		}
		return PaneRowStyled("Sel", styleText(pal).Render(v.Marquee.Truncate(strings.Join(parts, " · "), max(6, w-labelW-2))), labelW, w, pal)
	}
	msg := "Waiting for ADS-B frames..."
	if !v.DecActive {
		msg = "No aircraft positions"
	}
	return PaneRowStyled("Sel", muted.Render(msg), labelW, w, pal)
}

func (v SDRView) renderDecodeSetup(w, h int, pal theme.Palette, focused bool) []string {
	muted := styleMuted(pal)
	txt := styleText(pal)
	warn := styleWarningBold(pal)

	header := v.dongleHeader("Decode", w, pal)
	rows := []string{header}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	labelW := 6
	sel := focused
	fields := v.decFields()
	cur := clampIndex(v.DecCursor, len(fields))
	for i, f := range fields {
		switch f {
		case sdrDecFieldMode:
			rows = append(rows, FormRow("Mode", v.DecMode.String(), labelW, i == cur, sel, v.ASCII, txt, w, pal))
		case sdrDecFieldGain:
			rows = append(rows, FormRow("Gain", sdr.FormatGain(v.decGain()), labelW, i == cur, sel, v.ASCII, txt, w, pal))
		case sdrDecFieldStart:
			rows = append(rows, MenuRow("Start", sdr.DecodeFreqLabel(v.DecMode), i == cur, sel, v.ASCII, warn, w, pal))
		}
	}
	if h-len(rows) > 0 {
		note := "Space/Ent: start · RTL-SDR required"
		if v.DecErr != "" {
			rows = append(rows, " "+styleDangerBold(pal).Render(v.Marquee.Truncate(v.DecErr, max(6, w-1))))
		} else if reason := v.decodeToolHint(); reason != "" {
			rows = append(rows, " "+warn.Render(v.Marquee.Truncate(reason, max(6, w-1))))
		} else {
			rows = append(rows, " "+muted.Render(v.Marquee.Truncate(note, max(6, w-1))))
		}
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v SDRView) decodeToolHint() string {
	bin := sdr.FindTool(sdr.DecodeTool(v.DecMode))
	if bin == "" {
		return sdr.DecodeTool(v.DecMode) + " not installed"
	}
	if len(v.Probe.Devices) == 0 && !v.Probing {
		return "No RTL-SDR dongle"
	}
	return ""
}

func (v SDRView) renderDecodeLive(w, h int, pal theme.Palette, focused bool) []string {
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	muted := styleMuted(pal)
	txt := styleText(pal)

	elapsed := v.DecElapsed
	if v.DecActive && !v.DecStarted.IsZero() {
		elapsed = time.Since(v.DecStarted)
	}
	badge := RenderBadge(BadgeRun, pal)
	header := PaneHeaderMarquee("Decode · "+v.DecMode.String(), badge, w, pal, v.Marquee)
	rows := []string{header}
	rows = append(rows, PaneRowStyled("Mode", txt.Render(v.DecMode.String())+" "+muted.Render(sdr.DecodeFreqLabel(v.DecMode)), 4, w, pal))
	seen := fmt.Sprintf("%d msgs · %ds", v.DecCount, int(elapsed.Seconds()))
	if v.DecStatus != "" && len(v.DecEvents) == 0 {
		seen += " · " + v.DecStatus
	}
	rows = append(rows, PaneRowStyled("Seen", ok.Render(seen), 4, w, pal))

	avail := max(0, h-len(rows))
	if v.DecErr != "" && avail > 0 {
		rows = append(rows, " "+styleDangerBold(pal).Render(v.Marquee.Truncate(v.DecErr, max(6, w-1))))
		avail--
	}
	if avail > 0 && len(v.DecEvents) == 0 {
		msg := "Waiting for " + v.DecMode.String() + " frames..."
		if v.DecStatus != "" {
			msg = v.DecStatus
		}
		rows = append(rows, " "+warn.Render(v.Marquee.Truncate(msg, max(6, w-1))))
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	start, end := ScrollWindow(len(v.DecEvents), clampIndex(v.DecCursorEv, len(v.DecEvents)), avail)
	for i := start; i < end; i++ {
		ev := v.DecEvents[i]
		rows = append(rows, MenuRow(ev.Title(), v.Marquee.Truncate(ev.Detail(), max(4, w-20)), i == v.DecCursorEv, focused, v.ASCII, muted, w, pal))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v SDRView) renderDecodeResults(w, h int, pal theme.Palette, focused bool) []string {
	ok := styleSuccessBold(pal)
	muted := styleMuted(pal)
	badge := ok.Render(fmt.Sprintf("%d", len(v.DecEvents)))
	header := PaneHeaderMarquee(v.DecMode.String()+" log", badge, w, pal, v.Marquee)
	rows := []string{header}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	if v.DecErr != "" && h >= 4 {
		rows = append(rows, " "+styleDangerBold(pal).Render(v.Marquee.Truncate(v.DecErr, max(6, w-1))))
	}
	avail := max(0, h-len(rows))
	start, end := ScrollWindow(len(v.DecEvents), clampIndex(v.DecCursorEv, len(v.DecEvents)), avail)
	for i := start; i < end; i++ {
		ev := v.DecEvents[i]
		rows = append(rows, MenuRow(ev.Title(), v.Marquee.Truncate(ev.Detail(), max(4, w-20)), i == v.DecCursorEv, focused, v.ASCII, muted, w, pal))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v SDRView) renderDecodeDetail(w, h int, pal theme.Palette) []string {
	ev, ok := v.selectedDecEvent()
	if !ok {
		return v.renderDecodeResults(w, h, pal, false)
	}
	muted := styleMuted(pal)
	header := PaneHeaderMarquee(DrillTitle(ev.Mode.String()+" · "+ev.Title(), v.ASCII), RenderInfoBadge("Esc", pal), w, pal, v.Marquee)
	rows := []string{header}
	labelW := 6
	rows = append(rows, PaneRow("Source", ev.Source, labelW, w, pal))
	if ev.Name != "" && ev.Name != ev.Source {
		rows = append(rows, PaneRow("Name", ev.Name, labelW, w, pal))
	}
	if ev.Callsign != "" && !strings.EqualFold(ev.Callsign, ev.Source) {
		rows = append(rows, PaneRow("Call", ev.Callsign, labelW, w, pal))
	}
	if ev.HasPos {
		rows = append(rows, PaneRow("Pos", sdr.FormatCoord(ev.Lat, ev.Lon), labelW, w, pal))
	}
	if ev.AltFt != 0 {
		rows = append(rows, PaneRow("Alt", sdr.FormatFeet(ev.AltFt), labelW, w, pal))
	}
	if ev.SpeedKt > 0 {
		rows = append(rows, PaneRow("Speed", sdr.FormatKnots(ev.SpeedKt), labelW, w, pal))
	}
	if ev.TrackDeg > 0 {
		rows = append(rows, PaneRow("Track", fmt.Sprintf("%.0f°", ev.TrackDeg), labelW, w, pal))
	}
	if ev.VertRate != 0 {
		rows = append(rows, PaneRow("V/rate", fmt.Sprintf("%d fpm", ev.VertRate), labelW, w, pal))
	}
	if ev.Info != "" {
		rows = append(rows, PaneRowStyled("Info", muted.Render(v.Marquee.Truncate(ev.Info, max(6, w-labelW-2))), labelW, w, pal))
	}
	if ev.Raw != "" && h > len(rows) {
		rows = append(rows, PaneRowStyled("Raw", muted.Render(v.Marquee.Truncate(ev.Raw, max(6, w-labelW-2))), labelW, w, pal))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (m AppModel) startSDRDecode() (tea.Model, tea.Cmd) {
	ctx, seq, cfg, ch := m.SDR.StartDecode()
	return m, tea.Batch(
		m.setStatus("Decoding "+cfg.Mode.String()),
		runSDRDecodeCmd(ctx, seq, cfg, ch),
		waitSDRDecodeEventCmd(seq, ch),
		sdrTickCmd(),
	)
}
