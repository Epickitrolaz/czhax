package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/config"
	"github.com/czhax/czhax/internal/subghz"
	"github.com/czhax/czhax/internal/subghz/rolling"
)

type subProbeDoneMsg struct {
	cc  subghz.CC1101Info
	err error
}

type subReadUpdateMsg struct {
	seq int
	u   subReadUpdate
}

type subListenDoneMsg struct {
	seq int
	err error
}

type subPlayDoneMsg struct {
	res subghz.CC1101TXResult
	err error
}

type subSaveDoneMsg struct {
	path string
	err  error
}

type subSpecUpdateMsg struct {
	seq int
	u   subSpecUpdate
}

type subSpecDoneMsg struct {
	seq int
	err error
}

type subJamUpdateMsg struct {
	seq int
	u   subJamUpdate
}

type subJamDoneMsg struct {
	seq int
	err error
}

func probeSubCmd(bus subghz.Bus) tea.Cmd {
	return func() tea.Msg {
		cc, err := subghz.ProbeCC1101Radio(bus)
		return subProbeDoneMsg{cc: cc, err: err}
	}
}

func runSubListenCmd(ctx context.Context, seq int, bus subghz.Bus, preset subghz.SubFreqPreset, ch chan subReadUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		if err := subghz.OpenBusRetry(bus, 15, 100*time.Millisecond); err != nil {
			return subListenDoneMsg{seq: seq, err: err}
		}
		defer func() {
			subghz.StopCC1101(bus)
			_ = bus.Close()
		}()
		cfg := subghz.DefaultCC1101Config()
		cfg.FreqMHz = preset.MHz
		cfg.Mod = preset.Mod
		if err := subghz.StartCC1101AsyncRX(bus, cfg); err != nil {
			return subListenDoneMsg{seq: seq, err: err}
		}
		g, err := subghz.OpenGDO0()
		if err != nil {
			return subListenDoneMsg{seq: seq, err: err}
		}
		defer g.Close()

		noise, _, marc, noiseErr := subghz.SampleCC1101RSSI(bus, 5)
		if noiseErr == nil && marc != 0x0D {
			noise = -120
		}
		first := true
		for {
			select {
			case <-ctx.Done():
				return subListenDoneMsg{seq: seq, err: nil}
			default:
			}
			raw := g.CaptureRaw(180*time.Millisecond, 60, 6000)
			if err := subghz.RecoverCC1101AsyncRX(bus, cfg); err != nil {
				return subListenDoneMsg{seq: seq, err: err}
			}
			rssi, _, _, err := subghz.SampleCC1101RSSI(bus, 3)
			u := subReadUpdate{rssi: rssi, raw: raw, pulses: len(raw), err: err}
			if first {
				u.noiseFloor = noise
				first = false
			}
			select {
			case ch <- u:
			default:
			}
			if err != nil {
				return subListenDoneMsg{seq: seq, err: err}
			}
		}
	}
}

func waitSubReadCmd(seq int, ch <-chan subReadUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return subReadUpdateMsg{seq: seq, u: u}
	}
}

const (
	subMinCapturePulses = 12
	subMinCaptureUS     = 1500
)

func playSubRawCmd(bus subghz.Bus, preset subghz.SubFreqPreset, raw []int32, powerIdx int) tea.Cmd {
	return func() tea.Msg {
		cfg := subghz.DefaultCC1101Config()
		cfg.FreqMHz = preset.MHz
		cfg.Mod = preset.Mod
		cfg.PowerIdx = powerIdx
		res, err := subghz.SendCC1101Raw(bus, cfg, raw)
		return subPlayDoneMsg{res: res, err: err}
	}
}

func runSubSpecCmd(ctx context.Context, seq int, bus subghz.Bus, preset subghz.CC1101SweepPreset, mod subghz.CC1101Modulation, ch chan subSpecUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		time.Sleep(150 * time.Millisecond)
		err := subghz.RunCC1101Sweep(ctx, bus, preset, mod, 16, func(pts []subghz.CC1101SweepPoint, cycle int) {
			select {
			case ch <- subSpecUpdate{pts: pts, cycle: cycle}:
			default:
			}
		})
		return subSpecDoneMsg{seq: seq, err: err}
	}
}

func waitSubSpecCmd(seq int, ch <-chan subSpecUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return subSpecUpdateMsg{seq: seq, u: u}
	}
}

func runSubJamCmd(ctx context.Context, seq int, bus subghz.Bus, mod subghz.CC1101Modulation, powerIdx int, mode subghz.SubJamMode, rng subghz.SubJamRange, hopMS int, ch chan subJamUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		err := subghz.RunCC1101Jam(ctx, bus, mod, powerIdx, mode, rng.StartMHz, rng.EndMHz, rng.StepMHz, hopMS, func(cycles int64, curMHz float64) {
			select {
			case ch <- subJamUpdate{cycles: cycles, curMHz: curMHz}:
			default:
			}
		})
		return subJamDoneMsg{seq: seq, err: err}
	}
}

func waitSubJamCmd(seq int, ch <-chan subJamUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return subJamUpdateMsg{seq: seq, u: u}
	}
}

