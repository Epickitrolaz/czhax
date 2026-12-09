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
		cfg.PowerIdx = 0 // always the lowest preset (-30 dBm)
		res, err := subghz.SendCC1101Raw(bus, cfg, raw)
		return subPlayDoneMsg{res: res, err: err}
	}
}

func runSubSpecCmd(ctx context.Context, seq int, bus subghz.Bus, preset subghz.CC1101SweepPreset, mod subghz.CC1101Modulation, ch chan subSpecUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		// A preset change cancels the previous streaming goroutine and starts a
		// new one immediately. Give the old bus time to drop the HAT rail and
		// release the GPIO lines before the new sweep probes the CC1101.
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
			// Save whatever was recorded when the run ends.
			if len(m.SubGHz.RecRaw) > 0 {
				m.SubGHz.LastSaved = ""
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
				m.SubGHz.HasSignal = true
				m.SubGHz.Status = "Signal captured"
				m.SubGHz.StatusErr = false
				if m.SubGHz.ListenCxl != nil {
					m.SubGHz.ListenCxl()
				}
				m.SubGHz.Listening = false
				return m, m.setStatus("Signal captured"), true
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
	m.SubGHz.RSSI = 0
	return m, tea.Batch(
		m.setStatus("Recording Sub-GHz raw..."),
		runSubListenCmd(ctx, m.SubGHz.RecSeq, m.SubGHz.newBus(), m.SubGHz.currentPreset(), ch),
		waitSubReadCmd(m.SubGHz.RecSeq, ch),
	)
}

func (m AppModel) handleSubGHzKey(k string) (tea.Model, tea.Cmd) {
	tab := SubGHzTab(m.ActiveTabs[ViewSubGHz])
	switch tab {
	case SubTabRead:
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
			next, cmd := m.startSubListen()
			return next, cmd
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

	case SubTabRaw:
		switch {
		case k == "enter" || k == " ":
			if m.SubGHz.Recording {
				m.SubGHz.StopAll()
				if len(m.SubGHz.RecRaw) == 0 {
					m.SubGHz.Status = "Nothing recorded"
					return m, m.setStatus("No pulses recorded")
				}
				p := m.SubGHz.currentPreset()
				raw := append([]int32(nil), m.SubGHz.RecRaw...)
				return m, saveSubRawCmd(m.SubGHz.Dir, uint32(p.MHz*1_000_000), p.Preset, raw)
			}
			next, cmd := m.startSubRawRecord()
			return next, cmd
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
				switch k {
				case "enter", " ":
					if !f.IsRaw() {
						m.SubGHz.PlayErr = "Key files can be viewed but not replayed yet"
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
				m.SubGHz.PlayErr = ""
				m.SubGHz.PlayMsg = ""
			}
		case k == "r":
			m.SubGHz.RefreshFiles()
			return m, nil
		}

	case SubTabSpec:
		switch {
		case k == " " || k == "enter":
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
		case m.isLeft(k), m.isRight(k):
			step := 1
			if len(m.SubGHz.SpecPts) > 0 {
				_, mainW, _ := m.dimensions()
				step = spectrumCursorStep(len(m.SubGHz.SpecPts), mainW)
			}
			delta := step
			if m.isLeft(k) {
				delta = -step
			}
			m.SubGHz.SpecCursor = clampInt(m.SubGHz.SpecCursor+delta, 0, max(0, len(m.SubGHz.SpecPts)-1))
			if len(m.SubGHz.SpecPts) > 0 {
				m.SubGHz.SpecCursorMHz = m.SubGHz.SpecPts[m.SubGHz.SpecCursor].FreqMHz
			}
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
		n := len(m.SubGHz.FreqPresets())
		m.SubGHz.FreqIdx = (m.SubGHz.FreqIdx + delta + n) % n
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
	if m.SubGHz.Probing || m.SubGHz.Listening || m.SubGHz.Recording || m.SubGHz.Playing || m.SubGHz.TXBusy {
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
	switch tab {
	case SubTabRead:
		if m.SubGHz.Listening {
			return []Hint{{Key: "⏎", Desc: "stop"}, {Key: "Esc", Desc: "cancel"}}
		}
		if m.SubGHz.HasSignal {
			return []Hint{{Key: "⏎", Desc: "play"}, {Key: "s", Desc: "save"}, {Key: "Esc", Desc: "clear"}}
		}
		return []Hint{{Key: "⏎", Desc: "listen"}, {Key: "r", Desc: "probe"}, {Key: "Esc", Desc: "tabs"}}
	case SubTabRaw:
		if m.SubGHz.Recording {
			return []Hint{{Key: "⏎", Desc: "stop+save"}, {Key: "Esc", Desc: "cancel"}}
		}
		return []Hint{{Key: "⏎", Desc: "record"}, {Key: "Esc", Desc: "tabs"}}
	case SubTabSpec:
		if m.SubGHz.SpecFull && m.SubGHz.SpecView == subSpecViewWaterfall {
			return []Hint{{Key: "z/x", Desc: "zoom"}, {Key: "←→", Desc: "cur"}, {Key: "c", Desc: "cont"}, {Key: "f", Desc: "pane"}}
		}
		if m.SubGHz.SpecActive {
			return []Hint{{Key: "Space", Desc: "pause"}, {Key: "m", Desc: "wfall"}, {Key: "z/x", Desc: "zoom"}, {Key: "p", Desc: "preset"}, {Key: "c", Desc: "cont"}, {Key: "←→", Desc: "cur"}}
		}
		return []Hint{{Key: "Space", Desc: "sweep"}, {Key: "m", Desc: "wfall"}, {Key: "z/x", Desc: "zoom"}, {Key: "p", Desc: "preset"}, {Key: "c", Desc: "cont"}, {Key: "←→", Desc: "cur"}}
	case SubTabSaved:
		if m.SubGHz.SavedDetail {
			return []Hint{{Key: "⏎", Desc: "play"}, {Key: "x", Desc: "delete"}, {Key: "Esc", Desc: "back"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "⏎", Desc: "open"}, {Key: "r", Desc: "reload"}, {Key: "Esc", Desc: "tabs"}}
	default:
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "change"}, {Key: "Esc", Desc: "tabs"}}
	}
}
