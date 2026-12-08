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
	rep subghz.ProbeReport
	err error
}

type g24ScanDoneMsg struct {
	hits []int
	err  error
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
		rep, err := subghz.ProbeAll(bus)
		return g24ProbeDoneMsg{rep: rep, err: err}
	}
}

func scanG24ChannelsCmd(bus subghz.Bus, full bool) tea.Cmd {
	return func() tea.Msg {
		end := 83
		if full {
			end = 125
		}
		hits, err := subghz.ScanNRF24Channels(bus, 0, end, 16)
		return g24ScanDoneMsg{hits: hits, err: err}
	}
}

func runG24JamCmd(ctx context.Context, seq int, bus subghz.Bus, cfg subghz.NRF24Config, mode int, ch chan g24JamUpdate) tea.Cmd {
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
		sent := 0
		if mode == 0 {
			if err := subghz.StartNRF24Carrier(bus, cfg.Channel, subghz.NRFPowerMin); err != nil {
				return g24JamDoneMsg{seq: seq, err: err}
			}
			for {
				select {
				case <-ctx.Done():
					return g24JamDoneMsg{seq: seq, err: nil}
				case <-time.After(500 * time.Millisecond):
					select {
					case ch <- g24JamUpdate{sent: sent}:
					default:
					}
				}
			}
		}
		if err := subghz.StartNRF24Flood(bus, cfg); err != nil {
			return g24JamDoneMsg{seq: seq, err: err}
		}
		payload, _ := subghz.ParseHexBytes(cfg.PayloadHex, 32)
		for {
			select {
			case <-ctx.Done():
				return g24JamDoneMsg{seq: seq, err: nil}
			default:
			}
			batch := time.Now().Add(100 * time.Millisecond)
			for time.Now().Before(batch) {
				if err := subghz.BurstNRF24Flood(bus, payload); err != nil {
					return g24JamDoneMsg{seq: seq, err: err}
				}
				sent++
			}
			select {
			case ch <- g24JamUpdate{sent: sent}:
			default:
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
			v.ProbeOK = msg.rep.NRF24.Present
			return m, m.setStatus("nRF24 probe failed"), true
		}
		v.ProbeErr = ""
		v.ProbeOK = msg.rep.NRF24.Present
		if v.ProbeOK {
			return m, m.setStatus("nRF24 ready"), true
		}
		return m, m.setStatus("No nRF24 detected"), true

	case g24ScanDoneMsg:
		v.Scanning = false
		if msg.err != nil {
			v.ProbeErr = msg.err.Error()
			return m, m.setStatus("2.4G scan failed"), true
		}
		v.ProbeErr = ""
		v.ProbeOK = true
		v.ScanHits = msg.hits
		if v.ScanCursor >= len(msg.hits) {
			v.ScanCursor = max(0, len(msg.hits)-1)
		}
		if v.ScanAuto {
			return m, scanG24ChannelsCmd(v.newBus(), v.ScanFull), true
		}
		return m, m.setStatus(fmt.Sprintf("Scanned %d channels", len(msg.hits))), true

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
	if m.G24GHz.AnyActive() || m.G24GHz.Probing {
		return m, nil
	}
	m.G24GHz.Scanning = true
	return m, tea.Batch(m.setStatus("Sweeping 2.4G RPD..."), scanG24ChannelsCmd(m.G24GHz.newBus(), m.G24GHz.ScanFull))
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
	return m, tea.Batch(
		m.setStatus("2.4G jammer started"),
		runG24JamCmd(ctx, v.JamSeq, v.newBus(), v.Cfg, v.JamMode, ch),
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
		switch {
		case m.isLeft(k):
			if v.ScanCursor > 0 {
				v.ScanCursor--
			}
		case m.isRight(k):
			if v.ScanCursor < len(v.ScanHits)-1 {
				v.ScanCursor++
			}
		case k == "b":
			v.ScanFull = !v.ScanFull
		case k == "a":
			v.ScanAuto = !v.ScanAuto
			if v.ScanAuto && !v.Scanning {
				next, cmd := m.startG24Scan()
				return next, cmd
			}
		case k == "r":
			return m.startG24Probe()
		case k == " " || k == "enter":
			if v.Scanning {
				v.ScanAuto = false
				return m, nil
			}
			next, cmd := m.startG24Scan()
			return next, cmd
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
		case k == "m":
			v.JamMode = (v.JamMode + 1) % 2
		case m.isLeft(k):
			v.Cfg.Channel = clampInt(v.Cfg.Channel-1, 0, 125)
		case m.isRight(k):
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
		return []Hint{{Key: "y/⏎", Desc: "confirm"}, {Key: "n/Esc", Desc: "cancel"}}
	}
	switch tab {
	case G24TabScan:
		if v.Scanning {
			return []Hint{{Key: "Space", Desc: "stop"}, {Key: "b", Desc: "band"}}
		}
		return []Hint{{Key: "Space", Desc: "scan"}, {Key: "a", Desc: "auto"}, {Key: "b", Desc: "band"}, {Key: "Esc", Desc: "tabs"}}
	case G24TabJam:
		if v.JamActive {
			return []Hint{{Key: "Esc", Desc: "stop"}}
		}
		return []Hint{{Key: "⏎", Desc: "start"}, {Key: "m", Desc: "mode"}, {Key: "←→", Desc: "ch"}, {Key: "Esc", Desc: "tabs"}}
	case G24TabSniff:
		if v.SniffActive {
			return []Hint{{Key: "Space", Desc: "stop"}, {Key: "c", Desc: "clear"}}
		}
		return []Hint{{Key: "Space", Desc: "start"}, {Key: "←→", Desc: "ch"}, {Key: "Esc", Desc: "tabs"}}
	default:
		if v.MouseFind || v.MouseCapturing {
			return []Hint{{Key: "Esc", Desc: "stop"}, {Key: "↑↓", Desc: "sel"}}
		}
		return []Hint{{Key: "f", Desc: "find"}, {Key: "c", Desc: "capture"}, {Key: "⏎", Desc: "replay"}, {Key: "Esc", Desc: "tabs"}}
	}
}
