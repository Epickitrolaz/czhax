package ui

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/subghz"
)

type g24ProbeDoneMsg struct {
	nrf subghz.NRF24Info
	err error
}

type g24ScanUpdateMsg struct {
	seq int
	u   g24ScanUpdate
}

type g24ScanDoneMsg struct {
	seq int
	err error
}

type g24JamUpdateMsg struct {
	seq int
	u   g24JamUpdate
}

type g24JamDoneMsg struct {
	seq int
	err error
}

type g24SniffUpdateMsg struct {
	seq int
	u   g24SniffUpdate
}

type g24SniffDoneMsg struct {
	seq int
	err error
}

type g24FindUpdateMsg struct {
	seq int
	u   g24FindUpdate
}

type g24FindDoneMsg struct {
	seq int
	err error
}

type g24PlayDoneMsg struct {
	err error
}

func probeG24Cmd(bus subghz.Bus) tea.Cmd {
	return func() tea.Msg {
		nrf, err := subghz.ProbeNRF24Radio(bus)
		return g24ProbeDoneMsg{nrf: nrf, err: err}
	}
}

func runG24ScanCmd(ctx context.Context, seq int, bus subghz.Bus, start, end int, repeat bool, ch chan g24ScanUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		err := subghz.RunNRF24Scan(ctx, bus, start, end, 16, 200*time.Millisecond, repeat, func(hits []int) {
			select {
			case ch <- g24ScanUpdate{hits: hits}:
			default:
			}
		})
		return g24ScanDoneMsg{seq: seq, err: err}
	}
}

func waitG24ScanCmd(seq int, ch <-chan g24ScanUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return g24ScanUpdateMsg{seq: seq, u: u}
	}
}

func runG24JamCmd(ctx context.Context, seq int, bus subghz.Bus, cfg subghz.NRF24Config, mode, startCh, endCh int, ch chan g24JamUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		if err := subghz.OpenBusRetry(bus, 15, 100*time.Millisecond); err != nil {
			return g24JamDoneMsg{seq: seq, err: err}
		}
		defer func() {
			subghz.StopNRF24Carrier(bus)
			subghz.StopNRF24(bus)
			_ = bus.Close()
		}()
		cfg.Power = subghz.NRFPowerMin // never exceed the bench-safe setting
		startCh = clampInt(startCh, 0, 125)
		endCh = clampInt(endCh, 0, 125)
		if endCh < startCh {
			startCh, endCh = endCh, startCh
		}
		sent := 0
		lastReport := time.Now()
		report := func() {
			select {
			case ch <- g24JamUpdate{sent: sent}:
			default:
			}
		}

		switch mode {
		case subghz.JamCarrier:
			if err := subghz.StartNRF24Carrier(bus, startCh, subghz.NRFPowerMin); err != nil {
				return g24JamDoneMsg{seq: seq, err: err}
			}
			for {
				select {
				case <-ctx.Done():
					return g24JamDoneMsg{seq: seq, err: nil}
				case <-time.After(500 * time.Millisecond):
					report()
				}
			}

		case subghz.JamSweep:
			cur := startCh
			if err := subghz.StartNRF24Carrier(bus, cur, subghz.NRFPowerMin); err != nil {
				return g24JamDoneMsg{seq: seq, err: err}
			}
			for {
				select {
				case <-ctx.Done():
					return g24JamDoneMsg{seq: seq, err: nil}
				case <-time.After(20 * time.Millisecond):
					cur = subghz.NextNRF24Channel(cur, startCh, endCh)
					if err := subghz.SetNRF24CarrierChannel(bus, cur); err != nil {
						return g24JamDoneMsg{seq: seq, err: err}
					}
					sent++
					if time.Since(lastReport) >= 500*time.Millisecond {
						lastReport = time.Now()
						report()
					}
				}
			}
		}

		// Packet flood: cycle the range every 100 ms, never leaving PA_MIN.
		cfg.Channel = startCh
		if err := subghz.StartNRF24Flood(bus, cfg); err != nil {
			return g24JamDoneMsg{seq: seq, err: err}
		}
		payload, _ := subghz.ParseHexBytes(cfg.PayloadHex, 32)
		cur := startCh
		for {
			select {
			case <-ctx.Done():
				return g24JamDoneMsg{seq: seq, err: nil}
			default:
			}
			if endCh > startCh {
				if err := subghz.SetNRF24FloodChannel(bus, cur); err != nil {
					return g24JamDoneMsg{seq: seq, err: err}
				}
			}
			batch := time.Now().Add(25 * time.Millisecond)
			for time.Now().Before(batch) {
				if err := subghz.BurstNRF24Flood(bus, payload); err != nil {
					return g24JamDoneMsg{seq: seq, err: err}
				}
				sent++
			}
			cur = subghz.NextNRF24Channel(cur, startCh, endCh)
			if time.Since(lastReport) >= 500*time.Millisecond {
				lastReport = time.Now()
				report()
			}
		}
	}
}

