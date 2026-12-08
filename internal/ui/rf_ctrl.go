package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/subghz"
)

type rfProbeDoneMsg struct {
	rep subghz.ProbeReport
	err error
}

type rfNRFScanDoneMsg struct {
	hits []int
	err  error
}

type rfNRFRXUpdateMsg struct {
	seq int
	u   nrfRXUpdate
}

type rfNRFRXDoneMsg struct {
	seq int
	err error
}

type rfNRFTXDoneMsg struct {
	res subghz.NRF24TXResult
	err error
}

type rfCCRSSIUpdateMsg struct {
	seq int
	u   ccRSSIUpdate
}

type rfCCRSSIDoneMsg struct {
	seq int
	err error
}

type rfCCSweepDoneMsg struct {
	pts []subghz.CC1101SweepPoint
	err error
}

type rfCCTXDoneMsg struct {
	res subghz.CC1101TXResult
	err error
}

func probeRFCmd(bus subghz.Bus) tea.Cmd {
	return func() tea.Msg {
		rep, err := subghz.ProbeAll(bus)
		return rfProbeDoneMsg{rep: rep, err: err}
	}
}

func scanNRFChannelsCmd(bus subghz.Bus, full bool) tea.Cmd {
	return func() tea.Msg {
		end := 83
		if full {
			end = 125
		}
		hits, err := subghz.ScanNRF24Channels(bus, 0, end, 16)
		return rfNRFScanDoneMsg{hits: hits, err: err}
	}
}

func runNRFRXCmd(ctx context.Context, seq int, bus subghz.Bus, cfg subghz.NRF24Config, ch chan nrfRXUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		if err := bus.Open(); err != nil {
			return rfNRFRXDoneMsg{seq: seq, err: err}
		}
		defer func() {
			subghz.StopNRF24(bus)
			_ = bus.Close()
		}()
		if err := subghz.StartNRF24RX(bus, cfg); err != nil {
			return rfNRFRXDoneMsg{seq: seq, err: err}
		}
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return rfNRFRXDoneMsg{seq: seq, err: nil}
			case <-ticker.C:
				pkts, rpd, err := subghz.PollNRF24RX(bus, cfg)
				u := nrfRXUpdate{pkts: pkts, rpd: rpd, err: err}
				select {
				case ch <- u:
				default:
				}
				if err != nil {
					return rfNRFRXDoneMsg{seq: seq, err: err}
				}
			}
		}
	}
}

func waitNRFRXCmd(seq int, ch <-chan nrfRXUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return rfNRFRXUpdateMsg{seq: seq, u: u}
	}
}

func sendNRFTestCmd(bus subghz.Bus, cfg subghz.NRF24Config) tea.Cmd {
	return func() tea.Msg {
		payload, err := subghz.ParseHexBytes(cfg.PayloadHex, 32)
		if err != nil {
			return rfNRFTXDoneMsg{err: err}
		}
		res, err := subghz.SendNRF24Packet(bus, cfg, payload)
		return rfNRFTXDoneMsg{res: res, err: err}
	}
}

func runCCRSSICmd(ctx context.Context, seq int, bus subghz.Bus, cfg subghz.CC1101Config, ch chan ccRSSIUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		if err := bus.Open(); err != nil {
			return rfCCRSSIDoneMsg{seq: seq, err: err}
		}
		defer func() {
			subghz.StopCC1101(bus)
			_ = bus.Close()
		}()
		if err := subghz.StartCC1101RX(bus, cfg); err != nil {
			return rfCCRSSIDoneMsg{seq: seq, err: err}
		}
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return rfCCRSSIDoneMsg{seq: seq, err: nil}
			case <-ticker.C:
				avg, peak, marc, err := subghz.SampleCC1101RSSI(bus, 4)
				u := ccRSSIUpdate{avg: avg, peak: peak, marc: marc, err: err}
				select {
				case ch <- u:
				default:
				}
				if err != nil {
					return rfCCRSSIDoneMsg{seq: seq, err: err}
				}
			}
		}
	}
}

func waitCCRSSICmd(seq int, ch <-chan ccRSSIUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return rfCCRSSIUpdateMsg{seq: seq, u: u}
	}
}