func (m AppModel) handleSubMsg(msg tea.Msg) (AppModel, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case subProbeDoneMsg:
		m.SubGHz.Probing = false
		if msg.err != nil {
			m.SubGHz.ProbeErr = msg.err.Error()
			m.SubGHz.ProbeOK = msg.cc.Present
			return m, m.setStatus("Sub-GHz probe failed"), true
		}
		m.SubGHz.ProbeErr = ""
		m.SubGHz.ProbeOK = msg.cc.Present
		if m.SubGHz.ProbeOK {
			if m.ActiveView == ViewSubGHz && SubGHzTab(m.ActiveTabs[ViewSubGHz]) == SubTabSaved {
				m.SubGHz.RefreshFiles()
			}
			if m.ActiveView == ViewSubGHz && SubGHzTab(m.ActiveTabs[ViewSubGHz]) == SubTabSpec && !m.SubGHz.SpecActive {
				next, cmd := m.startSubSpec()
				return next, cmd, true
			}
			return m, m.setStatus("CC1101 ready"), true
		}
		return m, m.setStatus("No CC1101 detected"), true

	case subListenDoneMsg:
		if msg.seq != m.SubGHz.ListSeq && msg.seq != m.SubGHz.RecSeq {
			return m, nil, true
		}
		if msg.seq == m.SubGHz.ListSeq {
			m.SubGHz.Listening = false
			m.SubGHz.ListenCxl = nil
		}
		if msg.seq == m.SubGHz.RecSeq {
			m.SubGHz.Recording = false
			m.SubGHz.RecCancel = nil
			if len(m.SubGHz.RecRaw) > 0 {
				m.SubGHz.LastSaved = ""
				m.SubGHz.LastAnalysis = subghz.AnalyzeRaw(m.SubGHz.RecRaw, m.SubGHz.FreqMHz(), m.SubGHz.Mod)
				p := m.SubGHz.currentPreset()
				raw := append([]int32(nil), m.SubGHz.RecRaw...)
				m.Save.BeginSubGHz(m.SubGHz.Dir, uint32(p.MHz*1_000_000), p.Preset, raw)
				return m, m.setStatus("Name the capture"), true
			}
		}
		if msg.err != nil {
			m.SubGHz.Status = msg.err.Error()
			m.SubGHz.StatusErr = true
			return m, m.setStatus("Sub-GHz stopped"), true
		}
		return m, nil, true

	case subReadUpdateMsg:
		if msg.seq == m.SubGHz.ListSeq && m.SubGHz.Listening {
			if msg.u.err != nil {
				m.SubGHz.Status = msg.u.err.Error()
				m.SubGHz.StatusErr = true
				return m, waitSubReadCmd(msg.seq, m.SubGHz.ListenCh), true
			}
			m.SubGHz.ProbeErr = ""
			m.SubGHz.ProbeOK = true
			m.SubGHz.RSSI = msg.u.rssi
			if msg.u.noiseFloor < 0 {
				m.SubGHz.NoiseFloorDBm = msg.u.noiseFloor
			}
			if msg.u.rssi > m.SubGHz.PeakRSSI || m.SubGHz.PeakRSSI == 0 {
				m.SubGHz.PeakRSSI = msg.u.rssi
			}
			m.SubGHz.EdgeCount += msg.u.pulses
			if msg.u.rssi >= m.SubGHz.CaptureThresholdDBm() &&
				len(msg.u.raw) >= subMinCapturePulses &&
				subghz.RawDurationUS(msg.u.raw) >= subMinCaptureUS {
				m.SubGHz.LastRaw = append([]int32(nil), msg.u.raw...)
				m.SubGHz.LastFreq = m.SubGHz.FreqMHz()
				m.SubGHz.LastPreset = m.SubGHz.currentPreset().Preset
				m.SubGHz.LastAnalysis = subghz.AnalyzeRaw(m.SubGHz.LastRaw, m.SubGHz.LastFreq, m.SubGHz.Mod)
				m.SubGHz.HasSignal = true
				m.SubGHz.Status = "Signal captured"
				if m.SubGHz.LastAnalysis.IsRolling {
					m.SubGHz.Status = "Detected: " + m.SubGHz.LastAnalysis.Algorithm
				}
				m.SubGHz.StatusErr = false
				if m.SubGHz.ListenCxl != nil {
					m.SubGHz.ListenCxl()
				}
				m.SubGHz.Listening = false
				return m, m.setStatus(m.SubGHz.Status), true
			}
			return m, waitSubReadCmd(msg.seq, m.SubGHz.ListenCh), true
		}
		if msg.seq == m.SubGHz.RecSeq && m.SubGHz.Recording {
			if msg.u.err != nil {
				m.SubGHz.Status = msg.u.err.Error()
				m.SubGHz.StatusErr = true
				return m, waitSubReadCmd(msg.seq, m.SubGHz.RecCh), true
			}
			m.SubGHz.RSSI = msg.u.rssi
			if msg.u.noiseFloor < 0 {
				m.SubGHz.NoiseFloorDBm = msg.u.noiseFloor
			}
			if msg.u.rssi >= m.SubGHz.CaptureThresholdDBm()-10 &&
				len(msg.u.raw) >= subMinCapturePulses &&
				subghz.RawDurationUS(msg.u.raw) >= subMinCaptureUS {
				m.SubGHz.RecRaw = append(m.SubGHz.RecRaw, msg.u.raw...)
				if len(m.SubGHz.RecRaw) > 60000 {
					m.SubGHz.RecRaw = m.SubGHz.RecRaw[:60000]
				}
				m.SubGHz.LastAnalysis = subghz.AnalyzeRaw(m.SubGHz.RecRaw, m.SubGHz.FreqMHz(), m.SubGHz.Mod)
			}
			return m, waitSubReadCmd(msg.seq, m.SubGHz.RecCh), true
		}
		return m, nil, true

	case subPlayDoneMsg:
		m.SubGHz.TXBusy = false
		m.SubGHz.TXConfirm = false
		m.SubGHz.Playing = false
		if msg.err != nil {
			m.SubGHz.TXErr = msg.err.Error()
			m.SubGHz.TXDone = ""
			return m, m.setStatus("Sub-GHz replay failed"), true
		}
		m.SubGHz.TXErr = ""
		m.SubGHz.ProbeErr = ""
		m.SubGHz.ProbeOK = true
		m.SubGHz.TXDone = "Replayed at " + msg.res.Power
		m.SubGHz.PlayMsg = "Sent at " + msg.res.Power
		return m, m.setStatus("Replayed at " + msg.res.Power), true

	case subSpecUpdateMsg:
		if msg.seq != m.SubGHz.SpecSeq || !m.SubGHz.SpecActive {
			return m, nil, true
		}
		m.SubGHz.SpecPts = msg.u.pts
		m.SubGHz.SpecCycle = msg.u.cycle
		m.SubGHz.pushSpecWaterfallRow(msg.u.pts)
		if len(msg.u.pts) > 0 {
			switch {
			case m.SubGHz.SpecPendingFocusMHz > 0:
				m.SubGHz.syncSpecCursorToMHz(m.SubGHz.SpecPendingFocusMHz)
				m.SubGHz.SpecPendingFocusMHz = 0
			case m.SubGHz.SpecCursorMHz > 0:
				m.SubGHz.syncSpecCursorToMHz(m.SubGHz.SpecCursorMHz)
			default:
				m.SubGHz.SpecCursor = len(msg.u.pts) / 2
				m.SubGHz.SpecCursorMHz = msg.u.pts[m.SubGHz.SpecCursor].FreqMHz
			}
		} else {
			m.SubGHz.SpecCursor = 0
		}
		return m, waitSubSpecCmd(msg.seq, m.SubGHz.SpecCh), true

	case subSpecDoneMsg:
		if msg.seq != m.SubGHz.SpecSeq {
			return m, nil, true
		}
		m.SubGHz.SpecActive = false
		m.SubGHz.SpecCancel = nil
		m.SubGHz.SpecCh = nil
		if msg.err != nil {
			m.SubGHz.SpecErr = msg.err.Error()
			return m, m.setStatus("Sub-GHz sweep failed"), true
		}
		m.SubGHz.SpecErr = ""
		return m, nil, true

	case subJamUpdateMsg:
		if msg.seq != m.SubGHz.JamSeq || !m.SubGHz.JamActive {
			return m, nil, true
		}
		m.SubGHz.JamCycles = msg.u.cycles
		m.SubGHz.JamCurMHz = msg.u.curMHz
		return m, waitSubJamCmd(msg.seq, m.SubGHz.JamCh), true

	case subJamDoneMsg:
		if msg.seq != m.SubGHz.JamSeq {
			return m, nil, true
		}
		m.SubGHz.JamActive = false
		m.SubGHz.JamCxl = nil
		m.SubGHz.JamCh = nil
		if msg.err != nil {
			m.SubGHz.JamErr = msg.err.Error()
			return m, m.setStatus("Sub-GHz jam failed"), true
		}
		return m, m.setStatus("Sub-GHz jammer stopped"), true

	case subSaveDoneMsg:
		if msg.err != nil {
			m.SubGHz.Status = msg.err.Error()
			m.SubGHz.StatusErr = true
			return m, m.setStatus("Save failed"), true
		}
		m.SubGHz.LastSaved = msg.path
		m.SubGHz.Status = "Saved " + msg.path
		m.SubGHz.StatusErr = false
		m.SubGHz.RefreshFiles()
		return m, m.setStatus("Saved .sub"), true
	}
	return m, nil, false
}