func waitG24JamCmd(seq int, ch <-chan g24JamUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return g24JamUpdateMsg{seq: seq, u: u}
	}
}

func runG24SniffCmd(ctx context.Context, seq int, bus subghz.Bus, ch int, prefix uint16, out chan g24SniffUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(out)
		if err := subghz.OpenBusRetry(bus, 15, 100*time.Millisecond); err != nil {
			return g24SniffDoneMsg{seq: seq, err: err}
		}
		defer func() {
			subghz.StopNRF24(bus)
			_ = bus.Close()
		}()
		p := [2]byte{byte(prefix & 0xFF), byte(prefix >> 8)}
		if err := subghz.StartNRF24Sniffer(bus, ch, p); err != nil {
			return g24SniffDoneMsg{seq: seq, err: err}
		}
		for {
			select {
			case <-ctx.Done():
				return g24SniffDoneMsg{seq: seq, err: nil}
			case <-time.After(120 * time.Millisecond):
				pkts, rpd, err := subghz.PollNRF24Sniffer(bus, ch)
				for i := range pkts {
					pkts[i].Prefix = p
				}
				select {
				case out <- g24SniffUpdate{pkts: pkts, rpd: rpd, err: err}:
				default:
				}
				if err != nil {
					return g24SniffDoneMsg{seq: seq, err: err}
				}
			}
		}
	}
}

func waitG24SniffCmd(seq int, ch <-chan g24SniffUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return g24SniffUpdateMsg{seq: seq, u: u}
	}
}

func runG24FindCmd(ctx context.Context, seq int, bus subghz.Bus, ch int, out chan g24FindUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(out)
		hits, err := subghz.ScanNRF24Prefixes(ctx, bus, ch, 0x0000, 0xFFFF, 300*time.Microsecond, func(addr uint16, n int) {
			select {
			case out <- g24FindUpdate{addr: addr}:
			default:
			}
		})
		select {
		case out <- g24FindUpdate{hits: hits, done: true}:
		default:
		}
		return g24FindDoneMsg{seq: seq, err: err}
	}
}

func waitG24FindCmd(seq int, ch <-chan g24FindUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return g24FindUpdateMsg{seq: seq, u: u}
	}
}