func sweepCC1101Cmd(bus subghz.Bus, band subghz.CC1101Band, mod subghz.CC1101Modulation) tea.Cmd {
	return func() tea.Msg {
		pts, err := subghz.SweepCC1101(bus, band, mod)
		return rfCCSweepDoneMsg{pts: pts, err: err}
	}
}

func sendCCTestCmd(bus subghz.Bus, cfg subghz.CC1101Config) tea.Cmd {
	return func() tea.Msg {
		payload, err := subghz.ParseHexBytes(cfg.PayloadHex, 60)
		if err != nil {
			return rfCCTXDoneMsg{err: err}
		}
		res, err := subghz.SendCC1101TestPacket(bus, cfg, payload)
		return rfCCTXDoneMsg{res: res, err: err}
	}
}

func (m AppModel) handleRFMsg(msg tea.Msg) (AppModel, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case rfProbeDoneMsg:
		m.RF.Probing = false
		m.RF.Report = msg.rep
		if msg.err != nil {
			m.RF.ProbeErr = msg.err.Error()
			m.RF.ProbeOK = msg.rep.CC1101.Present || msg.rep.NRF24.Present
			return m, m.setStatus("RF probe error"), true
		}
		m.RF.ProbeErr = ""
		m.RF.ProbeOK = true
		return m, m.setStatus("Hydra RF ready"), true

	case rfNRFScanDoneMsg:
		m.RF.NRFScanning = false
		if msg.err != nil {
			m.RF.ProbeErr = msg.err.Error()
			return m, m.setStatus("2.4G scan failed"), true
		}
		m.RF.ProbeErr = ""
		m.RF.NRFScanHits = msg.hits
		if m.RF.NRFScanCursor >= len(msg.hits) {
			m.RF.NRFScanCursor = max(0, len(msg.hits)-1)
		}
		return m, m.setStatus(fmt.Sprintf("Scanned %d channels", len(msg.hits))), true

	case rfNRFRXUpdateMsg:
		if !m.RF.NRFRXActive || msg.seq != m.RF.NRFRXSeq {
			return m, nil, true
		}
		m.RF.NRFRPD = msg.u.rpd
		if msg.u.err != nil {
			m.RF.NRFRXErr = msg.u.err.Error()
		} else {
			m.RF.NRFRXErr = ""
			if len(msg.u.pkts) > 0 {
				m.RF.NRFPkts = append(m.RF.NRFPkts, msg.u.pkts...)
				if len(m.RF.NRFPkts) > 50 {
					m.RF.NRFPkts = m.RF.NRFPkts[len(m.RF.NRFPkts)-50:]
				}
				m.RF.NRFRXScroll = len(m.RF.NRFPkts) - 1
			}
		}
		return m, waitNRFRXCmd(msg.seq, m.RF.NRFRXCh), true

	case rfNRFRXDoneMsg:
		if msg.seq == m.RF.NRFRXSeq {
			m.RF.NRFRXActive = false
			m.RF.NRFRXCancel = nil
			if msg.err != nil {
				m.RF.NRFRXErr = msg.err.Error()
				return m, m.setStatus("nRF24 RX failed"), true
			}
		}
		return m, nil, true

	case rfNRFTXDoneMsg:
		m.RF.NRFTXBusy = false
		if msg.err != nil {
			m.RF.NRFTXErr = msg.err.Error()
			return m, m.setStatus("nRF24 TX failed"), true
		}
		m.RF.NRFTXErr = ""
		res := msg.res
		m.RF.NRFTXRes = &res
		if res.TXDone {
			return m, m.setStatus("nRF24 TX_DS"), true
		}
		if res.MaxRT {
			return m, m.setStatus("nRF24 MAX_RT"), true
		}
		return m, m.setStatus("nRF24 TX finished"), true

	case rfCCRSSIUpdateMsg:
		if !m.RF.CCRSSIActive || msg.seq != m.RF.CCRSSISeq {
			return m, nil, true
		}
		if msg.u.err != nil {
			m.RF.CCRSSIErr = msg.u.err.Error()
		} else {
			m.RF.CCRSSIErr = ""
			m.RF.CCRSSIAvg = msg.u.avg
			if m.RF.CCRSSIPeak == 0 || msg.u.peak > m.RF.CCRSSIPeak {
				m.RF.CCRSSIPeak = msg.u.peak
			}
			m.RF.CCRSSIMarc = msg.u.marc
		}
		return m, waitCCRSSICmd(msg.seq, m.RF.CCRSSICh), true

	case rfCCRSSIDoneMsg:
		if msg.seq == m.RF.CCRSSISeq {
			m.RF.CCRSSIActive = false
			m.RF.CCRSSICancel = nil
			if msg.err != nil {
				m.RF.CCRSSIErr = msg.err.Error()
				return m, m.setStatus("CC1101 RSSI failed"), true
			}
		}
		return m, nil, true

	case rfCCSweepDoneMsg:
		m.RF.CCSweeping = false
		if msg.err != nil {
			m.RF.CCSweepErr = msg.err.Error()
			return m, m.setStatus("CC1101 sweep failed"), true
		}
		m.RF.CCSweepErr = ""
		m.RF.CCSweepPts = msg.pts
		if m.RF.CCSweepCursor >= len(msg.pts) {
			m.RF.CCSweepCursor = max(0, len(msg.pts)-1)
		}
		return m, m.setStatus(fmt.Sprintf("Swept %d pts", len(msg.pts))), true

	case rfCCTXDoneMsg:
		m.RF.CCTXBusy = false
		if msg.err != nil {
			m.RF.CCTXErr = msg.err.Error()
			return m, m.setStatus("CC1101 TX failed"), true
		}
		m.RF.CCTXErr = ""
		res := msg.res
		m.RF.CCTXRes = &res
		return m, m.setStatus("CC1101 TX done"), true
	}
	return m, nil, false
}