func (m AppModel) handleSubGHzTextKey(k string, msg tea.KeyMsg) (AppModel, tea.Cmd) {
	v := &m.SubGHz
	switch k {
	case "esc":
		v.EditingFreq = false
		v.FreqInputErr = ""
		return m, nil
	case "backspace", "ctrl+h":
		if len(v.FreqInput) > 0 {
			_, sz := utf8.DecodeLastRuneInString(v.FreqInput)
			v.FreqInput = v.FreqInput[:len(v.FreqInput)-sz]
			v.FreqInputErr = ""
		}
		return m, nil
	case "enter":
		val, err := strconv.ParseFloat(strings.TrimSpace(v.FreqInput), 64)
		if err != nil {
			v.FreqInputErr = "Enter frequency in MHz (e.g. 433.92)"
			return m, nil
		}
		if val < v.Frontend.MinMHz || val > v.Frontend.MaxMHz {
			v.FreqInputErr = fmt.Sprintf("Must be %.2f-%.2f MHz (%s)", v.Frontend.MinMHz, v.Frontend.MaxMHz, v.Frontend.SKU)
			return m, nil
		}
		if v.EditFreqFor == SubTabJam {
			v.JamFreqMHz = val
			v.JamRangeIdx = 0 // Spot
		} else {
			v.TargetMHz = val
			v.FreqIdx = subghz.NearestFreqPresetIndex(v.FreqPresets(), val)
		}
		v.EditingFreq = false
		v.FreqInputErr = ""
		return m, m.setStatus(fmt.Sprintf("Freq %.2f MHz", val))
	}
	if len(msg.Runes) > 0 {
		for _, r := range msg.Runes {
			if (r >= '0' && r <= '9') || r == '.' {
				if len(v.FreqInput) < 12 {
					v.FreqInput += string(r)
				}
			}
		}
		v.FreqInputErr = ""
	}
	return m, nil
}