func replayG24HIDCmd(bus subghz.Bus, cfg subghz.NRF24Config, payload []byte) tea.Cmd {
	return func() tea.Msg {
		cfg.Power = subghz.NRFPowerMin
		var err error
		// The sniffer goroutine releases the shared GPIO lines asynchronously
		// after a cancel, so give it a moment before claiming the bus again.
		for attempt := 0; attempt < 20; attempt++ {
			_, err = subghz.SendNRF24Packet(bus, cfg, payload)
			if err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		return g24PlayDoneMsg{err: err}
	}
}

func (m AppModel) handleG24Msg(msg tea.Msg) (AppModel, tea.Cmd, bool) {
	v := &m.G24GHz
	switch msg := msg.(type) {
	case g24ProbeDoneMsg:
		v.Probing = false
		if msg.err != nil {
			v.ProbeErr = msg.err.Error()
			v.ProbeOK = msg.nrf.Present
			return m, m.setStatus("nRF24 probe failed"), true
		}
		v.ProbeErr = ""
		v.ProbeOK = msg.nrf.Present
		if v.ProbeOK {
			return m, m.setStatus("nRF24 ready"), true
		}
		return m, m.setStatus("No nRF24 detected"), true

	case g24ScanUpdateMsg:
		if msg.seq != v.ScanSeq || !v.Scanning {
			return m, nil, true
		}
		v.ProbeErr = ""
		v.ProbeOK = true
		v.ScanErr = ""
		// RPD is a 1-bit "strong signal" flag, so a single pass hops between
		// 0/50/100%. Hold peaks and decay them slowly so occupied channels stay
		// readable instead of flickering like random data.
		if len(v.ScanHits) != len(msg.u.hits) {
			v.ScanHits = append([]int(nil), msg.u.hits...)
		} else {
			for i, h := range msg.u.hits {
				if h >= v.ScanHits[i] {
					v.ScanHits[i] = h
				} else if v.ScanHits[i] > 8 {
					v.ScanHits[i] -= 8
				} else {
					v.ScanHits[i] = 0
				}
			}
		}
		if v.ScanCursor >= len(msg.u.hits) {
			v.ScanCursor = max(0, len(msg.u.hits)-1)
		}
		return m, waitG24ScanCmd(msg.seq, v.ScanCh), true

	case g24ScanDoneMsg:
		if msg.seq != v.ScanSeq {
			return m, nil, true
		}
		v.Scanning = false
		v.ScanCancel = nil
		v.ScanCh = nil
		if msg.err != nil {
			v.ScanErr = msg.err.Error()
			v.ProbeErr = msg.err.Error()
			return m, m.setStatus("2.4G scan failed"), true
		}
		return m, m.setStatus("Scanned 2.4G band"), true

	case g24JamUpdateMsg:
		if msg.seq == v.JamSeq && v.JamActive {
			v.ProbeErr = ""
			v.ProbeOK = true
			v.JamSent = msg.u.sent
			return m, waitG24JamCmd(msg.seq, v.JamCh), true
		}
		return m, nil, true

	case g24JamDoneMsg:
		if msg.seq == v.JamSeq {
			v.JamActive = false
			v.JamCxl = nil
			if msg.err != nil {
				v.JamErr = msg.err.Error()
				return m, m.setStatus("Jam stopped with error"), true
			}
		}
		return m, nil, true

	case g24SniffUpdateMsg:
		if msg.seq != v.SniffSeq || (!v.SniffActive && !v.MouseCapturing) {
			return m, nil, true
		}
		if msg.u.err != nil {
			v.SniffErr = msg.u.err.Error()
			if v.MouseCapturing {
				v.MouseErr = msg.u.err.Error()
			}
			return m, waitG24SniffCmd(msg.seq, v.SniffCh), true
		}
		v.SniffErr = ""
		v.ProbeErr = ""
		v.ProbeOK = true
		v.SniffRPD = msg.u.rpd
		if len(msg.u.pkts) > 0 {
			if v.MouseCapturing {
				wasLast := v.MouseSel < 0 || v.MouseSel == len(v.MousePkts)-1
				v.MousePkts = append(v.MousePkts, msg.u.pkts...)
				if len(v.MousePkts) > 100 {
					v.MousePkts = v.MousePkts[len(v.MousePkts)-100:]
				}
				if wasLast {
					v.MouseSel = len(v.MousePkts) - 1
				}
			} else {
				v.SniffPkts = append(v.SniffPkts, msg.u.pkts...)
				if len(v.SniffPkts) > 200 {
					v.SniffPkts = v.SniffPkts[len(v.SniffPkts)-200:]
				}
				m.appendNRFLog(v.SniffLog, msg.u.pkts)
				v.SniffSaved += len(msg.u.pkts)
			}
		}
		return m, waitG24SniffCmd(msg.seq, v.SniffCh), true

	case g24SniffDoneMsg:
		if msg.seq == v.SniffSeq {
			v.SniffActive = false
			v.SniffCxl = nil
			v.MouseCapturing = false
			v.MouseCxl = nil
			if msg.err != nil {
				v.SniffErr = msg.err.Error()
				return m, m.setStatus("Sniffer stopped with error"), true
			}
		}
		return m, nil, true

	case g24FindUpdateMsg:
		if msg.seq != v.MouseSeq || !v.MouseFind {
			return m, nil, true
		}
		if msg.u.hits != nil {
			v.MouseHits = msg.u.hits
		}
		if msg.u.addr > 0 {
			v.MouseScanAddr = msg.u.addr
		}
		if msg.u.done {
			v.MouseFind = false
			v.MouseCxl = nil
			return m, m.setStatus(fmt.Sprintf("Found %d prefixes", len(v.MouseHits))), true
		}
		return m, waitG24FindCmd(msg.seq, v.MouseCh), true

	case g24FindDoneMsg:
		if msg.seq == v.MouseSeq {
			v.MouseFind = false
			v.MouseCxl = nil
			if msg.err != nil && msg.err != context.Canceled {
				v.MouseErr = msg.err.Error()
				return m, m.setStatus("Address find stopped"), true
			}
		}
		return m, nil, true

	case g24PlayDoneMsg:
		v.MouseConfirm = false
		if msg.err != nil {
			v.MouseErr = msg.err.Error()
			return m, m.setStatus("HID replay failed"), true
		}
		v.MouseErr = ""
		v.ProbeErr = ""
		v.ProbeOK = true
		v.MouseMsg = "HID frame sent at -18 dBm"
		return m, m.setStatus("HID sent at PA_MIN"), true
	}
	return m, nil, false
}

func (m AppModel) appendNRFLog(path string, pkts []subghz.SniffPacket) {
	if path == "" || len(pkts) == 0 {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, p := range pkts {
		_ = enc.Encode(map[string]any{
			"t":      p.Time.Format(time.RFC3339Nano),
			"ch":     p.Channel,
			"prefix": fmt.Sprintf("%02X%02X", p.Prefix[0], p.Prefix[1]),
			"data":   hex.EncodeToString(p.Payload),
		})
	}
}

func (m AppModel) nrfLogPath(kind string) string {
	if m.G24GHz.LogDir == "" {
		return ""
	}
	name := fmt.Sprintf("%s-%s.jsonl", kind, time.Now().Format("20060102-150405"))
	return filepath.Join(m.G24GHz.LogDir, name)
}

func (m AppModel) startG24Probe() (AppModel, tea.Cmd) {
	if m.G24GHz.AnyActive() || m.G24GHz.Probing {
		return m, nil
	}
	m.G24GHz.Probing = true
	m.G24GHz.ProbeErr = ""
	return m, tea.Batch(m.setStatus("Probing nRF24..."), probeG24Cmd(m.G24GHz.newBus()))
}

func (m AppModel) startG24Scan() (AppModel, tea.Cmd) {
	v := &m.G24GHz
	if v.Scanning || v.Probing {
		return m, nil
	}
	v.StopScan()
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan g24ScanUpdate, 2)
	v.ScanCancel = cancel
	v.ScanCh = ch
	v.Scanning = true
	v.ScanErr = ""
	seq := v.ScanSeq
	start, end := v.ScanRange()
	return m, tea.Batch(
		m.setStatus("Sweeping 2.4G RPD..."),
		runG24ScanCmd(ctx, seq, v.newBus(), start, end, v.ScanAuto, ch),
		waitG24ScanCmd(seq, ch),
	)
}

func (m AppModel) startG24Jam() (AppModel, tea.Cmd) {
	v := &m.G24GHz
	if v.AnyActive() || v.Probing {
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan g24JamUpdate, 4)
	v.JamSeq++
	v.JamActive = true
	v.JamCxl = cancel
	v.JamCh = ch
	v.JamSent = 0
	v.JamStart = time.Now()
	v.JamErr = ""
	start, end := v.JamRange()
	return m, tea.Batch(
		m.setStatus("2.4G jammer started"),
		runG24JamCmd(ctx, v.JamSeq, v.newBus(), v.Cfg, v.JamMode, start, end, ch),
		waitG24JamCmd(v.JamSeq, ch),
	)
}

func (m AppModel) startG24Sniff() (AppModel, tea.Cmd) {
	v := &m.G24GHz
	if v.AnyActive() || v.Probing {
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan g24SniffUpdate, 4)
	v.SniffSeq++
	v.SniffActive = true
	v.SniffCxl = cancel
	v.SniffCh = ch
	v.SniffPkts = nil
	v.SniffSaved = 0
	v.SniffErr = ""
	v.SniffLog = m.nrfLogPath("nrf-sniff")
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("Sniffing ch%d", v.Cfg.Channel)),
		runG24SniffCmd(ctx, v.SniffSeq, v.newBus(), v.Cfg.Channel, v.SniffPrefix, ch),
		waitG24SniffCmd(v.SniffSeq, ch),
	)
}