func (m AppModel) rfTextInput(k string, msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k == "esc" {
		m.RF.HandleEsc()
		return m, nil
	}
	if k == "enter" {
		if m.RF.Tab == RFTabNRF24 {
			if _, err := subghz.ParseHexBytes(m.RF.NRFEditBuf, 32); err == nil {
				val := strings.ToUpper(strings.TrimSpace(m.RF.NRFEditBuf))
				if m.RF.NRFEditField == 1 {
					m.RF.NRFCfg.AddrHex = val
				} else if m.RF.NRFEditField == 2 {
					m.RF.NRFCfg.PayloadHex = val
				}
			}
			m.RF.NRFEditField = 0
			m.RF.NRFEditBuf = ""
			return m, nil
		}
		if _, err := subghz.ParseHexBytes(m.RF.CCEditBuf, 60); err == nil {
			m.RF.CCCfg.PayloadHex = strings.ToUpper(strings.TrimSpace(m.RF.CCEditBuf))
		}
		m.RF.CCEditPayload = false
		m.RF.CCEditBuf = ""
		return m, nil
	}
	if k == "backspace" {
		if m.RF.Tab == RFTabNRF24 && len(m.RF.NRFEditBuf) > 0 {
			m.RF.NRFEditBuf = m.RF.NRFEditBuf[:len(m.RF.NRFEditBuf)-1]
		} else if m.RF.Tab == RFTabCC1101 && len(m.RF.CCEditBuf) > 0 {
			m.RF.CCEditBuf = m.RF.CCEditBuf[:len(m.RF.CCEditBuf)-1]
		}
		return m, nil
	}
	if len(msg.Runes) > 0 {
		for _, r := range msg.Runes {
			if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
				ch := strings.ToUpper(string(r))
				if m.RF.Tab == RFTabNRF24 && len(m.RF.NRFEditBuf) < 32 {
					m.RF.NRFEditBuf += ch
				} else if m.RF.Tab == RFTabCC1101 && len(m.RF.CCEditBuf) < 32 {
					m.RF.CCEditBuf += ch
				}
			}
		}
	}
	return m, nil
}

func (m AppModel) handleRFKey(k string) (tea.Model, tea.Cmd) {
	m.RF.Tab = RFTab(m.ActiveTabs[ViewRF])
	if m.RF.Tab == RFTabCC1101 {
		return m.handleCC1101Key(k)
	}
	return m.handleNRF24Key(k)
}