func (m AppModel) startSubListen() (AppModel, tea.Cmd) {
	if m.SubGHz.AnyActive() || m.SubGHz.Probing {
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan subReadUpdate, 4)
	m.SubGHz.ListSeq++
	m.SubGHz.Listening = true
	m.SubGHz.ListenCxl = cancel
	m.SubGHz.ListenCh = ch
	m.SubGHz.PeakRSSI = 0
	m.SubGHz.EdgeCount = 0
	m.SubGHz.NoiseFloorDBm = 0
	m.SubGHz.HasSignal = false
	m.SubGHz.LastAnalysis = subghz.SignalAnalysis{}
	m.SubGHz.TXErr = ""
	m.SubGHz.TXDone = ""
	m.SubGHz.Status = ""
	m.SubGHz.StatusErr = false
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("Listening %.2f MHz", m.SubGHz.FreqMHz())),
		runSubListenCmd(ctx, m.SubGHz.ListSeq, m.SubGHz.newBus(), m.SubGHz.currentPreset(), ch),
		waitSubReadCmd(m.SubGHz.ListSeq, ch),
	)
}

func (m AppModel) startSubRawRecord() (AppModel, tea.Cmd) {
	if m.SubGHz.AnyActive() || m.SubGHz.Probing {
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan subReadUpdate, 4)
	m.SubGHz.RecSeq++
	m.SubGHz.Recording = true
	m.SubGHz.RecCancel = cancel
	m.SubGHz.RecCh = ch
	m.SubGHz.RecRaw = nil
	m.SubGHz.NoiseFloorDBm = 0
	m.SubGHz.RecStart = time.Now()
	m.SubGHz.LastAnalysis = subghz.SignalAnalysis{}
	m.SubGHz.RSSI = 0
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("Raw capture %.2f MHz...", m.SubGHz.FreqMHz())),
		runSubListenCmd(ctx, m.SubGHz.RecSeq, m.SubGHz.newBus(), m.SubGHz.currentPreset(), ch),
		waitSubReadCmd(m.SubGHz.RecSeq, ch),
	)
}

func (m AppModel) startSubJam() (AppModel, tea.Cmd) {
	if m.SubGHz.AnyActive() || m.SubGHz.Probing {
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan subJamUpdate, 8)
	m.SubGHz.JamSeq++
	m.SubGHz.JamActive = true
	m.SubGHz.JamCxl = cancel
	m.SubGHz.JamCh = ch
	m.SubGHz.JamCycles = 0
	m.SubGHz.JamErr = ""
	m.SubGHz.JamStart = time.Now()
	rng := m.SubGHz.currentJamRange()
	hopMS := m.SubGHz.JamHopMS()
	m.SubGHz.JamCurMHz = (rng.StartMHz + rng.EndMHz) / 2
	pwr := m.SubGHz.currentJamPower()
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("Jam %s %s %dms", subghz.SubJamModeName(m.SubGHz.JamMode), pwr.Label, hopMS)),
		runSubJamCmd(ctx, m.SubGHz.JamSeq, m.SubGHz.newBus(), m.SubGHz.Mod, m.SubGHz.JamPowerIdx, m.SubGHz.JamMode, rng, hopMS, ch),
		waitSubJamCmd(m.SubGHz.JamSeq, ch),
	)
}