func (m AppModel) startG24Find() (AppModel, tea.Cmd) {
	v := &m.G24GHz
	if v.AnyActive() || v.Probing {
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan g24FindUpdate, 64)
	v.MouseSeq++
	v.MouseFind = true
	v.MouseCxl = cancel
	v.MouseCh = ch
	v.MouseHits = nil
	v.MouseErr = ""
	v.MouseMsg = ""
	v.MouseScanAddr = 0
	return m, tea.Batch(
		m.setStatus("Sweeping address prefixes..."),
		runG24FindCmd(ctx, v.MouseSeq, v.newBus(), v.Cfg.Channel, ch),
		waitG24FindCmd(v.MouseSeq, ch),
	)
}

func (m AppModel) startG24MouseCapture() (AppModel, tea.Cmd) {
	v := &m.G24GHz
	if v.AnyActive() || v.Probing {
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan g24SniffUpdate, 4)
	v.SniffSeq++
	v.MouseCapturing = true
	v.MouseCxl = cancel
	v.SniffCh = ch
	v.MousePkts = nil
	v.MouseSel = -1
	v.MouseErr = ""
	v.MouseMsg = ""
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("HID capture %04X", v.SniffPrefix)),
		runG24SniffCmd(ctx, v.SniffSeq, v.newBus(), v.Cfg.Channel, v.SniffPrefix, ch),
		waitG24SniffCmd(v.SniffSeq, ch),
	)
}