func (m AppModel) startRFProbe() (AppModel, tea.Cmd) {
	if m.RF.AnyActive() {
		return m, nil
	}
	m.RF.Probing = true
	m.RF.ProbeErr = ""
	return m, tea.Batch(m.setStatus("Probing Hydra RF..."), probeRFCmd(m.RF.newBus()))
}

func (m AppModel) toggleNRFRX() (AppModel, tea.Cmd) {
	if m.RF.NRFRXActive {
		m.RF.StopAll()
		return m, m.setStatus("nRF24 RX stopped")
	}
	if m.RF.AnyActive() {
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan nrfRXUpdate, 8)
	m.RF.NRFRXSeq++
	m.RF.NRFRXActive = true
	m.RF.NRFRXCancel = cancel
	m.RF.NRFRXCh = ch
	m.RF.NRFRXErr = ""
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("nRF24 RX ch%d", m.RF.NRFCfg.Channel)),
		runNRFRXCmd(ctx, m.RF.NRFRXSeq, m.RF.newBus(), m.RF.NRFCfg, ch),
		waitNRFRXCmd(m.RF.NRFRXSeq, ch),
	)
}

func (m AppModel) toggleCCRSSI() (AppModel, tea.Cmd) {
	if m.RF.CCRSSIActive {
		m.RF.StopAll()
		return m, m.setStatus("CC1101 RSSI stopped")
	}
	if m.RF.AnyActive() {
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan ccRSSIUpdate, 8)
	m.RF.CCRSSISeq++
	m.RF.CCRSSIActive = true
	m.RF.CCRSSICancel = cancel
	m.RF.CCRSSICh = ch
	m.RF.CCRSSIErr = ""
	m.RF.CCRSSIPeak = 0
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("CC1101 RX %.2fM", m.RF.CCCfg.FreqMHz)),
		runCCRSSICmd(ctx, m.RF.CCRSSISeq, m.RF.newBus(), m.RF.CCCfg, ch),
		waitCCRSSICmd(m.RF.CCRSSISeq, ch),
	)
}

