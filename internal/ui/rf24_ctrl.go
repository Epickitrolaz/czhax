package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

type g24MouseAutoUpdateMsg struct {
	seq int
	u   subghz.MouseAutoUpdate
}

type g24MouseAutoDoneMsg struct {
	seq int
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
		samples := 16
		if end-start+1 <= 32 {
			samples = 32
		}
		cycle := 0
		err := subghz.RunNRF24Scan(ctx, bus, start, end, samples, 150*time.Millisecond, repeat, func(hits []int) {
			cycle++
			select {
			case ch <- g24ScanUpdate{hits: hits, startCh: start, endCh: end, cycle: cycle}:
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

type g24JamRunOpts struct {
	Mode  int
	Pass  []int
	CalCh int
	HopUS int
}

func runG24JamCmd(ctx context.Context, seq int, bus subghz.Bus, cfg subghz.NRF24Config, opts g24JamRunOpts, ch chan g24JamUpdate) tea.Cmd {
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
		pass := opts.Pass
		if len(pass) == 0 {
			pass = []int{clampInt(cfg.Channel, 0, 125)}
		}
		hopUS := opts.HopUS
		if hopUS < 0 {
			hopUS = 0
		}
		calCh := clampInt(opts.CalCh, 0, 125)
		dwell := time.Duration(hopUS) * time.Microsecond
		sent := 0
		lastReport := time.Now()
		report := func(cur int) {
			select {
			case ch <- g24JamUpdate{sent: sent, curCh: cur, passLen: len(pass)}:
			default:
			}
		}

		switch opts.Mode {
		case subghz.JamCarrier:
			if err := subghz.StartNRF24Carrier(bus, pass[0], cfg.Power); err != nil {
				return g24JamDoneMsg{seq: seq, err: err}
			}
			report(pass[0])
			for {
				select {
				case <-ctx.Done():
					return g24JamDoneMsg{seq: seq, err: nil}
				case <-time.After(400 * time.Millisecond):
					report(pass[0])
				}
			}

		case subghz.JamSweep, subghz.JamList:
			if err := subghz.StartNRF24Carrier(bus, calCh, cfg.Power); err != nil {
				return g24JamDoneMsg{seq: seq, err: err}
			}
			report(pass[0])
			if len(pass) == 1 {
				for {
					select {
					case <-ctx.Done():
						return g24JamDoneMsg{seq: seq, err: nil}
					case <-time.After(400 * time.Millisecond):
						report(pass[0])
					}
				}
			}
			if hopUS < 10000 {
				settle := uint16(hopUS)
				const chunk = 32
				for {
					for off := 0; off < len(pass); off += chunk {
						select {
						case <-ctx.Done():
							return g24JamDoneMsg{seq: seq, err: nil}
						default:
						}
						end := off + chunk
						if end > len(pass) {
							end = len(pass)
						}
						n, err := subghz.SweepNRF24CarrierChannels(bus, pass[off:end], settle)
						sent += n
						if err != nil {
							return g24JamDoneMsg{seq: seq, err: err}
						}
						if time.Since(lastReport) >= 300*time.Millisecond {
							lastReport = time.Now()
							report(pass[end-1])
						}
					}
				}
			}
			idx := 0
			for {
				select {
				case <-ctx.Done():
					return g24JamDoneMsg{seq: seq, err: nil}
				case <-time.After(dwell):
				}
				idx = (idx + 1) % len(pass)
				cur := pass[idx]
				if err := subghz.SetNRF24CarrierChannel(bus, cur); err != nil {
					return g24JamDoneMsg{seq: seq, err: err}
				}
				sent++
				if time.Since(lastReport) >= 300*time.Millisecond || sent == 1 {
					lastReport = time.Now()
					report(cur)
				}
			}

		case subghz.JamWide:
			if err := subghz.StartNRF24Wideband(bus, pass[0], cfg.Power); err != nil {
				return g24JamDoneMsg{seq: seq, err: err}
			}
			report(pass[0])
			if len(pass) == 1 {
				for {
					select {
					case <-ctx.Done():
						return g24JamDoneMsg{seq: seq, err: nil}
					case <-time.After(400 * time.Millisecond):
						report(pass[0])
					}
				}
			}
			txDwell := dwell
			if hopUS == 0 {
				txDwell = 150 * time.Microsecond
			}
			idx := 0
			for {
				if hopUS < 10000 {
					select {
					case <-ctx.Done():
						return g24JamDoneMsg{seq: seq, err: nil}
					default:
					}
					subghz.SpinWait(time.Duration(subghz.NRF24CarrierSettleUsec)*time.Microsecond + txDwell)
				} else {
					select {
					case <-ctx.Done():
						return g24JamDoneMsg{seq: seq, err: nil}
					case <-time.After(dwell):
					}
				}
				idx = (idx + 1) % len(pass)
				cur := pass[idx]
				if err := subghz.SetNRF24WidebandChannel(bus, cur); err != nil {
					return g24JamDoneMsg{seq: seq, err: err}
				}
				sent++
				if time.Since(lastReport) >= 300*time.Millisecond || sent == 1 {
					lastReport = time.Now()
					report(cur)
				}
			}
		}

		// Packet flood: cycle pass at hopUS dwell per channel (or 1 burst/ch at 0 ms).
		cfg.Channel = pass[0]
		if err := subghz.StartNRF24Flood(bus, cfg); err != nil {
			return g24JamDoneMsg{seq: seq, err: err}
		}
		payload, _ := subghz.ParseHexBytes(cfg.PayloadHex, 32)
		idx := 0
		for {
			select {
			case <-ctx.Done():
				return g24JamDoneMsg{seq: seq, err: nil}
			default:
			}
			cur := pass[idx]
			if len(pass) > 1 {
				if err := subghz.SetNRF24FloodChannel(bus, cur); err != nil {
					return g24JamDoneMsg{seq: seq, err: err}
				}
			}
			if hopUS == 0 {
				if err := subghz.BurstNRF24Flood(bus, payload); err != nil {
					return g24JamDoneMsg{seq: seq, err: err}
				}
				sent++
			} else {
				batch := time.Now().Add(dwell)
				for time.Now().Before(batch) {
					if err := subghz.BurstNRF24Flood(bus, payload); err != nil {
						return g24JamDoneMsg{seq: seq, err: err}
					}
					sent++
				}
			}
			if time.Since(lastReport) >= 300*time.Millisecond || sent == 1 {
				lastReport = time.Now()
				report(cur)
			}
			idx = (idx + 1) % len(pass)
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

func runG24SniffCmd(ctx context.Context, seq int, bus subghz.Bus, ch int, prefix uint16, rate subghz.NRF24Rate, out chan g24SniffUpdate) tea.Cmd {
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
		if err := subghz.StartNRF24SnifferWithRate(bus, ch, p, rate); err != nil {
			return g24SniffDoneMsg{seq: seq, err: err}
		}
		for {
			select {
			case <-ctx.Done():
				return g24SniffDoneMsg{seq: seq, err: nil}
			case <-time.After(100 * time.Millisecond):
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

func runG24MouseAutoCmd(ctx context.Context, seq int, bus subghz.Bus, rate subghz.NRF24Rate, userPrefix uint16, out chan subghz.MouseAutoUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(out)
		err := subghz.RunNRF24AutoScan(ctx, bus, rate, userPrefix, func(u subghz.MouseAutoUpdate) {
			if u.Hit != nil || u.Packet != nil {
				out <- u
				return
			}
			select {
			case out <- u:
			default:
			}
		})
		return g24MouseAutoDoneMsg{seq: seq, err: err}
	}
}

func waitG24MouseAutoCmd(seq int, ch <-chan subghz.MouseAutoUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return g24MouseAutoUpdateMsg{seq: seq, u: u}
	}
}

func replayG24HIDCmd(bus subghz.Bus, cfg subghz.NRF24Config, payload []byte) tea.Cmd {
	return func() tea.Msg {
		cfg.Power = subghz.NRFPowerMin
		var err error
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
			if m.ActiveView == View24GHz && G24Tab(m.ActiveTabs[View24GHz]) == G24TabSpec && !v.Scanning {
				next, cmd := m.startG24Scan()
				return next, cmd, true
			}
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
		v.ScanCycle = msg.u.cycle
		if msg.u.endCh >= msg.u.startCh {
			v.ScanStartCh = msg.u.startCh
			v.ScanEndCh = msg.u.endCh
		}
		v.pushScanWaterfallRow(msg.u.hits)

		// RPD is a 1-bit strong-signal detector, so hold peaks and decay gently
		// while the active channel span stays the same.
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

		if len(v.ScanHits) > 0 {
			switch {
			case v.ScanPendingFocusSet && v.ScanPendingFocusCh >= v.ScanStartCh && v.ScanPendingFocusCh <= v.ScanEndCh:
				v.ScanCursorCh = v.ScanPendingFocusCh
				v.ScanCursorSet = true
				v.ScanCursor = clampInt(v.ScanCursorCh-v.ScanStartCh, 0, len(v.ScanHits)-1)
				v.ScanPendingFocusSet = false
			case v.ScanCursorSet && v.ScanCursorCh >= v.ScanStartCh && v.ScanCursorCh <= v.ScanEndCh:
				v.ScanCursor = clampInt(v.ScanCursorCh-v.ScanStartCh, 0, len(v.ScanHits)-1)
			default:
				v.ScanCursor = len(v.ScanHits) / 2
				v.ScanCursorCh = v.ScanStartCh + v.ScanCursor
				v.ScanCursorSet = true
			}
		} else {
			v.ScanCursor = 0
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
			return m, m.setStatus("2.4G sweep failed"), true
		}
		v.ScanErr = ""
		return m, nil, true

	case g24JamUpdateMsg:
		if msg.seq == v.JamSeq && v.JamActive {
			v.ProbeErr = ""
			v.ProbeOK = true
			v.JamSent = msg.u.sent
			v.JamCurCh = msg.u.curCh
			if msg.u.passLen > 0 {
				v.JamPassLen = msg.u.passLen
			}
			return m, waitG24JamCmd(msg.seq, v.JamCh), true
		}
		return m, nil, true

	case g24JamDoneMsg:
		if msg.seq == v.JamSeq {
			v.JamActive = false
			v.JamCxl = nil
			v.JamCh = nil
			if msg.err != nil {
				v.JamErr = msg.err.Error()
				return m, m.setStatus("2.4G jam failed"), true
			}
			return m, m.setStatus("2.4G jammer stopped"), true
		}
		return m, nil, true

	case g24SniffUpdateMsg:
		if msg.seq != v.SniffSeq || !v.MouseCapturing {
			return m, nil, true
		}
		if msg.u.err != nil {
			v.MouseErr = msg.u.err.Error()
			return m, waitG24SniffCmd(msg.seq, v.SniffCh), true
		}
		v.ProbeErr = ""
		v.ProbeOK = true
		v.MouseErr = ""
		if len(msg.u.pkts) > 0 {
			wasLast := v.MouseSel < 0 || v.MouseSel == len(v.MousePkts)-1
			v.MousePkts = append(v.MousePkts, msg.u.pkts...)
			if len(v.MousePkts) > 100 {
				v.MousePkts = v.MousePkts[len(v.MousePkts)-100:]
			}
			if wasLast {
				v.MouseSel = len(v.MousePkts) - 1
			}
		}
		return m, waitG24SniffCmd(msg.seq, v.SniffCh), true

	case g24SniffDoneMsg:
		if msg.seq == v.SniffSeq {
			v.MouseCapturing = false
			v.SniffCxl = nil
			v.SniffCh = nil
			if msg.err != nil {
				v.MouseErr = msg.err.Error()
				return m, m.setStatus("HID capture stopped"), true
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
			v.MouseCh = nil
			if len(v.MouseHits) > 0 {
				v.MouseShowHits = true
				v.MouseHitSel = 0
			} else {
				v.MouseMsg = fmt.Sprintf("No prefixes on ch%d", v.Cfg.Channel)
			}
			return m, m.setStatus(fmt.Sprintf("Found %d prefixes", len(v.MouseHits))), true
		}
		return m, waitG24FindCmd(msg.seq, v.MouseCh), true

	case g24FindDoneMsg:
		if msg.seq == v.MouseSeq {
			v.MouseFind = false
			v.MouseCxl = nil
			v.MouseCh = nil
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
		return m, m.setStatus("HID sent at -18 dBm"), true

	case g24MouseAutoUpdateMsg:
		if msg.seq != v.MouseAutoSeq || !v.MouseAuto {
			return m, nil, true
		}
		v.ProbeErr = ""
		v.ProbeOK = true
		v.MouseErr = ""
		if msg.u.Cycle > 0 {
			v.MouseAutoCycle = msg.u.Cycle
		}
		if msg.u.Channel > 0 {
			v.MouseAutoCurCh = msg.u.Channel
		}
		v.MouseAutoPrefix = msg.u.Prefix
		if msg.u.Hit != nil {
			h := *msg.u.Hit
			exists := false
			for _, ex := range v.MouseHits {
				if ex.Channel == h.Channel && ex.Prefix == h.Prefix && len(ex.Payload) >= 3 && len(h.Payload) >= 3 &&
					ex.Payload[0] == h.Payload[0] && ex.Payload[1] == h.Payload[1] && ex.Payload[2] == h.Payload[2] {
					exists = true
					break
				}
			}
			if !exists {
				v.MouseHits = append(v.MouseHits, h)
			}
			if h.Channel > 0 {
				v.Cfg.Channel = h.Channel
			}
			v.SniffPrefix = uint16(h.Prefix[0]) | (uint16(h.Prefix[1]) << 8)
		}
		if msg.u.Packet != nil {
			wasLast := v.MouseSel < 0 || v.MouseSel == len(v.MousePkts)-1
			v.MousePkts = append(v.MousePkts, *msg.u.Packet)
			if len(v.MousePkts) > 100 {
				v.MousePkts = v.MousePkts[len(v.MousePkts)-100:]
			}
			if wasLast {
				v.MouseSel = len(v.MousePkts) - 1
			}
		}
		return m, waitG24MouseAutoCmd(msg.seq, v.MouseAutoCh), true

	case g24MouseAutoDoneMsg:
		if msg.seq == v.MouseAutoSeq {
			v.MouseAuto = false
			v.MouseAutoCxl = nil
			v.MouseAutoCh = nil
			if msg.err != nil && msg.err != context.Canceled {
				v.MouseErr = msg.err.Error()
				return m, m.setStatus("Auto scan stopped"), true
			}
		}
		return m, nil, true
	}
	return m, nil, false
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
	if v.Probing || v.JamActive || v.MouseAuto || v.MouseFind || v.MouseCapturing {
		return m, nil
	}
	v.StopScan()
	start, end := v.EffectiveScanRange()
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan g24ScanUpdate, 4)
	v.ScanCancel = cancel
	v.ScanCh = ch
	v.Scanning = true
	v.ScanErr = ""
	v.ScanHits = nil
	v.ScanCycle = 0
	v.ScanStartCh = start
	v.ScanEndCh = end
	if !v.ScanCursorSet || v.ScanCursorCh < start || v.ScanCursorCh > end {
		v.ScanCursorCh = (start + end) / 2
		v.ScanCursorSet = true
	}
	seq := v.ScanSeq
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("Sweeping %d-%d MHz (%s)...", 2400+start, 2400+end, v.ScanZoomLabel())),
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
	ch := make(chan g24JamUpdate, 8)
	v.JamSeq++
	v.JamActive = true
	v.JamCxl = cancel
	v.JamCh = ch
	v.JamSent = 0
	v.JamStart = time.Now()
	v.JamErr = ""
	pass := v.JamSequence()
	if len(pass) == 0 {
		pass = []int{v.EffectiveJamCh()}
	}
	v.JamPassLen = len(pass)
	v.JamCurCh = pass[0]
	cfg := v.Cfg
	cfg.Power = v.JamPower()
	hopUS := v.JamHopUS()
	opts := g24JamRunOpts{
		Mode:  v.JamMode,
		Pass:  pass,
		CalCh: v.EffectiveJamCalCh(),
		HopUS: hopUS,
	}
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("2.4G Jam %s %s %s", subghz.JamModeName(v.JamMode), cfg.Power, subghz.FormatHopUS(hopUS))),
		runG24JamCmd(ctx, v.JamSeq, v.newBus(), cfg, opts, ch),
		waitG24JamCmd(v.JamSeq, ch),
	)
}

func (m AppModel) startG24MouseAuto() (AppModel, tea.Cmd) {
	v := &m.G24GHz
	if v.AnyActive() || v.Probing {
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan subghz.MouseAutoUpdate, 32)
	v.MouseAutoSeq++
	v.MouseAuto = true
	v.MouseShowHits = false
	v.MouseShowPkts = false
	v.MouseAutoCxl = cancel
	v.MouseAutoCh = ch
	v.MouseAutoCycle = 1
	v.MouseAutoCurCh = clampInt(v.Cfg.Channel, 2, 83)
	v.MouseAutoPrefix = v.SniffPrefix
	v.MouseErr = ""
	v.MouseMsg = ""
	return m, tea.Batch(
		m.setStatus("MouseJack auto scan ch2-83..."),
		runG24MouseAutoCmd(ctx, v.MouseAutoSeq, v.newBus(), v.Cfg.Rate, v.SniffPrefix, ch),
		waitG24MouseAutoCmd(v.MouseAutoSeq, ch),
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
	v.MouseShowHits = false
	v.MouseShowPkts = false
	v.MouseCxl = cancel
	v.MouseCh = ch
	v.MouseHits = nil
	v.MouseHitSel = 0
	v.MouseErr = ""
	v.MouseMsg = ""
	v.MouseScanAddr = 0
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("Finding prefixes ch%d...", v.Cfg.Channel)),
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
	v.MouseShowHits = false
	v.MouseShowPkts = true
	v.SniffCxl = cancel
	v.SniffCh = ch
	v.MousePkts = nil
	v.MouseSel = -1
	v.MouseErr = ""
	v.MouseMsg = ""
	return m, tea.Batch(
		m.setStatus(fmt.Sprintf("HID capture ch%d %04X", v.Cfg.Channel, v.SniffPrefix)),
		runG24SniffCmd(ctx, v.SniffSeq, v.newBus(), v.Cfg.Channel, v.SniffPrefix, v.Cfg.Rate, ch),
		waitG24SniffCmd(v.SniffSeq, ch),
	)
}

func parseG24ChannelInput(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	val, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("Enter ch 0-125 or MHz 2400-2525")
	}
	if val >= 2400 && val <= 2525 {
		return val - 2400, nil
	}
	if val >= 0 && val <= 125 {
		return val, nil
	}
	return 0, fmt.Errorf("Must be ch 0-125 or 2400-2525 MHz")
}

func (m AppModel) handleG24TextKey(k string, msg tea.KeyMsg) (AppModel, tea.Cmd) {
	v := &m.G24GHz
	switch k {
	case "esc":
		v.EditKind = g24EditNone
		v.PromptErr = ""
		return m, nil
	case "backspace", "ctrl+h":
		if len(v.PromptInput) > 0 {
			_, sz := utf8.DecodeLastRuneInString(v.PromptInput)
			v.PromptInput = v.PromptInput[:len(v.PromptInput)-sz]
			v.PromptErr = ""
		}
		return m, nil
	case "enter":
		switch v.EditKind {
		case g24EditMouseCh, g24EditJamCh, g24EditJamStart, g24EditJamEnd, g24EditJamListItem:
			ch, err := parseG24ChannelInput(v.PromptInput)
			if err != nil {
				v.PromptErr = err.Error()
				return m, nil
			}
			switch v.EditKind {
			case g24EditJamCh:
				v.JamSpotCh = ch
				v.JamPreset = v.CustomJamPresetIndex()
			case g24EditJamStart:
				v.JamStartCh = ch
				v.JamPreset = v.CustomJamPresetIndex()
			case g24EditJamEnd:
				v.JamEndCh = ch
				v.JamPreset = v.CustomJamPresetIndex()
			case g24EditJamListItem:
				idx := v.JamListCursor - 2
				if idx >= 0 && idx < len(v.JamListChans) {
					v.JamListChans[idx] = ch
					v.JamPreset = v.CustomJamPresetIndex()
				}
			default:
				v.Cfg.Channel = ch
			}
			v.EditKind = g24EditNone
			v.PromptErr = ""
			return m, m.setStatus(fmt.Sprintf("ch%d (%d MHz)", ch, 2400+ch))

		case g24EditJamStep:
			step, err := strconv.Atoi(strings.TrimSpace(v.PromptInput))
			if err != nil || step < 1 || step > 64 {
				v.PromptErr = "Enter step 1-64"
				return m, nil
			}
			v.JamStep = step
			v.JamPreset = v.CustomJamPresetIndex()
			v.EditKind = g24EditNone
			v.PromptErr = ""
			return m, m.setStatus(fmt.Sprintf("Hop step %d ch", step))

		case g24EditJamHop:
			us, err := subghz.ParseHopUSInput(v.PromptInput)
			if err != nil {
				v.PromptErr = err.Error()
				return m, nil
			}
			v.JamHopCustomUS = us
			v.EditKind = g24EditNone
			v.PromptErr = ""
			return m, m.setStatus("Hop " + subghz.FormatHopUS(us))

		case g24EditJamCal:
			s := strings.ToLower(strings.TrimSpace(v.PromptInput))
			if s == "" || s == "auto" || s == "-1" {
				v.JamCalCh = -1
				v.EditKind = g24EditNone
				v.PromptErr = ""
				return m, m.setStatus(fmt.Sprintf("Cal auto (ch%d)", v.EffectiveJamCalCh()))
			}
			ch, err := parseG24ChannelInput(s)
			if err != nil {
				v.PromptErr = "Enter ch 0-125, MHz, or auto"
				return m, nil
			}
			v.JamCalCh = ch
			v.EditKind = g24EditNone
			v.PromptErr = ""
			return m, m.setStatus(fmt.Sprintf("Cal ch%d (%d MHz)", ch, 2400+ch))

		case g24EditJamList:
			chans, err := subghz.ParseChannelListExpr(v.PromptInput)
			if err != nil {
				v.PromptErr = err.Error()
				return m, nil
			}
			v.JamListChans = chans
			v.JamPreset = v.CustomJamPresetIndex()
			v.EditKind = g24EditNone
			v.PromptErr = ""
			return m, m.setStatus(fmt.Sprintf("List: %d channels", len(chans)))

		case g24EditJamListAdd:
			chans, err := subghz.ParseChannelListExpr(v.PromptInput)
			if err != nil {
				v.PromptErr = err.Error()
				return m, nil
			}
			v.JamListChans = append(v.JamListChans, chans...)
			v.JamPreset = v.CustomJamPresetIndex()
			v.EditKind = g24EditNone
			v.PromptErr = ""
			return m, m.setStatus(fmt.Sprintf("Added %d ch (%d total)", len(chans), len(v.JamListChans)))

		case g24EditJamPresetSave, g24EditJamPresetSaveAs:
			var np subghz.NRF24JamPreset
			if v.EditKind == g24EditJamPresetSaveAs {
				src := v.JamPresetStore.ByIndex(v.JamPresetMenuIdx)
				np = src
				np.Name = v.PromptInput
				np.BuiltIn = false
				if !src.HasOpts {
					np.Order = v.JamOrder
					np.HopUS = v.JamHopUS()
					np.CalCh = v.JamCalCh
					np.Rate = int(v.Cfg.Rate)
					np.Power = v.JamPowerIdx
					np.HasOpts = true
				}
			} else {
				np = v.SnapshotJamPreset(v.PromptInput, "")
			}
			idx, err := v.JamPresetStore.Create(np)
			if err != nil {
				v.PromptErr = err.Error()
				return m, nil
			}
			if err := v.SaveJamPresetStore(); err != nil {
				v.PromptErr = err.Error()
				return m, nil
			}
			v.ApplyJamPreset(idx)
			v.JamPresetsCursor = idx + 1
			v.JamShowPresetMenu = false
			v.EditKind = g24EditNone
			v.PromptErr = ""
			return m, m.setStatus("Saved preset: " + v.JamPresetDef().Name)

		case g24EditJamPresetRename:
			oldIdx := v.JamPresetMenuIdx
			if err := v.JamPresetStore.Rename(oldIdx, v.PromptInput); err != nil {
				v.PromptErr = err.Error()
				return m, nil
			}
			if err := v.SaveJamPresetStore(); err != nil {
				v.PromptErr = err.Error()
				return m, nil
			}
			v.EditKind = g24EditNone
			v.PromptErr = ""
			return m, m.setStatus("Renamed -> " + v.JamPresetStore.ByIndex(oldIdx).Name)

		case g24EditMousePrefix:
			s := strings.TrimSpace(strings.TrimPrefix(strings.ToUpper(v.PromptInput), "0X"))
			val, err := strconv.ParseUint(s, 16, 16)
			if err != nil || s == "" {
				v.PromptErr = "Enter 1-4 hex digits (e.g. 00AA)"
				return m, nil
			}
			v.SniffPrefix = uint16(val)
			v.EditKind = g24EditNone
			v.PromptErr = ""
			return m, m.setStatus(fmt.Sprintf("Prefix %04X", v.SniffPrefix))
		}
	}
	if len(msg.Runes) > 0 {
		for _, r := range msg.Runes {
			switch v.EditKind {
			case g24EditMousePrefix:
				isHex := (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
				if isHex && len(v.PromptInput) < 4 {
					v.PromptInput += strings.ToUpper(string(r))
				}
			case g24EditJamList, g24EditJamListAdd:
				ok := (r >= '0' && r <= '9') || r == ',' || r == '-' || r == '/' || r == ' '
				if ok && len(v.PromptInput) < 64 {
					v.PromptInput += string(r)
				}
			case g24EditJamPresetSave, g24EditJamPresetSaveAs, g24EditJamPresetRename:
				if r >= ' ' && r != 0x7f && len([]rune(v.PromptInput)) < 24 {
					v.PromptInput += string(r)
				}
			case g24EditJamHop:
				ok := (r >= '0' && r <= '9') || r == '.' || r == 'm' || r == 'u' || r == 's' || r == 'M' || r == 'U' || r == 'S'
				if ok && len(v.PromptInput) < 12 {
					v.PromptInput += string(r)
				}
			case g24EditJamCal:
				ok := (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '-'
				if ok && len(v.PromptInput) < 8 {
					v.PromptInput += string(r)
				}
			case g24EditJamStep:
				if r >= '0' && r <= '9' && len(v.PromptInput) < 2 {
					v.PromptInput += string(r)
				}
			default:
				if r >= '0' && r <= '9' && len(v.PromptInput) < 6 {
					v.PromptInput += string(r)
				}
			}
		}
		v.PromptErr = ""
	}
	return m, nil
}

func (m AppModel) handleG24Key(k string) (tea.Model, tea.Cmd) {
	tab := G24Tab(m.ActiveTabs[View24GHz])
	v := &m.G24GHz
	switch tab {
	case G24TabSpec:
		paneCols := func() int {
			w, mainW, _ := m.dimensions()
			if v.ScanFull {
				return max(8, w)
			}
			return max(8, mainW)
		}
		switch {
		case m.isLeft(k) || k == "a":
			v.MoveSpecCursorCols(-1, paneCols())
			return m, nil
		case m.isRight(k) || k == "d":
			v.MoveSpecCursorCols(1, paneCols())
			return m, nil
		case m.isUp(k) || k == "w":
			v.MoveSpecCursorCols(-5, paneCols())
			return m, nil
		case m.isDown(k) || k == "s":
			v.MoveSpecCursorCols(5, paneCols())
			return m, nil
		case k == "enter":
			ch := v.CaptureSelectedCh()
			m.ActiveTabs[View24GHz] = int(G24TabMouse)
			return m, m.setStatus(fmt.Sprintf("Selected ch%d (%d MHz)", ch, 2400+ch))
		case k == " ":
			if v.Scanning {
				v.StopScan()
				return m, m.setStatus("Sweep paused")
			}
			return m.startG24Scan()
		case k == "m":
			v.ToggleSpecView()
			modeName := "Bars"
			if v.ScanView == subSpecViewWaterfall {
				modeName = "Waterfall"
			}
			return m, tea.Batch(m.setStatus("View: "+modeName), m.resetMarquee())
		case k == "f":
			if v.ScanView != subSpecViewWaterfall {
				v.ScanView = subSpecViewWaterfall
				v.ScanFull = len(v.ScanHits) > 0 || v.Scanning
			} else {
				v.ToggleSpecFullscreen()
			}
			return m, m.resetMarquee()
		case k == "z" || k == "+" || k == "=":
			if v.SetSpecZoom(1) {
				next, cmd := m.startG24Scan()
				return next, tea.Batch(cmd, m.setStatus("Zoom "+v.ScanZoomLabel()))
			}
			return m, m.setStatus("Zoom " + v.ScanZoomLabel())
		case k == "x" || k == "-" || k == "_":
			if v.SetSpecZoom(-1) {
				next, cmd := m.startG24Scan()
				return next, tea.Batch(cmd, m.setStatus("Zoom "+v.ScanZoomLabel()))
			}
			return m, m.setStatus("Zoom " + v.ScanZoomLabel())
		case k == "c":
			v.ScanContrast = (v.ScanContrast + 1) % 3
			return m, m.setStatus("Contrast " + radioContrastName(v.ScanContrast))
		case k == "p":
			v.StopScan()
			v.ScanPreset = (v.ScanPreset + 1) % len(subghz.NRF24BandPresets)
			v.ScanZoom = 0
			v.ScanFull = false
			v.ScanHits = nil
			v.ScanWaterfall = nil
			v.ScanCursor = 0
			v.ScanCursorCh = 0
			v.ScanCursorSet = false
			v.ScanPendingFocusCh = 0
			v.ScanPendingFocusSet = false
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
			return m.startG24Probe()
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
		if v.MouseAuto {
			switch {
			case k == "esc":
				v.StopAll()
				return m, m.setStatus("Auto scan stopped")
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
		if v.MouseFind {
			if k == "esc" {
				v.StopAll()
				return m, m.setStatus("Address find stopped")
			}
			return m, nil
		}
		if v.MouseShowHits && len(v.MouseHits) > 0 {
			switch {
			case m.isUp(k) && v.MouseHitSel > 0:
				v.MouseHitSel--
			case m.isDown(k) && v.MouseHitSel < len(v.MouseHits)-1:
				v.MouseHitSel++
			case k == "enter" || k == " ":
				hit := v.MouseHits[clampInt(v.MouseHitSel, 0, len(v.MouseHits)-1)]
				v.SniffPrefix = uint16(hit.Prefix[0]) | (uint16(hit.Prefix[1]) << 8)
				v.MouseShowHits = false
				return m.startG24MouseCapture()
			}
			return m, nil
		}
		if v.MouseCapturing || v.MouseShowPkts {
			switch {
			case k == "esc":
				if v.MouseCapturing {
					v.StopAll()
					return m, m.setStatus("HID capture stopped")
				}
				v.MouseShowPkts = false
			case (k == "enter" || k == " ") && len(v.MousePkts) > 0:
				if v.MouseSel < 0 {
					v.MouseSel = len(v.MousePkts) - 1
				}
				v.MouseConfirm = true
			case k == "x" && !v.MouseCapturing:
				v.MousePkts = nil
				v.MouseSel = -1
				v.MouseShowPkts = false
			case m.isUp(k) && v.MouseSel > 0:
				v.MouseSel--
			case m.isDown(k) && v.MouseSel < len(v.MousePkts)-1:
				v.MouseSel++
			}
			return m, nil
		}

		// Idle MouseJack form (rows: 0=Auto, 1=Find, 2=Capture, 3=Channel, 4=Prefix, 5=Rate, [6=Replay/Found])
		mouseRows := 6
		if len(v.MousePkts) > 0 || len(v.MouseHits) > 0 {
			mouseRows = 7
		}
		switch {
		case m.isUp(k):
			v.MouseCursor = (v.MouseCursor - 1 + mouseRows) % mouseRows
		case m.isDown(k):
			v.MouseCursor = (v.MouseCursor + 1) % mouseRows
		case m.isLeft(k):
			m.adjustG24Mouse(-1)
		case m.isRight(k):
			m.adjustG24Mouse(1)
		case k == "a":
			return m.startG24MouseAuto()
		case k == "f":
			return m.startG24Find()
		case k == "c" || k == " ":
			return m.startG24MouseCapture()
		case k == "r":
			return m.startG24Probe()
		case k == "enter":
			switch v.MouseCursor {
			case 0:
				return m.startG24MouseAuto()
			case 1:
				return m.startG24Find()
			case 2:
				return m.startG24MouseCapture()
			case 3:
				v.BeginEdit(g24EditMouseCh)
			case 4:
				v.BeginEdit(g24EditMousePrefix)
			case 5:
				m.adjustG24Mouse(1)
			case 6:
				if len(v.MousePkts) > 0 {
					v.MouseShowPkts = true
					if v.MouseSel < 0 {
						v.MouseSel = len(v.MousePkts) - 1
					}
				} else if len(v.MouseHits) > 0 {
					v.MouseShowHits = true
					v.MouseHitSel = 0
				}
			}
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
		if v.JamPresetDeleteIdx >= 0 {
			switch k {
			case "y", "enter", " ":
				delIdx := v.JamPresetDeleteIdx
				name, err := v.JamPresetStore.Delete(delIdx)
				if err != nil {
					v.JamPresetDeleteIdx = -1
					return m, m.setStatus(err.Error())
				}
				_ = v.SaveJamPresetStore()
				v.JamPresetDeleteIdx = -1
				v.JamShowPresetMenu = false
				if v.JamPreset == delIdx {
					v.JamPreset = v.CustomJamPresetIndex()
				} else if v.JamPreset > delIdx {
					v.JamPreset--
				}
				v.JamPresetsCursor = clampInt(v.JamPresetsCursor, 0, len(v.AllJamPresets()))
				return m, m.setStatus("Deleted preset: " + name)
			case "n", "esc":
				v.JamPresetDeleteIdx = -1
			}
			return m, nil
		}
		if v.JamShowPresetMenu {
			target := v.JamPresetStore.ByIndex(v.JamPresetMenuIdx)
			actions := v.presetMenuActions(target)
			n := len(actions)
			v.JamPresetMenuCur = clampInt(v.JamPresetMenuCur, 0, n-1)
			switch {
			case m.isUp(k):
				v.JamPresetMenuCur = (v.JamPresetMenuCur - 1 + n) % n
			case m.isDown(k):
				v.JamPresetMenuCur = (v.JamPresetMenuCur + 1) % n
			case m.isLeft(k):
				v.JamShowPresetMenu = false
			case k == "enter":
				switch actions[v.JamPresetMenuCur].id {
				case "load":
					v.ApplyJamPreset(v.JamPresetMenuIdx)
					v.JamCursor = clampInt(v.JamCursor, 0, len(v.jamRowKinds())-1)
					v.JamShowPresetMenu = false
					v.JamShowPresets = false
					return m, m.setStatus("Preset: " + v.JamPresetDef().Name)
				case "update":
					np := v.SnapshotJamPreset(target.Name, target.Note)
					if err := v.JamPresetStore.Update(v.JamPresetMenuIdx, np); err != nil {
						return m, m.setStatus(err.Error())
					}
					if err := v.SaveJamPresetStore(); err != nil {
						return m, m.setStatus(err.Error())
					}
					v.JamPreset = v.JamPresetMenuIdx
					v.JamShowPresetMenu = false
					return m, m.setStatus("Updated preset: " + target.Name)
				case "rename":
					v.BeginEdit(g24EditJamPresetRename)
				case "copy":
					v.BeginEdit(g24EditJamPresetSaveAs)
				case "delete":
					v.JamPresetDeleteIdx = v.JamPresetMenuIdx
				}
			}
			return m, nil
		}
		if v.JamShowPresets {
			all := v.AllJamPresets()
			total := 1 + len(all)
			v.JamPresetsCursor = clampInt(v.JamPresetsCursor, 0, total-1)
			switch {
			case m.isUp(k):
				v.JamPresetsCursor = (v.JamPresetsCursor - 1 + total) % total
			case m.isDown(k):
				v.JamPresetsCursor = (v.JamPresetsCursor + 1) % total
			case m.isRight(k) && v.JamPresetsCursor >= 1:
				v.JamPresetMenuIdx = v.JamPresetsCursor - 1
				v.JamPresetMenuCur = 0
				v.JamShowPresetMenu = true
			case k == "enter":
				if v.JamPresetsCursor == 0 {
					v.BeginEdit(g24EditJamPresetSave)
				} else {
					v.ApplyJamPreset(v.JamPresetsCursor - 1)
					v.JamCursor = clampInt(v.JamCursor, 0, len(v.jamRowKinds())-1)
					v.JamShowPresets = false
					return m, m.setStatus("Preset: " + v.JamPresetDef().Name)
				}
			case k == "u" && v.JamPresetsCursor >= 1:
				idx := v.JamPresetsCursor - 1
				target := all[idx]
				if target.BuiltIn {
					return m, m.setStatus("Built-in read-only; use + Save new")
				}
				np := v.SnapshotJamPreset(target.Name, target.Note)
				if err := v.JamPresetStore.Update(idx, np); err != nil {
					return m, m.setStatus(err.Error())
				}
				if err := v.SaveJamPresetStore(); err != nil {
					return m, m.setStatus(err.Error())
				}
				v.JamPreset = idx
				return m, m.setStatus("Updated preset: " + target.Name)
			case k == "r" && v.JamPresetsCursor >= 1:
				idx := v.JamPresetsCursor - 1
				if all[idx].BuiltIn {
					return m, m.setStatus("Built-in cannot be renamed")
				}
				v.JamPresetMenuIdx = idx
				v.BeginEdit(g24EditJamPresetRename)
			case k == "c" && v.JamPresetsCursor >= 1:
				v.JamPresetMenuIdx = v.JamPresetsCursor - 1
				v.BeginEdit(g24EditJamPresetSaveAs)
			case (k == "x" || k == "backspace" || k == "delete") && v.JamPresetsCursor >= 1:
				idx := v.JamPresetsCursor - 1
				if all[idx].BuiltIn {
					return m, m.setStatus("Built-in cannot be deleted")
				}
				v.JamPresetDeleteIdx = idx
			}
			return m, nil
		}
		if v.JamActive {
			if k == "esc" {
				v.StopJam()
				return m, m.setStatus("2.4G jammer stopped")
			}
			return m, nil
		}
		if v.JamShowList {
			total := 2 + len(v.EffectiveJamList())
			v.JamListCursor = clampInt(v.JamListCursor, 0, total-1)
			switch {
			case m.isUp(k):
				v.JamListCursor = (v.JamListCursor - 1 + total) % total
			case m.isDown(k):
				v.JamListCursor = (v.JamListCursor + 1) % total
			case m.isLeft(k) && v.JamListCursor >= 2:
				idx := v.JamListCursor - 2
				if idx >= 0 && idx < len(v.JamListChans) {
					v.JamListChans[idx] = clampInt(v.JamListChans[idx]-1, 0, 125)
					v.JamPreset = v.CustomJamPresetIndex()
				}
			case m.isRight(k) && v.JamListCursor >= 2:
				idx := v.JamListCursor - 2
				if idx >= 0 && idx < len(v.JamListChans) {
					v.JamListChans[idx] = clampInt(v.JamListChans[idx]+1, 0, 125)
					v.JamPreset = v.CustomJamPresetIndex()
				}
			case (k == "x" || k == "backspace") && v.JamListCursor >= 2:
				idx := v.JamListCursor - 2
				if len(v.JamListChans) > 1 && idx >= 0 && idx < len(v.JamListChans) {
					v.JamListChans = append(v.JamListChans[:idx], v.JamListChans[idx+1:]...)
					v.JamPreset = v.CustomJamPresetIndex()
					v.JamListCursor = clampInt(v.JamListCursor, 0, 2+len(v.JamListChans)-1)
				}
			case k == "a" || k == "+":
				v.BeginEdit(g24EditJamListAdd)
			case k == "enter":
				switch v.JamListCursor {
				case 0:
					v.BeginEdit(g24EditJamList)
				case 1:
					v.BeginEdit(g24EditJamListAdd)
				default:
					v.BeginEdit(g24EditJamListItem)
				}
			}
			return m, nil
		}

		kinds := v.jamRowKinds()
		jamRows := len(kinds)
		v.JamCursor = clampInt(v.JamCursor, 0, jamRows-1)
		switch {
		case m.isUp(k):
			v.JamCursor = (v.JamCursor - 1 + jamRows) % jamRows
		case m.isDown(k):
			v.JamCursor = (v.JamCursor + 1) % jamRows
		case m.isLeft(k):
			m.adjustG24Jam(-1)
		case m.isRight(k):
			m.adjustG24Jam(1)
		case k == "m":
			v.JamMode = (v.JamMode + 1) % subghz.JamModeCount
			v.JamCursor = clampInt(v.JamCursor, 0, len(v.jamRowKinds())-1)
		case k == "p":
			v.ApplyJamPreset(v.JamPreset + 1)
			v.JamCursor = clampInt(v.JamCursor, 0, len(v.jamRowKinds())-1)
		case k == "r":
			return m.startG24Probe()
		case k == " ":
			v.JamConfirm = true
		case k == "enter":
			switch kinds[v.JamCursor] {
			case g24JamRowAction:
				v.JamConfirm = true
			case g24JamRowFreq:
				v.BeginEdit(g24EditJamCh)
			case g24JamRowStart:
				v.BeginEdit(g24EditJamStart)
			case g24JamRowEnd:
				v.BeginEdit(g24EditJamEnd)
			case g24JamRowStep:
				v.BeginEdit(g24EditJamStep)
			case g24JamRowHop:
				v.BeginEdit(g24EditJamHop)
			case g24JamRowCal:
				v.BeginEdit(g24EditJamCal)
			case g24JamRowRange:
				v.JamShowPresets = true
				v.JamShowPresetMenu = false
				v.JamPresetDeleteIdx = -1
				v.JamPresetsCursor = clampInt(v.JamPreset+1, 0, len(v.AllJamPresets()))
			case g24JamRowChans:
				v.JamShowList = true
				v.JamListCursor = 0
			default:
				m.adjustG24Jam(1)
			}
		}
	}
	return m, nil
}

func (m *AppModel) adjustG24Mouse(delta int) {
	v := &m.G24GHz
	switch v.MouseCursor {
	case 3: // Channel
		v.Cfg.Channel = clampInt(v.Cfg.Channel+delta, 0, 125)
	case 4: // Prefix
		v.SniffPrefix = uint16((int(v.SniffPrefix) + delta) & 0xFFFF)
	case 5: // Rate
		v.Cfg.Rate = subghz.NRF24Rate((int(v.Cfg.Rate) + delta + 3) % 3)
	}
}

func (m *AppModel) adjustG24Jam(delta int) {
	v := &m.G24GHz
	kinds := v.jamRowKinds()
	if len(kinds) == 0 {
		return
	}
	v.JamCursor = clampInt(v.JamCursor, 0, len(kinds)-1)
	switch kinds[v.JamCursor] {
	case g24JamRowMode:
		n := subghz.JamModeCount
		v.JamMode = (v.JamMode + delta + n) % n
		if v.JamMode == subghz.JamWide && v.JamStep <= 1 {
			v.JamStep = 2
		}
		v.JamCursor = clampInt(v.JamCursor, 0, len(v.jamRowKinds())-1)
	case g24JamRowRange:
		v.ApplyJamPreset(v.JamPreset + delta)
		v.JamCursor = clampInt(v.JamCursor, 0, len(v.jamRowKinds())-1)
	case g24JamRowFreq:
		v.JamSpotCh = clampInt(v.EffectiveJamCh()+delta, 0, 125)
		v.JamPreset = v.CustomJamPresetIndex()
	case g24JamRowStart:
		v.JamStartCh = clampInt(v.JamStartCh+delta, 0, 125)
		v.JamPreset = v.CustomJamPresetIndex()
	case g24JamRowEnd:
		v.JamEndCh = clampInt(v.JamEndCh+delta, 0, 125)
		v.JamPreset = v.CustomJamPresetIndex()
	case g24JamRowStep:
		v.JamStep = clampInt(v.EffectiveJamStep()+delta, 1, 64)
		v.JamPreset = v.CustomJamPresetIndex()
	case g24JamRowHop:
		if v.JamHopCustomUS >= 0 {
			// Snap to nearest preset option when stepping with arrows.
			best := 0
			bestDiff := int(^uint(0) >> 1)
			for i, us := range subghz.NRF24JamHopOptionsUS {
				d := us - v.JamHopCustomUS
				if d < 0 {
					d = -d
				}
				if d < bestDiff {
					bestDiff = d
					best = i
				}
			}
			v.JamHopIdx = best
			v.JamHopCustomUS = -1
		}
		n := len(subghz.NRF24JamHopOptionsUS)
		v.JamHopIdx = clampInt(v.JamHopIdx+delta, 0, n-1)
	case g24JamRowOrder:
		n := subghz.JamOrderCount
		v.JamOrder = (v.JamOrder + delta + n) % n
	case g24JamRowCal:
		if v.JamCalCh < 0 {
			if delta > 0 {
				v.JamCalCh = v.EffectiveJamCalCh()
			} else {
				v.JamCalCh = 125
			}
		} else {
			next := v.JamCalCh + delta
			if next < 0 || next > 125 {
				v.JamCalCh = -1
			} else {
				v.JamCalCh = next
			}
		}
	case g24JamRowPower:
		v.JamPowerIdx = clampInt(v.JamPowerIdx+delta, int(subghz.NRFPowerMin), int(subghz.NRFPowerMax))
	case g24JamRowRate:
		if v.JamMode != subghz.JamWide {
			v.Cfg.Rate = subghz.NRF24Rate((int(v.Cfg.Rate) + delta + 3) % 3)
		}
	}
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
	if v.MouseAuto || v.MouseCapturing {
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
	if p.Channel > 0 {
		cfg.Channel = p.Channel
	}
	// On air, Prefix[1] is MSByte (B4), Prefix[0] is B3, Payload[0..2] are B2..B0;
	// TX_ADDR takes LSByte first: [B0, B1, B2, B3, B4].
	cfg.AddrHex = fmt.Sprintf("%02X%02X%02X%02X%02X", p.Payload[2], p.Payload[1], p.Payload[0], p.Prefix[0], p.Prefix[1])
	payload := append([]byte(nil), p.Payload[3:]...)
	return m, replayG24HIDCmd(v.newBus(), cfg, payload)
}

func (m AppModel) g24Hints() []Hint {
	v := m.G24GHz
	if v.EditKind != g24EditNone {
		return []Hint{{Key: "Ent", Desc: "set"}, {Key: "Esc", Desc: "cancel"}}
	}
	if v.JamConfirm {
		return []Hint{{Key: "y/Ent", Desc: "jam"}, {Key: "n/Esc", Desc: "cancel"}}
	}
	if v.JamPresetDeleteIdx >= 0 {
		return []Hint{{Key: "y/Ent", Desc: "del"}, {Key: "n/Esc", Desc: "cancel"}}
	}
	if v.MouseConfirm {
		return []Hint{{Key: "y/Ent", Desc: "send"}, {Key: "n/Esc", Desc: "cancel"}}
	}
	tab := G24Tab(m.ActiveTabs[View24GHz])
	switch tab {
	case G24TabSpec:
		if v.ScanFull && v.ScanView == subSpecViewWaterfall {
			return []Hint{{Key: "Ent", Desc: "sel"}, {Key: "←→", Desc: "cur"}, {Key: "z/x", Desc: "zoom"}, {Key: "f", Desc: "pane"}}
		}
		if v.Scanning {
			return []Hint{{Key: "Ent", Desc: "sel"}, {Key: "Space", Desc: "pause"}, {Key: "m", Desc: "wfall"}, {Key: "p", Desc: "pre"}, {Key: "←→", Desc: "cur"}}
		}
		return []Hint{{Key: "Ent", Desc: "sel"}, {Key: "Space", Desc: "sweep"}, {Key: "m", Desc: "wfall"}, {Key: "p", Desc: "pre"}, {Key: "←→", Desc: "cur"}}
	case G24TabMouse:
		if v.MouseAuto {
			if len(v.MousePkts) > 0 {
				return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "play"}, {Key: "Esc", Desc: "stop"}}
			}
			return []Hint{{Key: "Esc", Desc: "stop"}}
		}
		if v.MouseFind {
			return []Hint{{Key: "Esc", Desc: "stop"}}
		}
		if v.MouseShowHits {
			return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "cap"}, {Key: "Esc", Desc: "back"}}
		}
		if v.MouseCapturing || v.MouseShowPkts {
			return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "play"}, {Key: "Esc", Desc: "stop"}}
		}
		return []Hint{{Key: "a", Desc: "auto"}, {Key: "f", Desc: "find"}, {Key: "c", Desc: "cap"}, {Key: "Ent", Desc: "go"}}
	case G24TabJam:
		if v.JamShowPresetMenu {
			return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "run"}, {Key: "Esc", Desc: "back"}}
		}
		if v.JamShowPresets {
			if v.JamPresetsCursor == 0 {
				return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "save"}, {Key: "Esc", Desc: "back"}}
			}
			return []Hint{{Key: "Ent", Desc: "use"}, {Key: "→", Desc: "act"}, {Key: "u", Desc: "upd"}, {Key: "r", Desc: "ren"}, {Key: "x", Desc: "del"}}
		}
		if v.JamActive {
			return []Hint{{Key: "Esc", Desc: "stop"}}
		}
		if v.JamShowList {
			return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "ch±1"}, {Key: "Ent", Desc: "edit"}, {Key: "x", Desc: "del"}, {Key: "Esc", Desc: "back"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "set"}, {Key: "Ent", Desc: "edit/go"}, {Key: "Space", Desc: "jam"}}
	default:
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "change"}, {Key: "Esc", Desc: "tabs"}}
	}
}