func (m AppModel) handleG24Key(k string) (tea.Model, tea.Cmd) {
	tab := G24Tab(m.ActiveTabs[View24GHz])
	v := &m.G24GHz
	switch tab {
	case G24TabScan:
		step := 1
		if len(v.ScanHits) > 0 {
			_, mainW, _ := m.dimensions()
			step = spectrumCursorStep(len(v.ScanHits), mainW)
		}
		switch {
		case m.isLeft(k):
			v.ScanCursor = clampInt(v.ScanCursor-step, 0, max(0, len(v.ScanHits)-1))
		case m.isRight(k):
			v.ScanCursor = clampInt(v.ScanCursor+step, 0, max(0, len(v.ScanHits)-1))
		case k == "p":
			v.StopScan()
			v.ScanPreset = (v.ScanPreset + 1) % len(subghz.NRF24BandPresets)
			v.ScanHits = nil
			v.ScanCursor = 0
			v.ScanAuto = true
			return m.startG24Scan()
		case k == "a":
			v.ScanAuto = !v.ScanAuto
			if v.ScanAuto && !v.Scanning {
				return m.startG24Scan()
			}
			if !v.ScanAuto && v.Scanning {
				v.StopScan()
			}
		case k == "r":
			return m.startG24Scan()
		case k == " " || k == "enter":
			if v.Scanning {
				v.StopScan()
				return m, m.setStatus("Scan stopped")
			}
			return m.startG24Scan()
		}

	case G24TabJam:
		if v.JamConfirm {
			switch k {
			case "y", "enter", " ":
				v.JamConfirm = false
				return m.startG24Jam()
			case "n", "esc":
				v.JamConfirm = false
			}
			return m, nil
		}
		switch {
		case v.JamActive:
			if k == "esc" {
				v.StopAll()
				return m, m.setStatus("Jammer stopped")
			}
		case k == "p":
			v.JamPreset = (v.JamPreset + 1) % len(subghz.NRF24JamPresets)
			p := v.JamPresetDef()
			v.JamMode = p.Mode
			if p.Name == "Custom" {
				v.Cfg.Channel = clampInt(v.Cfg.Channel, 0, 125)
			} else {
				v.Cfg.Channel = p.StartCh
			}
		case k == "m":
			v.JamMode = (v.JamMode + 1) % 3
		case k == "r":
			return m.startG24Probe()
		case m.isLeft(k):
			v.JamPreset = len(subghz.NRF24JamPresets) - 1
			v.Cfg.Channel = clampInt(v.Cfg.Channel-1, 0, 125)
		case m.isRight(k):
			v.JamPreset = len(subghz.NRF24JamPresets) - 1
			v.Cfg.Channel = clampInt(v.Cfg.Channel+1, 0, 125)
		case k == "enter" || k == " ":
			v.JamConfirm = true
		}

	case G24TabSniff:
		switch {
		case k == " " || k == "enter":
			if v.SniffActive {
				v.StopAll()
				return m, m.setStatus("Sniffer stopped")
			}
			next, cmd := m.startG24Sniff()
			return next, cmd
		case k == "c":
			v.SniffPkts = nil
			v.SniffSaved = 0
		case k == "r" && !v.SniffActive:
			return m.startG24Probe()
		case m.isLeft(k) && !v.SniffActive:
			v.Cfg.Channel = clampInt(v.Cfg.Channel-1, 0, 125)
		case m.isRight(k) && !v.SniffActive:
			v.Cfg.Channel = clampInt(v.Cfg.Channel+1, 0, 125)
		case m.isUp(k) && !v.SniffActive:
			v.SniffPrefix = (v.SniffPrefix - 1) & 0xFFFF
		case m.isDown(k) && !v.SniffActive:
			v.SniffPrefix = (v.SniffPrefix + 1) & 0xFFFF
		}

	case G24TabMouse:
		if v.MouseConfirm {
			switch k {
			case "y", "enter", " ":
				v.MouseConfirm = false
				return m.replayG24HID()
			case "n", "esc":
				v.MouseConfirm = false
			}
			return m, nil
		}
		if v.MouseFind {
			if k == "esc" {
				v.StopAll()
				return m, m.setStatus("MouseJack stopped")
			}
			return m, nil
		}
		if v.MouseCapturing {
			switch {
			case k == "esc":
				v.StopAll()
				return m, m.setStatus("MouseJack stopped")
			case (k == "enter" || k == " ") && len(v.MousePkts) > 0:
				if v.MouseSel < 0 {
					v.MouseSel = len(v.MousePkts) - 1
				}
				v.MouseConfirm = true
			case m.isUp(k) && v.MouseSel > 0:
				v.MouseSel--
			case m.isDown(k) && v.MouseSel < len(v.MousePkts)-1:
				v.MouseSel++
			}
			return m, nil
		}
		switch {
		case k == "f":
			next, cmd := m.startG24Find()
			return next, cmd
		case k == "c":
			next, cmd := m.startG24MouseCapture()
			return next, cmd
		case k == "r":
			return m.startG24Probe()
		case k == "enter":
			if len(v.MousePkts) == 0 {
				return m, nil
			}
			if v.MouseSel < 0 {
				v.MouseSel = len(v.MousePkts) - 1
			}
			v.MouseConfirm = true
			return m, nil
		case m.isLeft(k):
			v.SniffPrefix = (v.SniffPrefix - 1) & 0xFFFF
		case m.isRight(k):
			v.SniffPrefix = (v.SniffPrefix + 1) & 0xFFFF
		}
	}
	return m, nil
}