func (m AppModel) handleNRF24Key(k string) (tea.Model, tea.Cmd) {
	switch m.RF.NRFMode {
	case nrfModeMenu:
		switch {
		case m.isUp(k):
			if m.RF.NRFMenuIdx > 0 {
				m.RF.NRFMenuIdx--
			}
		case m.isDown(k):
			if m.RF.NRFMenuIdx < len(nrfMenuItems)-1 {
				m.RF.NRFMenuIdx++
			}
		case k == "r":
			return m.startRFProbe()
		case k == "enter" || k == " ":
			switch m.RF.NRFMenuIdx {
			case 0:
				m.RF.NRFMode = nrfModeProbe
				return m.startRFProbe()
			case 1:
				m.RF.NRFMode = nrfModeScan
				if len(m.RF.NRFScanHits) == 0 && !m.RF.AnyActive() {
					m.RF.NRFScanning = true
					return m, tea.Batch(m.setStatus("Sweeping 2.4G RPD..."), scanNRFChannelsCmd(m.RF.newBus(), m.RF.NRFScanFull))
				}
			case 2:
				m.RF.NRFMode = nrfModeRX
			case 3:
				m.RF.NRFMode = nrfModeTX
			case 4:
				m.RF.NRFMode = nrfModeSettings
			}
		}
		return m, nil

	case nrfModeProbe:
		if k == "r" || k == " " || k == "enter" {
			return m.startRFProbe()
		}
		return m, nil

	case nrfModeScan:
		switch {
		case m.isLeft(k):
			if m.RF.NRFScanCursor > 0 {
				m.RF.NRFScanCursor--
			}
		case m.isRight(k):
			if m.RF.NRFScanCursor < len(m.RF.NRFScanHits)-1 {
				m.RF.NRFScanCursor++
			}
		case k == "b":
			m.RF.NRFScanFull = !m.RF.NRFScanFull
		case k == " " || k == "enter" || k == "r":
			if !m.RF.AnyActive() {
				m.RF.NRFScanning = true
				return m, tea.Batch(m.setStatus("Sweeping 2.4G RPD..."), scanNRFChannelsCmd(m.RF.newBus(), m.RF.NRFScanFull))
			}
		}
		return m, nil

	case nrfModeRX:
		switch {
		case k == " " || k == "enter":
			return m.toggleNRFRX()
		case k == "c":
			m.RF.NRFPkts = nil
			m.RF.NRFRXScroll = 0
		case m.isUp(k):
			if m.RF.NRFRXScroll > 0 {
				m.RF.NRFRXScroll--
			}
		case m.isDown(k):
			if m.RF.NRFRXScroll < len(m.RF.NRFPkts)-1 {
				m.RF.NRFRXScroll++
			}
		case m.isLeft(k) && !m.RF.NRFRXActive:
			if m.RF.NRFCfg.Channel > 0 {
				m.RF.NRFCfg.Channel--
			}
		case m.isRight(k) && !m.RF.NRFRXActive:
			if m.RF.NRFCfg.Channel < 125 {
				m.RF.NRFCfg.Channel++
			}
		}
		return m, nil

	case nrfModeTX:
		if m.RF.NRFTXConfirm {
			switch k {
			case "y", "enter", " ":
				m.RF.NRFTXConfirm = false
				m.RF.NRFTXWarnAcked = true
				if !m.RF.AnyActive() {
					m.RF.NRFTXBusy = true
					return m, tea.Batch(m.setStatus("Transmitting nRF24..."), sendNRFTestCmd(m.RF.newBus(), m.RF.NRFCfg))
				}
			case "n", "esc":
				m.RF.NRFTXConfirm = false
			}
			return m, nil
		}
		if k == "enter" || k == " " {
			if !m.RF.NRFTXWarnAcked {
				m.RF.NRFTXConfirm = true
				return m, nil
			}
			if !m.RF.AnyActive() {
				m.RF.NRFTXBusy = true
				return m, tea.Batch(m.setStatus("Transmitting nRF24..."), sendNRFTestCmd(m.RF.newBus(), m.RF.NRFCfg))
			}
		}
		return m, nil

	case nrfModeSettings:
		switch {
		case m.isUp(k):
			if m.RF.NRFSetIdx > 0 {
				m.RF.NRFSetIdx--
			}
		case m.isDown(k):
			if m.RF.NRFSetIdx < 5 {
				m.RF.NRFSetIdx++
			}
		case m.isLeft(k):
			m.adjustNRFSetting(-1)
		case m.isRight(k):
			m.adjustNRFSetting(1)
		case k == "enter" || k == " ":
			switch m.RF.NRFSetIdx {
			case 4:
				m.RF.NRFEditField = 1
				m.RF.NRFEditBuf = m.RF.NRFCfg.AddrHex
			case 5:
				m.RF.NRFEditField = 2
				m.RF.NRFEditBuf = m.RF.NRFCfg.PayloadHex
			default:
				m.adjustNRFSetting(1)
			}
		}
		return m, nil
	}
	return m, nil
}

func (m *AppModel) adjustNRFSetting(delta int) {
	switch m.RF.NRFSetIdx {
	case 0:
		m.RF.NRFCfg.Channel = clampInt(m.RF.NRFCfg.Channel+delta, 0, 125)
	case 1:
		m.RF.NRFCfg.Rate = subghz.NRF24Rate((int(m.RF.NRFCfg.Rate) + delta + 3) % 3)
	case 2:
		m.RF.NRFCfg.Power = subghz.NRF24Power((int(m.RF.NRFCfg.Power) + delta + 4) % 4)
	case 3:
		m.RF.NRFCfg.AutoACK = !m.RF.NRFCfg.AutoACK
	}
}