func (m AppModel) handleSubGHzKey(k string) (tea.Model, tea.Cmd) {
	tab := SubGHzTab(m.ActiveTabs[ViewSubGHz])
	switch tab {
	case SubTabSpec:
		paneCols := func() int {
			w, mainW, _ := m.dimensions()
			if m.SubGHz.SpecFull {
				return max(8, w)
			}
			return max(8, mainW)
		}
		switch {
		case m.isLeft(k) || k == "a":
			m.SubGHz.MoveSpecCursorCols(-1, paneCols())
			return m, nil
		case m.isRight(k) || k == "d":
			m.SubGHz.MoveSpecCursorCols(1, paneCols())
			return m, nil
		case m.isUp(k) || k == "w":
			m.SubGHz.MoveSpecCursorCols(-5, paneCols())
			return m, nil
		case m.isDown(k) || k == "s":
			m.SubGHz.MoveSpecCursorCols(5, paneCols())
			return m, nil
		case k == "enter":
			freq := m.SubGHz.CaptureSelectedFreq()
			m.ActiveTabs[ViewSubGHz] = int(SubTabRead)
			return m, m.setStatus(fmt.Sprintf("Capture %.2f MHz", freq))
		case k == " ":
			if m.SubGHz.SpecActive {
				m.SubGHz.StopSpec()
				return m, m.setStatus("Sweep paused")
			}
			return m.startSubSpec()
		case k == "m":
			m.SubGHz.ToggleSpecView()
			modeName := "Bars"
			if m.SubGHz.SpecView == subSpecViewWaterfall {
				modeName = "Waterfall"
			}
			return m, tea.Batch(m.setStatus("View: "+modeName), m.resetMarquee())
		case k == "f":
			if m.SubGHz.SpecView != subSpecViewWaterfall {
				m.SubGHz.SpecView = subSpecViewWaterfall
				m.SubGHz.SpecFull = len(m.SubGHz.SpecPts) > 0 || m.SubGHz.SpecActive
			} else {
				m.SubGHz.ToggleSpecFullscreen()
			}
			return m, m.resetMarquee()
		case k == "z" || k == "+" || k == "=":
			if m.SubGHz.SetSpecZoom(1) {
				next, cmd := m.startSubSpec()
				return next, tea.Batch(cmd, m.setStatus("Zoom "+m.SubGHz.SpecZoomLabel()))
			}
			return m, m.setStatus("Zoom " + m.SubGHz.SpecZoomLabel())
		case k == "x" || k == "-" || k == "_":
			if m.SubGHz.SetSpecZoom(-1) {
				next, cmd := m.startSubSpec()
				return next, tea.Batch(cmd, m.setStatus("Zoom "+m.SubGHz.SpecZoomLabel()))
			}
			return m, m.setStatus("Zoom " + m.SubGHz.SpecZoomLabel())
		case k == "c":
			m.SubGHz.SpecContrast = (m.SubGHz.SpecContrast + 1) % 3
			return m, m.setStatus("Contrast " + radioContrastName(m.SubGHz.SpecContrast))
		case k == "b":
			wasActive := m.SubGHz.SpecActive
			m.SubGHz.StopSpec()
			cmd := m.cycleSubBand(1)
			if wasActive {
				next, scmd := m.startSubSpec()
				return next, tea.Batch(cmd, scmd)
			}
			return m, cmd
		case k == "p":
			m.SubGHz.StopSpec()
			m.SubGHz.SpecPreset = (m.SubGHz.SpecPreset + 1) % len(m.SubGHz.SpecPresets())
			m.SubGHz.SpecZoom = 0
			m.SubGHz.SpecFull = false
			m.SubGHz.SpecPts = nil
			m.SubGHz.SpecWaterfall = nil
			m.SubGHz.SpecCursor = 0
			m.SubGHz.SpecCursorMHz = 0
			m.SubGHz.SpecPendingFocusMHz = 0
			return m.startSubSpec()
		case k == "r":
			return m.startSubProbe()
		}

	case SubTabRead:
		if k == "esc" && !m.SubGHz.TXConfirm && !m.SubGHz.Listening && !m.SubGHz.Recording {
			if m.SubGHz.HasSignal || m.SubGHz.LastSaved != "" || m.SubGHz.TXDone != "" || m.SubGHz.TXErr != "" {
				m.SubGHz.HasSignal = false
				m.SubGHz.LastRaw = nil
				m.SubGHz.LastSaved = ""
				m.SubGHz.LastAnalysis = subghz.SignalAnalysis{}
				m.SubGHz.TXDone = ""
				m.SubGHz.TXErr = ""
				m.SubGHz.Status = ""
				m.SubGHz.StatusErr = false
				return m, m.setStatus("Capture cleared")
			}
		}
		if m.SubGHz.TXConfirm {
			if m.isLeft(k) || m.isRight(k) || k == "p" || k == "+" || k == "-" {
				delta := 1
				if m.isLeft(k) || k == "-" {
					delta = -1
				}
				m.SubGHz.cycleTXPower(delta)
				return m, nil
			}
			switch k {
			case "y", "enter", " ":
				m.SubGHz.TXBusy = true
				m.SubGHz.TXErr = ""
				m.SubGHz.TXDone = ""
				p := m.SubGHz.currentPreset()
				raw := append([]int32(nil), m.SubGHz.TXRaw...)
				m.SubGHz.TXConfirm = false
				return m, playSubRawCmd(m.SubGHz.newBus(), p, raw, m.SubGHz.TXPowerIdx)
			case "n", "esc":
				m.SubGHz.TXConfirm = false
			}
			return m, nil
		}
		if m.SubGHz.Listening {
			if k == "enter" || k == " " {
				m.SubGHz.StopAll()
				m.SubGHz.Status = "Stopped"
				return m, m.setStatus("Listener stopped")
			}
			return m, nil
		}
		if m.SubGHz.Recording {
			if k == "enter" || k == " " {
				m.SubGHz.StopAll()
				if len(m.SubGHz.RecRaw) == 0 {
					m.SubGHz.Status = "Nothing recorded"
					return m, m.setStatus("No pulses recorded")
				}
				m.SubGHz.LastAnalysis = subghz.AnalyzeRaw(m.SubGHz.RecRaw, m.SubGHz.FreqMHz(), m.SubGHz.Mod)
				p := m.SubGHz.currentPreset()
				raw := append([]int32(nil), m.SubGHz.RecRaw...)
				m.Save.BeginSubGHz(m.SubGHz.Dir, uint32(p.MHz*1_000_000), p.Preset, raw)
				return m, m.setStatus("Name the capture")
			}
			return m, nil
		}
		if m.SubGHz.HasSignal {
			switch {
			case m.isLeft(k) || m.isRight(k) || k == "p" || k == "+" || k == "-":
				delta := 1
				if m.isLeft(k) || k == "-" {
					delta = -1
				}
				m.SubGHz.cycleTXPower(delta)
			case k == "enter" || k == " ":
				m.SubGHz.TXRaw = append([]int32(nil), m.SubGHz.LastRaw...)
				m.SubGHz.TXConfirm = true
			case k == "s":
				freqs := m.SubGHz.FreqPresets()
				p := freqs[subghz.NearestFreqPresetIndex(freqs, m.SubGHz.LastFreq)]
				if m.SubGHz.LastPreset != "" {
					p.Preset = m.SubGHz.LastPreset
				}
				raw := append([]int32(nil), m.SubGHz.LastRaw...)
				m.Save.BeginSubGHz(m.SubGHz.Dir, uint32(m.SubGHz.LastFreq*1_000_000), p.Preset, raw)
				return m, m.setStatus("Name the capture")
			}
			return m, nil
		}

		// Idle Capture form (rows: 0=Action, 1=Mode, 2=Freq, 3=Mod, 4=Band, 5=Threshold)
		if m.SubGHz.ReadRawMode && m.SubGHz.LastSaved != "" && k == "enter" {
			return m.startSubRawRecord()
		}
		const readRows = 6
		switch {
		case m.isUp(k):
			m.SubGHz.LastSaved = ""
			m.SubGHz.ReadCursor = (m.SubGHz.ReadCursor - 1 + readRows) % readRows
		case m.isDown(k):
			m.SubGHz.LastSaved = ""
			m.SubGHz.ReadCursor = (m.SubGHz.ReadCursor + 1) % readRows
		case m.isLeft(k):
			return m, m.adjustSubRead(-1)
		case m.isRight(k):
			return m, m.adjustSubRead(1)
		case k == "m":
			m.SubGHz.ReadRawMode = !m.SubGHz.ReadRawMode
			m.SubGHz.LastSaved = ""
			label := "Classic"
			if m.SubGHz.ReadRawMode {
				label = "Raw"
			}
			return m, m.setStatus("Capture: " + label)
		case k == "b":
			return m, m.cycleSubBand(1)
		case k == " ":
			if m.SubGHz.ReadRawMode {
				return m.startSubRawRecord()
			}
			return m.startSubListen()
		case k == "enter":
			switch m.SubGHz.ReadCursor {
			case 0:
				if m.SubGHz.ReadRawMode {
					return m.startSubRawRecord()
				}
				return m.startSubListen()
			case 2: // Freq row: Enter opens manual MHz input
				m.SubGHz.BeginFreqEdit(SubTabRead, m.SubGHz.FreqMHz())
			default:
				return m, m.adjustSubRead(1)
			}
		case k == "r":
			return m.startSubProbe()
		}

	case SubTabSaved:
		if m.SubGHz.SavedDetail {
			if m.SubGHz.SavedIdx < len(m.SubGHz.Files) {
				f := m.SubGHz.Files[m.SubGHz.SavedIdx]
				if m.SubGHz.SavedTXConfirm {
					if m.isLeft(k) || m.isRight(k) || k == "p" || k == "+" || k == "-" {
						delta := 1
						if m.isLeft(k) || k == "-" {
							delta = -1
						}
						m.SubGHz.cycleTXPower(delta)
						return m, nil
					}
					switch k {
					case "y", "enter", " ":
						m.SubGHz.SavedTXConfirm = false
						mod := subghz.CCModOOK
						raw := f.Raw
						if info, ok := rolling.Lookup(f.Protocol); ok && info.Modulation == "2-FSK" {
							mod = subghz.CCMod2FSK
						}
						if m.SubGHz.SavedEmulate {
							raw = m.SubGHz.EmulateRaw
							if info, ok := rolling.Lookup(m.SubGHz.SavedFrame.Protocol); ok && info.Modulation == "2-FSK" {
								mod = subghz.CCMod2FSK
							}
						}
						m.SubGHz.SavedEmulate = false
						p := subghz.SubFreqPreset{MHz: f.FrequencyMHz(), Preset: f.Preset, Mod: mod}
						m.SubGHz.Playing = true
						m.SubGHz.PlayErr = ""
						m.SubGHz.PlayMsg = ""
						return m, playSubRawCmd(m.SubGHz.newBus(), p, raw, m.SubGHz.TXPowerIdx)
					case "n", "esc":
						m.SubGHz.SavedTXConfirm = false
						m.SubGHz.SavedEmulate = false
					}
					return m, nil
				}
				if m.SubGHz.SavedDecode {
					switch k {
					case "d", "esc":
						m.SubGHz.SavedDecode = false
						m.SubGHz.PlayErr = ""
					case "e":
						fr, ok := m.SubGHz.SavedFrame, m.SubGHz.SavedHasFrame
						if !ok {
							fr, ok = subghz.RollingFrame(f)
						}
						if !ok {
							m.SubGHz.PlayErr = "no rolling frame decoded"
							return m, nil
						}
						raw, mode, err := subghz.Emulate(fr, true)
						if err != nil {
							m.SubGHz.PlayErr = err.Error()
							return m, nil
						}
						m.SubGHz.EmulateRaw = raw
						m.SubGHz.EmulateMode = mode.String()
						m.SubGHz.SavedEmulate = true
						m.SubGHz.SavedTXConfirm = true
						m.SubGHz.PlayErr = ""
					}
					return m, nil
				}
				// `d` is the decode shortcut; in WASD mode it is also "right",
				// so keep decode and use p/arrows for power here.
				if m.isLeft(k) || (m.isRight(k) && k != "d") || k == "p" || k == "+" || k == "-" {
					delta := 1
					if m.isLeft(k) || k == "-" {
						delta = -1
					}
					m.SubGHz.cycleTXPower(delta)
					return m, nil
				}
				switch k {
				case "d":
					m.SubGHz.SavedFrame, m.SubGHz.SavedHasFrame = subghz.RollingFrame(f)
					m.SubGHz.SavedDecode = true
					return m, nil
				case "b":
					return m, m.cycleSubBand(1)
				case "enter", " ":
					if !f.IsRaw() {
						m.SubGHz.SavedFrame, m.SubGHz.SavedHasFrame = subghz.RollingFrame(f)
						m.SubGHz.SavedDecode = true
						return m, nil
					}
					if f.FrequencyMHz() < m.SubGHz.Frontend.MinMHz || f.FrequencyMHz() > m.SubGHz.Frontend.MaxMHz {
						m.SubGHz.PlayErr = fmt.Sprintf("outside the %s (%s) band", m.SubGHz.Frontend.SKU, m.SubGHz.Frontend.Name)
						return m, nil
					}
					m.SubGHz.SavedTXConfirm = true
					m.SubGHz.PlayErr = ""
					m.SubGHz.PlayMsg = ""
					return m, nil
				case "x":
					if err := subghz.DeleteSubFile(f.Path); err != nil {
						m.SubGHz.PlayErr = err.Error()
					} else {
						m.SubGHz.SavedDetail = false
						m.SubGHz.RefreshFiles()
						m.SubGHz.PlayMsg = "Deleted"
					}
				}
			}
			return m, nil
		}
		switch {
		case m.isUp(k):
			if m.SubGHz.SavedIdx > 0 {
				m.SubGHz.SavedIdx--
			}
		case m.isDown(k):
			if m.SubGHz.SavedIdx < len(m.SubGHz.Files)-1 {
				m.SubGHz.SavedIdx++
			}
		case k == "b":
			return m, m.cycleSubBand(1)
		case k == "enter" || k == " ":
			if len(m.SubGHz.Files) > 0 {
				m.SubGHz.SavedDetail = true
				m.SubGHz.SavedDecode = false
				m.SubGHz.PlayErr = ""
				m.SubGHz.PlayMsg = ""
			}
		case k == "r":
			m.SubGHz.RefreshFiles()
			return m, nil
		}

	case SubTabJam:
		if m.SubGHz.JamConfirm {
			switch k {
			case "y", "enter", " ":
				m.SubGHz.JamConfirm = false
				return m.startSubJam()
			case "n", "esc":
				m.SubGHz.JamConfirm = false
			}
			return m, nil
		}
		if m.SubGHz.JamActive {
			if k == "esc" {
				m.SubGHz.StopJam()
				return m, m.setStatus("Sub-GHz jammer stopped")
			}
			return m, nil
		}
		const jamRows = 8 // 0=Mode, 1=Range, 2=Freq, 3=Hop, 4=Power, 5=Mod, 6=Band, 7=Action
		switch {
		case m.isUp(k):
			m.SubGHz.JamCursor = (m.SubGHz.JamCursor - 1 + jamRows) % jamRows
		case m.isDown(k):
			m.SubGHz.JamCursor = (m.SubGHz.JamCursor + 1) % jamRows
		case m.isLeft(k):
			return m, m.adjustSubJam(-1)
		case m.isRight(k):
			return m, m.adjustSubJam(1)
		case k == "m":
			m.SubGHz.JamMode = subghz.SubJamMode((int(m.SubGHz.JamMode) + 1) % int(subghz.SubJamCount))
		case k == "p":
			rs := m.SubGHz.jamRanges()
			m.SubGHz.JamRangeIdx = (m.SubGHz.JamRangeIdx + 1) % len(rs)
		case k == "b":
			return m, m.cycleSubBand(1)
		case k == " ":
			m.SubGHz.JamConfirm = true
		case k == "enter":
			switch m.SubGHz.JamCursor {
			case 7:
				m.SubGHz.JamConfirm = true
			case 2: // Freq row: Enter opens manual MHz input
				m.SubGHz.BeginFreqEdit(SubTabJam, m.SubGHz.EffectiveJamFreqMHz())
			default:
				return m, m.adjustSubJam(1)
			}
		case k == "r":
			return m.startSubProbe()
		}
	}
	return m, nil
}