func (m AppModel) replayG24HID() (tea.Model, tea.Cmd) {
	v := &m.G24GHz
	if len(v.MousePkts) == 0 {
		return m, nil
	}
	if v.Probing {
		v.MouseErr = "wait for the radio probe to finish"
		return m, nil
	}
	// Stop the capture first: one process cannot hold the SPI/GPIO bus twice.
	if v.MouseCapturing {
		v.StopAll()
	}
	if v.MouseSel < 0 || v.MouseSel >= len(v.MousePkts) {
		v.MouseSel = len(v.MousePkts) - 1
	}
	p := v.MousePkts[v.MouseSel]
	if len(p.Payload) < 4 {
		v.MouseErr = "payload too short for address reconstruction"
		return m, nil
	}
	cfg := v.Cfg
	cfg.Power = subghz.NRFPowerMin
	cfg.AddrHex = fmt.Sprintf("%02X%02X%02X%02X%02X", p.Prefix[0], p.Prefix[1], p.Payload[0], p.Payload[1], p.Payload[2])
	payload := append([]byte(nil), p.Payload[3:]...)
	return m, replayG24HIDCmd(v.newBus(), cfg, payload)
}

func (m AppModel) g24Hints() []Hint {
	tab := G24Tab(m.ActiveTabs[View24GHz])
	v := m.G24GHz
	if v.JamConfirm || v.MouseConfirm {
		return []Hint{{Key: "y/Ent", Desc: "confirm"}, {Key: "n/Esc", Desc: "cancel"}}
	}
	switch tab {
	case G24TabScan:
		if v.Scanning {
			return []Hint{{Key: "Space", Desc: "stop"}, {Key: "b", Desc: "band"}}
		}
		return []Hint{{Key: "Space", Desc: "scan"}, {Key: "p", Desc: "preset"}, {Key: "a", Desc: "auto"}, {Key: "Esc", Desc: "tabs"}}
	case G24TabJam:
		if v.JamActive {
			return []Hint{{Key: "Esc", Desc: "stop"}}
		}
		return []Hint{{Key: "Ent", Desc: "start"}, {Key: "p", Desc: "preset"}, {Key: "m", Desc: "mode"}, {Key: "Esc", Desc: "tabs"}}
	case G24TabSniff:
		if v.SniffActive {
			return []Hint{{Key: "Space", Desc: "stop"}, {Key: "c", Desc: "clear"}}
		}
		return []Hint{{Key: "Space", Desc: "start"}, {Key: "←→", Desc: "ch"}, {Key: "Esc", Desc: "tabs"}}
	default:
		if v.MouseFind || v.MouseCapturing {
			return []Hint{{Key: "Esc", Desc: "stop"}, {Key: "↑↓", Desc: "sel"}}
		}
		return []Hint{{Key: "f", Desc: "find"}, {Key: "c", Desc: "capture"}, {Key: "Ent", Desc: "replay"}, {Key: "Esc", Desc: "tabs"}}
	}
}