func (m AppModel) handleCC1101Key(k string) (tea.Model, tea.Cmd) {
	switch m.RF.CCMode {
	case ccModeMenu:
		switch {
		case m.isUp(k):
			if m.RF.CCMenuIdx > 0 {
				m.RF.CCMenuIdx--
			}
		case m.isDown(k):
			if m.RF.CCMenuIdx < len(ccMenuItems)-1 {
				m.RF.CCMenuIdx++
			}
		case k == "r":
			return m.startRFProbe()
		case k == "enter" || k == " ":
			switch m.RF.CCMenuIdx {
			case 0:
				m.RF.CCMode = ccModeProbe
				return m.startRFProbe()
			case 1:
				m.RF.CCMode = ccModeRSSI
			case 2:
				m.RF.CCMode = ccModeSweep
				if len(m.RF.CCSweepPts) == 0 && !m.RF.AnyActive() {
					m.RF.CCSweeping = true
					band := subghz.CC1101SweepBands[clampInt(m.RF.CCBandIdx, 0, len(subghz.CC1101SweepBands)-1)]
					return m, tea.Batch(m.setStatus("Sweeping "+band.Name+"..."), sweepCC1101Cmd(m.RF.newBus(), band, m.RF.CCCfg.Mod))
				}
			case 3:
				m.RF.CCMode = ccModeTX
			case 4:
				m.RF.CCMode = ccModeSettings
			}
		}
		return m, nil

	case ccModeProbe:
		if k == "r" || k == " " || k == "enter" {
			return m.startRFProbe()
		}
		return m, nil

	case ccModeRSSI:
		switch {
		case k == " " || k == "enter":
			return m.toggleCCRSSI()
		case k == "p" && !m.RF.CCRSSIActive:
			m.cycleCCPresetFreq(1)
		case m.isLeft(k) && !m.RF.CCRSSIActive:
			m.RF.CCCfg.FreqMHz = clampFreqMHz(m.RF.CCCfg.FreqMHz - 0.10)
		case m.isRight(k) && !m.RF.CCRSSIActive:
			m.RF.CCCfg.FreqMHz = clampFreqMHz(m.RF.CCCfg.FreqMHz + 0.10)
		}
		return m, nil

	case ccModeSweep:
		switch {
		case m.isLeft(k):
			if m.RF.CCSweepCursor > 0 {
				m.RF.CCSweepCursor--
			}
		case m.isRight(k):
			if m.RF.CCSweepCursor < len(m.RF.CCSweepPts)-1 {
				m.RF.CCSweepCursor++
			}
		case k == "b":
			m.RF.CCBandIdx = (m.RF.CCBandIdx + 1) % len(subghz.CC1101SweepBands)
		case k == " " || k == "enter" || k == "r":
			if !m.RF.AnyActive() {
				m.RF.CCSweeping = true
				band := subghz.CC1101SweepBands[clampInt(m.RF.CCBandIdx, 0, len(subghz.CC1101SweepBands)-1)]
				return m, tea.Batch(m.setStatus("Sweeping "+band.Name+"..."), sweepCC1101Cmd(m.RF.newBus(), band, m.RF.CCCfg.Mod))
			}
		}
		return m, nil

	case ccModeTX:
		if m.RF.CCTXConfirm {
			switch k {
			case "y", "enter", " ":
				m.RF.CCTXConfirm = false
				m.RF.CCTXWarnAcked = true
				if !m.RF.AnyActive() {
					m.RF.CCTXBusy = true
					return m, tea.Batch(m.setStatus("Transmitting CC1101..."), sendCCTestCmd(m.RF.newBus(), m.RF.CCCfg))
				}
			case "n", "esc":
				m.RF.CCTXConfirm = false
			}
			return m, nil
		}
		if k == "enter" || k == " " {
			if !m.RF.CCTXWarnAcked {
				m.RF.CCTXConfirm = true
				return m, nil
			}
			if !m.RF.AnyActive() {
				m.RF.CCTXBusy = true
				return m, tea.Batch(m.setStatus("Transmitting CC1101..."), sendCCTestCmd(m.RF.newBus(), m.RF.CCCfg))
			}
		}
		return m, nil

	case ccModeSettings:
		switch {
		case m.isUp(k):
			if m.RF.CCSetIdx > 0 {
				m.RF.CCSetIdx--
			}
		case m.isDown(k):
			if m.RF.CCSetIdx < 3 {
				m.RF.CCSetIdx++
			}
		case m.isLeft(k):
			m.adjustCCSetting(-1)
		case m.isRight(k):
			m.adjustCCSetting(1)
		case k == "enter" || k == " ":
			if m.RF.CCSetIdx == 3 {
				m.RF.CCEditPayload = true
				m.RF.CCEditBuf = m.RF.CCCfg.PayloadHex
			} else {
				m.adjustCCSetting(1)
			}
		}
		return m, nil
	}
	return m, nil
}

