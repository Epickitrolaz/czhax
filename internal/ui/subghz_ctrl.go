package ui

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/config"
	"github.com/czhax/czhax/internal/subghz"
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
			rssi, _, err := subghz.ReadCC1101RSSI(bus)
			u := subReadUpdate{rssi: rssi, raw: raw, pulses: len(raw), err: err}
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

func playSubRawCmd(bus subghz.Bus, preset subghz.SubFreqPreset, raw []int32) tea.Cmd {
	return func() tea.Msg {
		cfg := subghz.DefaultCC1101Config()
		cfg.FreqMHz = preset.MHz
		cfg.Mod = preset.Mod
		cfg.PowerIdx = 0 // replay stays at the lowest preset (-30 dBm)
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

func runSubJamCmd(ctx context.Context, seq int, bus subghz.Bus, mod subghz.CC1101Modulation, powerIdx int, mode subghz.SubJamMode, rng subghz.SubJamRange, ch chan subJamUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		err := subghz.RunCC1101Jam(ctx, bus, mod, powerIdx, mode, rng.StartMHz, rng.EndMHz, rng.StepMHz, func(cycles int64, curMHz float64) {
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

func saveSubRawCmd(dir string, freqHz uint32, preset string, raw []int32) tea.Cmd {
	return func() tea.Msg {
		path := subghz.NewSubPath(dir, "sub")
		err := subghz.WriteSubFile(path, freqHz, preset, raw)
		return subSaveDoneMsg{path: path, err: err}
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
				return m, saveSubRawCmd(m.SubGHz.Dir, uint32(p.MHz*1_000_000), p.Preset, raw), true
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
			if msg.u.rssi > m.SubGHz.PeakRSSI || m.SubGHz.PeakRSSI == 0 {
				m.SubGHz.PeakRSSI = msg.u.rssi
			}
			m.SubGHz.EdgeCount += msg.u.pulses
			if msg.u.rssi >= subSignalRSSI && len(msg.u.raw) >= 4 {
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
			if msg.u.rssi >= subSignalRSSI-10 && len(msg.u.raw) > 0 {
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
		m.SubGHz.TXDone = fmt.Sprintf("Replayed %s at %s", msg.res.Power, subghz.CC1101PowerPresets[0].Label)
		m.SubGHz.PlayMsg = "Sent at lowest power"
		return m, m.setStatus("Replayed at -30 dBm"), true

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
	m.SubGHz.JamCurMHz = (rng.StartMHz + rng.EndMHz) / 2
	pwr := m.SubGHz.currentJamPower()
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("Jam %s %s", subghz.SubJamModeName(m.SubGHz.JamMode), pwr.Label)),
		runSubJamCmd(ctx, m.SubGHz.JamSeq, m.SubGHz.newBus(), m.SubGHz.Mod, m.SubGHz.JamPowerIdx, m.SubGHz.JamMode, rng, ch),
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
			next, cmd := m.startSubSpec()
			return next, cmd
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
			next, cmd := m.startSubSpec()
			return next, cmd
		case k == "r":
			return m.startSubProbe()
		}

	case SubTabRead:
		if m.SubGHz.ReadRawMode {
			switch {
			case k == "m" && !m.SubGHz.Recording:
				m.SubGHz.ReadRawMode = false
				return m, m.setStatus("Capture: Classic read")
			case m.isLeft(k) && !m.SubGHz.Recording:
				m.stepCaptureFreq(-1)
			case m.isRight(k) && !m.SubGHz.Recording:
				m.stepCaptureFreq(1)
			case k == "enter" || k == " ":
				if m.SubGHz.Recording {
					m.SubGHz.StopAll()
					if len(m.SubGHz.RecRaw) == 0 {
						m.SubGHz.Status = "Nothing recorded"
						return m, m.setStatus("No pulses recorded")
					}
					m.SubGHz.LastAnalysis = subghz.AnalyzeRaw(m.SubGHz.RecRaw, m.SubGHz.FreqMHz(), m.SubGHz.Mod)
					p := m.SubGHz.currentPreset()
					raw := append([]int32(nil), m.SubGHz.RecRaw...)
					return m, saveSubRawCmd(m.SubGHz.Dir, uint32(p.MHz*1_000_000), p.Preset, raw)
				}
				return m.startSubRawRecord()
			case k == "r":
				return m.startSubProbe()
			}
			return m, nil
		}

		if m.SubGHz.TXConfirm {
			switch k {
			case "y", "enter", " ":
				m.SubGHz.TXBusy = true
				m.SubGHz.TXErr = ""
				m.SubGHz.TXDone = ""
				p := m.SubGHz.currentPreset()
				raw := append([]int32(nil), m.SubGHz.TXRaw...)
				m.SubGHz.TXConfirm = false
				return m, playSubRawCmd(m.SubGHz.newBus(), p, raw)
			case "n", "esc":
				m.SubGHz.TXConfirm = false
			}
			return m, nil
		}
		switch {
		case k == "m" && !m.SubGHz.Listening:
			m.SubGHz.ReadRawMode = true
			return m, m.setStatus("Capture: Raw read")
		case m.isLeft(k) && !m.SubGHz.Listening:
			m.stepCaptureFreq(-1)
		case m.isRight(k) && !m.SubGHz.Listening:
			m.stepCaptureFreq(1)
		case k == "enter" || k == " ":
			if m.SubGHz.Listening {
				m.SubGHz.StopAll()
				m.SubGHz.Status = "Stopped"
				return m, m.setStatus("Listener stopped")
			}
			if m.SubGHz.HasSignal {
				m.SubGHz.TXRaw = append([]int32(nil), m.SubGHz.LastRaw...)
				m.SubGHz.TXConfirm = true
				return m, nil
			}
			return m.startSubListen()
		case k == "s" && m.SubGHz.HasSignal:
			freqs := m.SubGHz.FreqPresets()
			p := freqs[subghz.NearestFreqPresetIndex(freqs, m.SubGHz.LastFreq)]
			if m.SubGHz.LastPreset != "" {
				p.Preset = m.SubGHz.LastPreset
			}
			raw := append([]int32(nil), m.SubGHz.LastRaw...)
			return m, saveSubRawCmd(m.SubGHz.Dir, uint32(m.SubGHz.LastFreq*1_000_000), p.Preset, raw)
		case k == "r":
			return m.startSubProbe()
		}

	case SubTabSaved:
		if m.SubGHz.SavedDetail {
			if m.SubGHz.SavedIdx < len(m.SubGHz.Files) {
				f := m.SubGHz.Files[m.SubGHz.SavedIdx]
				if m.SubGHz.SavedTXConfirm {
					switch k {
					case "y", "enter", " ":
						m.SubGHz.SavedTXConfirm = false
						p := subghz.SubFreqPreset{MHz: f.FrequencyMHz(), Preset: f.Preset, Mod: subghz.CCModOOK}
						m.SubGHz.Playing = true
						m.SubGHz.PlayErr = ""
						m.SubGHz.PlayMsg = ""
						return m, playSubRawCmd(m.SubGHz.newBus(), p, f.Raw)
					case "n", "esc":
						m.SubGHz.SavedTXConfirm = false
					}
					return m, nil
				}
				if m.SubGHz.SavedDecode {
					if k == "d" || k == "enter" || k == "esc" {
						m.SubGHz.SavedDecode = false
					}
					return m, nil
				}
				switch k {
				case "d":
					m.SubGHz.SavedDecode = true
					return m, nil
				case "enter", " ":
					if !f.IsRaw() {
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
		switch {
		case m.isUp(k):
			m.SubGHz.JamCursor = (m.SubGHz.JamCursor - 1 + 5) % 5
		case m.isDown(k):
			m.SubGHz.JamCursor = (m.SubGHz.JamCursor + 1) % 5
		case m.isLeft(k):
			m.adjustSubJam(-1)
		case m.isRight(k):
			m.adjustSubJam(1)
		case k == "m":
			m.SubGHz.JamMode = subghz.SubJamMode((int(m.SubGHz.JamMode) + 1) % int(subghz.SubJamCount))
		case k == "p":
			rs := m.SubGHz.jamRanges()
			m.SubGHz.JamRangeIdx = (m.SubGHz.JamRangeIdx + 1) % len(rs)
		case k == "enter" || k == " ":
			if m.SubGHz.JamCursor == 4 {
				m.SubGHz.JamConfirm = true
			} else {
				m.adjustSubJam(1)
			}
		case k == "r":
			return m.startSubProbe()
		}

	case SubTabFreq:
		rows := 6
		switch {
		case m.isUp(k):
			if m.SubGHz.FreqRow > 0 {
				m.SubGHz.FreqRow--
			}
		case m.isDown(k):
			if m.SubGHz.FreqRow < rows-1 {
				m.SubGHz.FreqRow++
			}
		case m.isLeft(k):
			return m, m.adjustSubFreq(-1)
		case m.isRight(k):
			return m, m.adjustSubFreq(1)
		case k == "enter" || k == " ":
			return m, m.adjustSubFreq(1)
		}
	}
	return m, nil
}

func (m *AppModel) stepCaptureFreq(delta int) {
	m.SubGHz.TargetMHz = 0
	presets := m.SubGHz.FreqPresets()
	if len(presets) > 0 {
		m.SubGHz.FreqIdx = (m.SubGHz.FreqIdx + delta + len(presets)) % len(presets)
	}
}

func (m *AppModel) adjustSubJam(delta int) {
	switch m.SubGHz.JamCursor {
	case 0: // Mode
		n := int(subghz.SubJamCount)
		m.SubGHz.JamMode = subghz.SubJamMode((int(m.SubGHz.JamMode) + delta + n) % n)
	case 1: // Range
		rs := m.SubGHz.jamRanges()
		m.SubGHz.JamRangeIdx = (m.SubGHz.JamRangeIdx + delta + len(rs)) % len(rs)
	case 2: // Power (default index 0 = -30 dBm)
		n := len(subghz.CC1101PowerPresets)
		m.SubGHz.JamPowerIdx = clampInt(m.SubGHz.JamPowerIdx+delta, 0, n-1)
	case 3: // Mod
		m.SubGHz.Mod = subghz.CC1101Modulation((int(m.SubGHz.Mod) + delta + 3) % 3)
	}
}

func (m *AppModel) adjustSubFreq(delta int) tea.Cmd {
	switch m.SubGHz.FreqRow {
	case 0:
		f := subghz.SubGHzFrontendByIndex((m.SubGHz.frontendIndex() + delta + len(subghz.SubGHzFrontends)) % len(subghz.SubGHzFrontends))
		m.SubGHz.StopSpec()
		m.SubGHz.SetFrontend(f)
		m.Cfg.SubGHzBand = f.SKU
		_ = config.Save(m.ConfigPath, m.Cfg)
		return m.setStatus("RF front-end " + f.SKU + " (" + f.Name + ")")
	case 1:
		m.stepCaptureFreq(delta)
	case 2:
		m.SubGHz.Mod = subghz.CC1101Modulation((int(m.SubGHz.Mod) + delta + 3) % 3)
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
	tab := SubGHzTab(m.ActiveTabs[ViewSubGHz])
	if m.SubGHz.TXConfirm || m.SubGHz.SavedTXConfirm {
		return []Hint{{Key: "y/⏎", Desc: "replay"}, {Key: "n/Esc", Desc: "cancel"}}
	}
	if m.SubGHz.JamConfirm {
		return []Hint{{Key: "y/⏎", Desc: "jam"}, {Key: "n/Esc", Desc: "cancel"}}
	}
	switch tab {
	case SubTabSpec:
		if m.SubGHz.SpecFull && m.SubGHz.SpecView == subSpecViewWaterfall {
			return []Hint{{Key: "⏎", Desc: "cap"}, {Key: "←→", Desc: "cur"}, {Key: "z/x", Desc: "zoom"}, {Key: "f", Desc: "pane"}}
		}
		if m.SubGHz.SpecActive {
			return []Hint{{Key: "⏎", Desc: "capture"}, {Key: "Space", Desc: "pause"}, {Key: "m", Desc: "wfall"}, {Key: "p", Desc: "preset"}, {Key: "←→", Desc: "cur"}}
		}
		return []Hint{{Key: "⏎", Desc: "capture"}, {Key: "Space", Desc: "sweep"}, {Key: "m", Desc: "wfall"}, {Key: "p", Desc: "preset"}, {Key: "←→", Desc: "cur"}}
	case SubTabRead:
		if m.SubGHz.ReadRawMode {
			if m.SubGHz.Recording {
				return []Hint{{Key: "⏎", Desc: "stop+save"}, {Key: "Esc", Desc: "cancel"}}
			}
			return []Hint{{Key: "⏎", Desc: "record"}, {Key: "m", Desc: "classic"}, {Key: "←→", Desc: "freq"}, {Key: "Esc", Desc: "tabs"}}
		}
		if m.SubGHz.Listening {
			return []Hint{{Key: "⏎", Desc: "stop"}, {Key: "Esc", Desc: "cancel"}}
		}
		if m.SubGHz.HasSignal {
			return []Hint{{Key: "⏎", Desc: "play"}, {Key: "s", Desc: "save"}, {Key: "m", Desc: "raw"}, {Key: "Esc", Desc: "clear"}}
		}
		return []Hint{{Key: "⏎", Desc: "listen"}, {Key: "m", Desc: "raw"}, {Key: "←→", Desc: "freq"}, {Key: "r", Desc: "probe"}}
	case SubTabSaved:
		if m.SubGHz.SavedDetail {
			if m.SubGHz.SavedDecode {
				return []Hint{{Key: "Esc", Desc: "back"}}
			}
			return []Hint{{Key: "⏎", Desc: "play"}, {Key: "d", Desc: "decode"}, {Key: "x", Desc: "del"}, {Key: "Esc", Desc: "back"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "⏎", Desc: "open"}, {Key: "r", Desc: "reload"}, {Key: "Esc", Desc: "tabs"}}
	case SubTabJam:
		if m.SubGHz.JamActive {
			return []Hint{{Key: "Esc", Desc: "stop"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "set"}, {Key: "m", Desc: "mode"}, {Key: "p", Desc: "rng"}, {Key: "⏎", Desc: "jam"}}
	default:
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "change"}, {Key: "Esc", Desc: "tabs"}}
	}
}