func (m *AppModel) cycleSubBand(delta int) tea.Cmd {
	f := subghz.SubGHzFrontendByIndex((m.SubGHz.frontendIndex() + delta + len(subghz.SubGHzFrontends)) % len(subghz.SubGHzFrontends))
	m.SubGHz.StopSpec()
	m.SubGHz.SetFrontend(f)
	m.Cfg.SubGHzBand = f.SKU
	_ = config.Save(m.ConfigPath, m.Cfg)
	return m.setStatus("Band " + f.SKU + " (" + f.Name + ")")
}

func (m *AppModel) stepCaptureFreq(delta int) {
	m.SubGHz.TargetMHz = 0
	presets := m.SubGHz.FreqPresets()
	if len(presets) > 0 {
		m.SubGHz.FreqIdx = (m.SubGHz.FreqIdx + delta + len(presets)) % len(presets)
	}
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (m *AppModel) adjustSubRead(delta int) tea.Cmd {
	switch m.SubGHz.ReadCursor {
	case 1: // Mode
		m.SubGHz.ReadRawMode = !m.SubGHz.ReadRawMode
	case 2: // Freq
		m.stepCaptureFreq(delta)
	case 3: // Mod
		m.SubGHz.Mod = subghz.CC1101Modulation((int(m.SubGHz.Mod) + delta + 3) % 3)
	case 4: // Band
		return m.cycleSubBand(delta)
	case 5: // Capture threshold (noise gate)
		m.SubGHz.ReadThresholdDBm = clampFloat(m.SubGHz.ReadThresholdDBm+float64(delta)*5, -120, -30)
	}
	return nil
}

func (m *AppModel) adjustSubJam(delta int) tea.Cmd {
	switch m.SubGHz.JamCursor {
	case 0: // Mode
		n := int(subghz.SubJamCount)
		m.SubGHz.JamMode = subghz.SubJamMode((int(m.SubGHz.JamMode) + delta + n) % n)
	case 1: // Range
		rs := m.SubGHz.jamRanges()
		m.SubGHz.JamRangeIdx = (m.SubGHz.JamRangeIdx + delta + len(rs)) % len(rs)
	case 2: // Manual Freq (steps in 0.10 MHz increments & switches Range -> Spot)
		cur := m.SubGHz.EffectiveJamFreqMHz() + float64(delta)*0.10
		if cur < m.SubGHz.Frontend.MinMHz {
			cur = m.SubGHz.Frontend.MinMHz
		}
		if cur > m.SubGHz.Frontend.MaxMHz {
			cur = m.SubGHz.Frontend.MaxMHz
		}
		m.SubGHz.JamFreqMHz = float64(int(cur*100+0.5)) / 100.0
		m.SubGHz.JamRangeIdx = 0
	case 3: // Hop interval
		n := len(subghz.SubJamHopOptions)
		m.SubGHz.JamHopIdx = clampInt(m.SubGHz.JamHopIdx+delta, 0, n-1)
	case 4: // Power (default index 0 = -30 dBm)
		n := len(subghz.CC1101PowerPresets)
		m.SubGHz.JamPowerIdx = clampInt(m.SubGHz.JamPowerIdx+delta, 0, n-1)
	case 5: // Mod
		m.SubGHz.Mod = subghz.CC1101Modulation((int(m.SubGHz.Mod) + delta + 3) % 3)
	case 6: // Band
		return m.cycleSubBand(delta)
	}
	return nil
}

func (v SubGHzView) frontendIndex() int {
	for i, f := range subghz.SubGHzFrontends {
		if f.SKU == v.Frontend.SKU {
			return i
		}
	}
	return 0
}

func (m AppModel) startSubSpec() (AppModel, tea.Cmd) {
	if m.SubGHz.Probing || m.SubGHz.Listening || m.SubGHz.Recording || m.SubGHz.Playing || m.SubGHz.TXBusy || m.SubGHz.JamActive {
		return m, nil
	}
	m.SubGHz.StopSpec()
	p := m.SubGHz.EffectiveSpecPreset()
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan subSpecUpdate, 4)
	m.SubGHz.SpecCancel = cancel
	m.SubGHz.SpecCh = ch
	m.SubGHz.SpecActive = true
	m.SubGHz.SpecErr = ""
	m.SubGHz.SpecPts = nil
	m.SubGHz.SpecCycle = 0
	if m.SubGHz.SpecCursorMHz < p.StartMHz || m.SubGHz.SpecCursorMHz > p.EndMHz {
		m.SubGHz.SpecCursorMHz = (p.StartMHz + p.EndMHz) / 2
	}
	seq := m.SubGHz.SpecSeq
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("Auto-sweeping %.1f-%.1f MHz (%s)...", p.StartMHz, p.EndMHz, m.SubGHz.SpecZoomLabel())),
		runSubSpecCmd(ctx, seq, m.SubGHz.newBus(), p, m.SubGHz.Mod, ch),
		waitSubSpecCmd(seq, ch),
	)
}