func (m *AppModel) cycleCCPresetFreq(delta int) {
	presets := subghz.CC1101PresetFreqs
	best := 0
	for i, f := range presets {
		if f == m.RF.CCCfg.FreqMHz {
			best = i
			break
		}
	}
	idx := (best + delta + len(presets)) % len(presets)
	m.RF.CCCfg.FreqMHz = presets[idx]
}

func (m *AppModel) adjustCCSetting(delta int) {
	switch m.RF.CCSetIdx {
	case 0:
		m.cycleCCPresetFreq(delta)
	case 1:
		m.RF.CCCfg.Mod = subghz.CC1101Modulation((int(m.RF.CCCfg.Mod) + delta + 3) % 3)
	case 2:
		n := len(subghz.CC1101PowerPresets)
		m.RF.CCCfg.PowerIdx = (m.RF.CCCfg.PowerIdx + delta + n) % n
	}
}

func clampFreqMHz(f float64) float64 {
	if f < 300.0 {
		return 300.0
	}
	if f > 928.0 {
		return 928.0
	}
	return f
}

func (m AppModel) rfHints() []Hint {
	if RFTab(m.ActiveTabs[ViewRF]) == RFTabCC1101 {
		switch m.RF.CCMode {
		case ccModeProbe:
			return []Hint{{Key: "r", Desc: "probe"}, {Key: "Esc", Desc: "menu"}}
		case ccModeRSSI:
			return []Hint{{Key: "Space", Desc: "run/stop"}, {Key: "←→", Desc: "freq"}, {Key: "Esc", Desc: "menu"}}
		case ccModeSweep:
			return []Hint{{Key: "Space", Desc: "sweep"}, {Key: "b", Desc: "band"}, {Key: "←→", Desc: "cur"}, {Key: "Esc", Desc: "menu"}}
		case ccModeTX:
			if m.RF.CCTXConfirm {
				return []Hint{{Key: "y/⏎", Desc: "confirm"}, {Key: "n/Esc", Desc: "cancel"}}
			}
			return []Hint{{Key: "⏎", Desc: "send"}, {Key: "Esc", Desc: "menu"}}
		case ccModeSettings:
			if m.RF.CCEditPayload {
				return []Hint{{Key: "⏎", Desc: "save"}, {Key: "Esc", Desc: "cancel"}}
			}
			return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "val"}, {Key: "Esc", Desc: "menu"}}
		default:
			return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "⏎", Desc: "open"}, {Key: "r", Desc: "probe"}, {Key: "Esc", Desc: "tabs"}}
		}
	}

	switch m.RF.NRFMode {
	case nrfModeProbe:
		return []Hint{{Key: "r", Desc: "probe"}, {Key: "Esc", Desc: "menu"}}
	case nrfModeScan:
		return []Hint{{Key: "Space", Desc: "scan"}, {Key: "b", Desc: "band"}, {Key: "←→", Desc: "cur"}, {Key: "Esc", Desc: "menu"}}
	case nrfModeRX:
		return []Hint{{Key: "Space", Desc: "run/stop"}, {Key: "c", Desc: "clr"}, {Key: "Esc", Desc: "menu"}}
	case nrfModeTX:
		if m.RF.NRFTXConfirm {
			return []Hint{{Key: "y/⏎", Desc: "confirm"}, {Key: "n/Esc", Desc: "cancel"}}
		}
		return []Hint{{Key: "⏎", Desc: "send"}, {Key: "Esc", Desc: "menu"}}
	case nrfModeSettings:
		if m.RF.NRFEditField != 0 {
			return []Hint{{Key: "⏎", Desc: "save"}, {Key: "Esc", Desc: "cancel"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "val"}, {Key: "Esc", Desc: "menu"}}
	default:
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "⏎", Desc: "open"}, {Key: "r", Desc: "probe"}, {Key: "Esc", Desc: "tabs"}}
	}
}