func (m AppModel) startSubProbe() (AppModel, tea.Cmd) {
	if m.SubGHz.AnyActive() || m.SubGHz.Probing {
		return m, nil
	}
	m.SubGHz.Probing = true
	m.SubGHz.ProbeErr = ""
	return m, tea.Batch(m.setStatus("Probing CC1101..."), probeSubCmd(m.SubGHz.newBus()))
}

func (m AppModel) subHints() []Hint {
	if m.SubGHz.EditingFreq {
		return []Hint{{Key: "Ent", Desc: "set"}, {Key: "Esc", Desc: "cancel"}}
	}
	tab := SubGHzTab(m.ActiveTabs[ViewSubGHz])
	if m.SubGHz.TXConfirm || m.SubGHz.SavedTXConfirm {
		return []Hint{{Key: "y/Ent", Desc: "replay"}, {Key: "←→", Desc: "power"}, {Key: "n/Esc", Desc: "cancel"}}
	}
	if m.SubGHz.JamConfirm {
		return []Hint{{Key: "y/Ent", Desc: "jam"}, {Key: "n/Esc", Desc: "cancel"}}
	}
	switch tab {
	case SubTabSpec:
		if m.SubGHz.SpecFull && m.SubGHz.SpecView == subSpecViewWaterfall {
			return []Hint{{Key: "Ent", Desc: "cap"}, {Key: "←→", Desc: "cur"}, {Key: "z/x", Desc: "zoom"}, {Key: "f", Desc: "pane"}}
		}
		if m.SubGHz.SpecActive {
			return []Hint{{Key: "Ent", Desc: "cap"}, {Key: "Space", Desc: "pause"}, {Key: "m", Desc: "wfall"}, {Key: "b", Desc: "band"}, {Key: "←→", Desc: "cur"}}
		}
		return []Hint{{Key: "Ent", Desc: "cap"}, {Key: "Space", Desc: "sweep"}, {Key: "m", Desc: "wfall"}, {Key: "b", Desc: "band"}, {Key: "←→", Desc: "cur"}}
	case SubTabRead:
		if m.SubGHz.Recording {
			return []Hint{{Key: "Ent", Desc: "stop+save"}, {Key: "Esc", Desc: "cancel"}}
		}
		if m.SubGHz.Listening {
			return []Hint{{Key: "Ent", Desc: "stop"}, {Key: "Esc", Desc: "cancel"}}
		}
		if m.SubGHz.HasSignal {
			return []Hint{{Key: "Ent", Desc: "play"}, {Key: "s", Desc: "save"}, {Key: "p", Desc: "power"}, {Key: "Esc", Desc: "clear"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "set"}, {Key: "Ent", Desc: "go"}, {Key: "m", Desc: "mode"}}
	case SubTabSaved:
		if m.SubGHz.SavedDetail {
			if m.SubGHz.SavedDecode {
				return []Hint{{Key: "e", Desc: "emulate"}, {Key: "p", Desc: "power"}, {Key: "Esc", Desc: "back"}}
			}
			return []Hint{{Key: "Ent", Desc: "play"}, {Key: "d", Desc: "decode"}, {Key: "p", Desc: "power"}, {Key: "x", Desc: "del"}, {Key: "Esc", Desc: "back"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "open"}, {Key: "b", Desc: "band"}, {Key: "r", Desc: "reload"}}
	case SubTabJam:
		if m.SubGHz.JamActive {
			return []Hint{{Key: "Esc", Desc: "stop"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "set"}, {Key: "m", Desc: "mode"}, {Key: "p", Desc: "rng"}, {Key: "Ent", Desc: "ok"}}
	default:
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "change"}, {Key: "Esc", Desc: "tabs"}}
	}
}
