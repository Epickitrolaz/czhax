package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/nfc"
)

type nfcProbeDoneMsg struct {
	info nfc.ChipInfo
	err  error
}

type nfcReadUpdateMsg struct {
	seq int
	u   nfcReadUpdate
}

type nfcPollSeenMsg struct {
	seq   int
	entry nfc.TagLogEntry
}

type nfcPollDoneMsg struct {
	seq int
	err error
}

type nfcWriteProgressMsg struct {
	seq int
	p   nfc.ReadProgress
}

type nfcWriteDoneMsg struct {
	seq    int
	op     string
	status string
	err    error
}

type nfcMagicDoneMsg struct {
	seq   int
	uid   []byte
	magic string
	prng  string
	err   error
}

type nfcPwdDoneMsg struct {
	seq   int
	pwd   [4]byte
	pack  [2]byte
	found bool
	err   error
}

type nfcAPDUDoneMsg struct {
	seq  int
	uid  []byte
	ats  []byte
	resp []byte
	err  error
}

type nfcSaveDoneMsg struct {
	path string
	err  error
}

func probeNFCCmd(bus nfc.Bus, gainIdx int) tea.Cmd {
	return func() tea.Msg {
		info, err := nfc.Probe(bus, gainIdx)
		return nfcProbeDoneMsg{info: info, err: err}
	}
}

func runNFCReadCmd(ctx context.Context, seq int, bus nfc.Bus, gainIdx int, fullDict bool, quickLimit int, keys [][6]byte, seed *nfc.CardDump, ch chan nfcReadUpdate) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		pwdDict := nfc.EmbeddedNTAGPasswords()
		emit := func(p nfc.ReadProgress) {
			u := nfcReadUpdate{prog: p}
			select {
			case ch <- u:
			default:
				select {
				case <-ch:
				default:
				}
				select {
				case ch <- u:
				default:
				}
			}
		}

		limit := quickLimit
		if fullDict {
			limit = 0
		}
		dump, err := nfc.ReadTagSeeded(ctx, bus, gainIdx, keys, pwdDict, seed, emit, limit)

		if err == nil {
			emit(nfc.ReadProgress{
				Stage: "Done",
				Done:  1,
				Total: 1,
				Dump:  &dump,
			})
		}
		return nfcReadUpdateMsg{seq: seq, u: nfcReadUpdate{done: true, err: err, prog: nfc.ReadProgress{Dump: &dump}}}
	}
}

func waitNFCReadCmd(seq int, ch <-chan nfcReadUpdate) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return nil
		}
		return nfcReadUpdateMsg{seq: seq, u: u}
	}
}

func runNFCPollCmd(ctx context.Context, seq int, bus nfc.Bus, gainIdx int, ch chan nfc.TagLogEntry) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		err := nfc.PollTags(ctx, bus, gainIdx, func(e nfc.TagLogEntry) {
			select {
			case ch <- e:
			default:
			}
		})
		return nfcPollDoneMsg{seq: seq, err: err}
	}
}

func waitNFCPollCmd(seq int, ch <-chan nfc.TagLogEntry) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		e, ok := <-ch
		if !ok {
			return nil
		}
		return nfcPollSeenMsg{seq: seq, entry: e}
	}
}

func runNFCMagicCmd(seq int, bus nfc.Bus, gainIdx int) tea.Cmd {
	return func() tea.Msg {
		uid, magic, prng, err := nfc.ProbeMagicAndPRNG(bus, gainIdx)
		return nfcMagicDoneMsg{seq: seq, uid: uid, magic: magic, prng: prng, err: err}
	}
}

func runNFCPwdCmd(ctx context.Context, seq int, bus nfc.Bus, gainIdx int, manual *[4]byte) tea.Cmd {
	return func() tea.Msg {
		var list [][4]byte
		if manual != nil {
			list = [][4]byte{*manual}
		} else {
			list = nfc.EmbeddedNTAGPasswords()
		}
		pw, pk, ok, err := nfc.TryNTAGPasswordDict(ctx, bus, gainIdx, list)
		return nfcPwdDoneMsg{seq: seq, pwd: pw, pack: pk, found: ok, err: err}
	}
}

func runNFCAPDUCmd(seq int, bus nfc.Bus, gainIdx int, apdu []byte) tea.Cmd {
	return func() tea.Msg {
		uid, ats, resp, err := nfc.SendRawAPDU(bus, gainIdx, apdu)
		return nfcAPDUDoneMsg{seq: seq, uid: uid, ats: ats, resp: resp, err: err}
	}
}

func (m AppModel) handleNFCAsyncMsg(msg tea.Msg) (AppModel, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case nfcProbeDoneMsg:
		m.NFC.Probing = false
		if msg.err != nil {
			m.NFC.ProbeOK = false
			m.NFC.ProbeErr = msg.err.Error()
			m.NFC.ToolErr = msg.err.Error()
			return m, m.setStatus("NFC probe failed"), true
		}
		m.NFC.ProbeOK = true
		m.NFC.ProbeErr = ""
		m.NFC.ReadErr = ""
		m.NFC.ToolErr = ""
		m.NFC.Chip = msg.info
		m.NFC.ToolStatus = fmt.Sprintf("%s @0x%02X", msg.info.Name, msg.info.Addr)
		return m, m.setStatus("NFC ready: " + msg.info.Name), true

	case nfcReadUpdateMsg:
		if msg.seq != m.NFC.ReadSeq {
			return m, nil, true
		}
		if msg.u.done {
			m.NFC.Reading = false
			m.NFC.ReadCancel = nil
			if msg.u.err != nil {
				m.NFC.ReadErr = msg.u.err.Error()
				return m, m.setStatus("NFC read: " + msg.u.err.Error()), true
			}
			if msg.u.prog.Dump != nil {
				d := *msg.u.prog.Dump
				m.NFC.LastDump = &d
				m.NFC.InspectDump = &d
				m.NFC.InspectFromTab = NFCTabRead
				m.NFC.Inspecting = true
				m.NFC.InspectPage = nfcPageInfo
				m.NFC.InspectScroll = 0
				m.NFC.InspectSector = 0
				m.NFC.InspectInSec = false
				m.NFC.ReadErr = ""
				m.NFC.ProbeErr = ""
				m.NFC.ProbeOK = true
				return m, m.setStatus("Read " + d.UIDHex("")), true
			}
			return m, nil, true
		}
		m.NFC.ReadProgress = msg.u.prog
		if msg.u.prog.Stage != "" {
			m.NFC.ReadStage = msg.u.prog.Stage
		}
		if m.NFC.ReadTagSummary == "" && msg.u.prog.NumSectors > 0 && msg.u.prog.Message != "" && !strings.HasPrefix(msg.u.prog.Message, "Key ") {
			m.NFC.ReadTagSummary = msg.u.prog.Message
		}
		if msg.u.prog.Message != "" {
			m.NFC.ReadMsg = msg.u.prog.Message
		}
		return m, waitNFCReadCmd(msg.seq, m.NFC.ReadCh), true

	case nfcPollSeenMsg:
		if msg.seq != m.NFC.PollSeq || !m.NFC.Polling {
			return m, nil, true
		}
		m.NFC.ProbeOK = true
		m.NFC.ProbeErr = ""
		m.NFC.ReadErr = ""
		uidStr := nfc.FormatHex(msg.entry.UID, "")
		found := false
		for i := range m.NFC.PollLog {
			if nfc.FormatHex(m.NFC.PollLog[i].UID, "") == uidStr {
				m.NFC.PollLog[i].Count++
				m.NFC.PollLog[i].Time = msg.entry.Time
				found = true
				break
			}
		}
		if !found {
			m.NFC.PollLog = append([]nfc.TagLogEntry{msg.entry}, m.NFC.PollLog...)
			if len(m.NFC.PollLog) > 64 {
				m.NFC.PollLog = m.NFC.PollLog[:64]
			}
		}
		return m, waitNFCPollCmd(msg.seq, m.NFC.PollCh), true

	case nfcPollDoneMsg:
		if msg.seq != m.NFC.PollSeq {
			return m, nil, true
		}
		m.NFC.Polling = false
		m.NFC.PollCancel = nil
		if msg.err != nil {
			m.NFC.ReadErr = msg.err.Error()
			return m, m.setStatus("Poll error"), true
		}
		return m, nil, true

	case nfcWriteProgressMsg:
		if msg.seq != m.NFC.WriteSeq {
			return m, nil, true
		}
		m.NFC.WriteProg = msg.p
		if msg.p.Stage != "" {
			m.NFC.WriteStatus = fmt.Sprintf("%s %d/%d", msg.p.Stage, msg.p.Done, msg.p.Total)
		}
		return m, waitNFCWriteCmd(msg.seq, m.NFC.WriteCh), true

	case nfcWriteDoneMsg:
		if msg.seq != m.NFC.WriteSeq {
			return m, nil, true
		}
		m.NFC.Writing = false
		m.NFC.WriteCancel = nil
		if msg.err != nil {
			m.NFC.WriteErr = msg.err.Error()
			m.NFC.WriteStatus = ""
			return m, m.setStatus("NFC write failed"), true
		}
		m.NFC.ProbeOK = true
		m.NFC.ProbeErr = ""
		m.NFC.WriteErr = ""
		m.NFC.WriteStatus = msg.status
		return m, m.setStatus(msg.status), true

	case nfcMagicDoneMsg:
		if msg.seq != m.NFC.ToolSeq {
			return m, nil, true
		}
		m.NFC.ToolRunning = false
		if msg.err != nil {
			m.NFC.ToolErr = msg.err.Error()
			return m, m.setStatus("Magic probe failed"), true
		}
		m.NFC.ProbeOK = true
		m.NFC.ProbeErr = ""
		m.NFC.ToolErr = ""
		m.NFC.LastMagic = msg.magic
		if msg.prng != "" {
			m.NFC.LastPRNG = msg.prng
		}
		m.NFC.ToolStatus = fmt.Sprintf("%s · %s (PRNG:%s)", nfc.FormatHex(msg.uid, ""), msg.magic, msg.prng)
		return m, m.setStatus(msg.magic + " / " + msg.prng), true

	case nfcPwdDoneMsg:
		if msg.seq != m.NFC.ToolSeq {
			return m, nil, true
		}
		m.NFC.ToolRunning = false
		if msg.err != nil {
			m.NFC.ToolErr = msg.err.Error()
			return m, m.setStatus("PWD auth failed"), true
		}
		m.NFC.ProbeOK = true
		m.NFC.ProbeErr = ""
		m.NFC.ToolErr = ""
		if msg.found {
			m.NFC.ToolStatus = fmt.Sprintf("PWD=%s PACK=%s", nfc.FormatHex(msg.pwd[:], ""), nfc.FormatHex(msg.pack[:], ""))
			return m, m.setStatus("NTAG PWD found: " + nfc.FormatHex(msg.pwd[:], "")), true
		}
		m.NFC.ToolStatus = "No password matched"
		return m, m.setStatus("NTAG password not matched"), true

	case nfcAPDUDoneMsg:
		if msg.seq != m.NFC.ToolSeq {
			return m, nil, true
		}
		m.NFC.APDUBusy = false
		if msg.err != nil {
			m.NFC.APDUErr = msg.err.Error()
			return m, m.setStatus("APDU failed"), true
		}
		m.NFC.ProbeOK = true
		m.NFC.ProbeErr = ""
		m.NFC.ToolErr = ""
		m.NFC.APDUErr = ""
		m.NFC.APDUUID = nfc.FormatHex(msg.uid, " ")
		m.NFC.APDUSW = nfc.DescribeSW12(msg.resp)
		m.NFC.APDURespHex = nfc.FormatHex(msg.resp, " ")
		m.NFC.APDUScroll = 0
		return m, m.setStatus("APDU: " + m.NFC.APDUSW), true

	case nfcSaveDoneMsg:
		if msg.err != nil {
			return m, m.setStatus("NFC save failed: " + msg.err.Error()), true
		}
		m.NFC.ReloadSaved()
		return m, m.setStatus("Saved " + filepath.Base(msg.path)), true
	}
	return m, nil, false
}

func waitNFCWriteCmd(seq int, ch <-chan nfc.ReadProgress) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		p, ok := <-ch
		if !ok {
			return nil
		}
		return nfcWriteProgressMsg{seq: seq, p: p}
	}
}

func (m *AppModel) startNFCRead(fullDict bool) tea.Cmd {
	return m.startNFCReadSeeded(fullDict, nil)
}

func (m *AppModel) startNFCReadSeeded(fullDict bool, seed *nfc.CardDump) tea.Cmd {
	m.NFC.StopPoll()
	m.NFC.StopRead()
	m.NFC.Inspecting = false
	m.NFC.InspectRescan = false
	m.NFC.ReadSeq++
	seq := m.NFC.ReadSeq
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan nfcReadUpdate, 16)
	m.NFC.Reading = true
	m.NFC.ReadCancel = cancel
	m.NFC.ReadCh = ch
	m.NFC.ReadErr = ""
	m.NFC.ReadProgress = nfc.ReadProgress{}
	if fullDict {
		m.NFC.ReadStage = "Dict"
		m.NFC.ReadMsg = "Starting dictionary..."
	} else {
		m.NFC.ReadStage = "Read"
		m.NFC.ReadMsg = "Polling field..."
	}
	m.NFC.ReadTagSummary = ""
	kl := m.NFC.ActiveKeyList()
	keys := kl.Keys
	quickLimit := 0
	if !fullDict {
		if kl.Custom || kl.Name == "All Custom" {
			quickLimit = 0 // Run 100% of custom key list without truncation
		} else if kl.Name == "All (User+Built-in)" {
			quickLimit = m.NFC.DictStats.AllUserKeys + 16
		} else {
			quickLimit = 16
		}
	}
	return tea.Batch(
		runNFCReadCmd(ctx, seq, m.NFC.BusFactory(), m.NFC.RxGainIdx, fullDict, quickLimit, keys, seed, ch),
		waitNFCReadCmd(seq, ch),
	)
}

func (m *AppModel) startNFCPoll() tea.Cmd {
	m.NFC.StopRead()
	m.NFC.StopPoll()
	m.NFC.Inspecting = false
	m.NFC.PollSeq++
	seq := m.NFC.PollSeq
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan nfc.TagLogEntry, 16)
	m.NFC.Polling = true
	m.NFC.PollCancel = cancel
	m.NFC.PollCh = ch
	m.NFC.ReadErr = ""
	return tea.Batch(
		runNFCPollCmd(ctx, seq, m.NFC.BusFactory(), m.NFC.RxGainIdx, ch),
		waitNFCPollCmd(seq, ch),
	)
}

func (m AppModel) handleNFCKey(k string) (tea.Model, tea.Cmd) {
	tab := NFCTab(m.ActiveTabs[ViewNFC])

	if m.NFC.CompareOpen {
		return m.handleNFCCompareKey(k)
	}
	if m.NFC.DictMgrOpen {
		return m.handleNFCDictManagerKey(k)
	}
	if m.NFC.Inspecting && m.NFC.InspectDump != nil {
		return m.handleNFCInspectKey(k)
	}

	switch tab {
	case NFCTabSaved:
		if m.NFC.SavedDelete {
			switch k {
			case "y", "enter":
				if len(m.NFC.Files) > 0 {
					cur := clampIndex(m.NFC.SavedCursor, len(m.NFC.Files))
					p := m.NFC.Files[cur].Path
					m.NFC.SavedDelete = false
					if err := nfc.DeleteNFCFile(p); err != nil {
						return m, m.setStatus("Delete failed: " + err.Error())
					}
					m.NFC.ReloadSaved()
					return m, m.setStatus("Deleted " + filepath.Base(p))
				}
				m.NFC.SavedDelete = false
				return m, nil
			case "n", "esc":
				m.NFC.SavedDelete = false
				return m, nil
			}
			return m, nil
		}
		switch {
		case m.isUp(k):
			if len(m.NFC.Files) > 0 {
				m.NFC.SavedCursor = (m.NFC.SavedCursor - 1 + len(m.NFC.Files)) % len(m.NFC.Files)
			}
		case m.isDown(k):
			if len(m.NFC.Files) > 0 {
				m.NFC.SavedCursor = (m.NFC.SavedCursor + 1) % len(m.NFC.Files)
			}
		case k == "r":
			m.NFC.ReloadSaved()
			return m, m.setStatus("Refreshed NFC files")
		case k == "x":
			if len(m.NFC.Files) > 0 {
				m.NFC.SavedDelete = true
			}
		case k == "v":
			if len(m.NFC.Files) > 0 {
				m.NFC.openCompareSetup(NFCTabSaved, clampIndex(m.NFC.SavedCursor, len(m.NFC.Files)))
			}
		case k == "c":
			if len(m.NFC.Files) > 0 {
				m.NFC.WriteCloneIdx = clampIndex(m.NFC.SavedCursor, len(m.NFC.Files))
				m.ActiveTabs[ViewNFC] = int(NFCTabWrite)
				m.NFC.WriteCursor = 5 // Start Clone
				return m, m.setStatus("Selected for clone")
			}
		case k == "enter":
			if len(m.NFC.Files) > 0 {
				d := m.NFC.Files[clampIndex(m.NFC.SavedCursor, len(m.NFC.Files))]
				m.NFC.InspectDump = &d
				m.NFC.InspectFromTab = NFCTabSaved
				m.NFC.Inspecting = true
				m.NFC.InspectPage = nfcPageInfo
				m.NFC.InspectScroll = 0
				m.NFC.InspectSector = 0
				m.NFC.InspectInSec = false
			}
		}
		return m, nil

	case NFCTabWrite:
		return m.handleNFCWriteKey(k)

	case NFCTabTools:
		return m.handleNFCToolsKey(k)

	default: // NFCTabRead
		if m.NFC.Polling {
			switch {
			case k == " " || k == "esc":
				m.NFC.StopPoll()
				return m, m.setStatus("Poll stopped")
			case m.isUp(k) && len(m.NFC.PollLog) > 0:
				m.NFC.PollCursor = (m.NFC.PollCursor - 1 + len(m.NFC.PollLog)) % len(m.NFC.PollLog)
			case m.isDown(k) && len(m.NFC.PollLog) > 0:
				m.NFC.PollCursor = (m.NFC.PollCursor + 1) % len(m.NFC.PollLog)
			case k == "enter":
				return m, m.startNFCRead(false)
			}
			return m, nil
		}
		if m.NFC.Reading {
			if k == " " || k == "esc" {
				m.NFC.StopRead()
				return m, m.setStatus("NFC read stopped")
			}
			return m, nil
		}
		items := m.NFC.readMenuItems()
		switch {
		case m.isUp(k):
			m.NFC.ReadCursor = (m.NFC.ReadCursor - 1 + len(items)) % len(items)
		case m.isDown(k):
			m.NFC.ReadCursor = (m.NFC.ReadCursor + 1) % len(items)
		case m.isLeft(k):
			it := items[clampIndex(m.NFC.ReadCursor, len(items))]
			if it.id == "keylist" {
				m.NFC.cycleKeyList(-1)
				return m, m.setStatus("List: " + m.NFC.ActiveKeyList().Name)
			}
		case m.isRight(k):
			it := items[clampIndex(m.NFC.ReadCursor, len(items))]
			if it.id == "keylist" {
				m.NFC.cycleKeyList(1)
				return m, m.setStatus("List: " + m.NFC.ActiveKeyList().Name)
			}
		case k == "r":
			m.NFC.ReloadSaved()
			m.NFC.Probing = true
			return m, probeNFCCmd(m.NFC.BusFactory(), m.NFC.RxGainIdx)
		case k == " ":
			return m, m.startNFCRead(false)
		case k == "e":
			if m.NFC.LastDump != nil {
				m.Save.BeginNFC(m.NFC.Dir, *m.NFC.LastDump)
			}
		case k == "o":
			if m.NFC.LastDump != nil {
				m.Save.BeginNFCJSON(m.NFC.Dir, *m.NFC.LastDump)
			}
		case k == "enter":
			it := items[clampIndex(m.NFC.ReadCursor, len(items))]
			switch it.id {
			case "inspect":
				if m.NFC.LastDump != nil {
					d := *m.NFC.LastDump
					m.NFC.InspectDump = &d
					m.NFC.InspectFromTab = NFCTabRead
					m.NFC.Inspecting = true
					m.NFC.InspectPage = nfcPageInfo
					m.NFC.InspectScroll = 0
					m.NFC.InspectSector = 0
					m.NFC.InspectInSec = false
				}
			case "read":
				return m, m.startNFCRead(false)
			case "dict":
				return m, m.startNFCRead(true)
			case "keylist":
				m.NFC.ReloadSaved()
				m.NFC.DictMgrOpen = true
				m.NFC.DictMgrFromTab = NFCTabRead
				m.NFC.DictMgrCursor = 0
			case "poll":
				return m, m.startNFCPoll()
			case "save":
				if m.NFC.LastDump != nil {
					m.Save.BeginNFC(m.NFC.Dir, *m.NFC.LastDump)
				}
			case "json":
				if m.NFC.LastDump != nil {
					m.Save.BeginNFCJSON(m.NFC.Dir, *m.NFC.LastDump)
				}
			case "probe":
				m.NFC.Probing = true
				return m, probeNFCCmd(m.NFC.BusFactory(), m.NFC.RxGainIdx)
			}
		}
		return m, nil
	}
}

func (m AppModel) handleNFCInspectKey(k string) (tea.Model, tea.Cmd) {
	d := *m.NFC.InspectDump
	pages := m.NFC.inspectorPages(d)
	page := pages[clampIndex(int(m.NFC.InspectPage), len(pages))]

	if m.NFC.InspectRescan {
		total := len(m.NFC.KeyLists) + 1
		switch {
		case m.isUp(k):
			m.NFC.InspectRescanCur = (m.NFC.InspectRescanCur - 1 + total) % total
		case m.isDown(k):
			m.NFC.InspectRescanCur = (m.NFC.InspectRescanCur + 1) % total
		case m.isLeft(k) || m.isRight(k):
			if m.NFC.InspectRescanCur == 0 {
				m.NFC.InspectRescanKeep = !m.NFC.InspectRescanKeep
			}
		case k == "r":
			m.NFC.ReloadSaved()
			return m, m.setStatus("Reloaded dictionaries")
		case k == "enter" || k == " ":
			if m.NFC.InspectRescanCur == 0 {
				m.NFC.InspectRescanKeep = !m.NFC.InspectRescanKeep
				return m, nil
			}
			klIdx := m.NFC.InspectRescanCur - 1
			if klIdx >= 0 && klIdx < len(m.NFC.KeyLists) {
				m.NFC.KeyListIdx = klIdx
				m.NFC.ClassicKeys = m.NFC.KeyLists[klIdx].Keys
			}
			var seed *nfc.CardDump
			if m.NFC.InspectRescanKeep && d.Family == nfc.FamilyMifareClassic {
				seedCopy := d
				seed = &seedCopy
			}
			m.ActiveTabs[ViewNFC] = int(NFCTabRead)
			return m, m.startNFCReadSeeded(d.Family == nfc.FamilyMifareClassic, seed)
		}
		return m, nil
	}

	if m.NFC.InspectInSec {
		switch {
		case m.isUp(k) && m.NFC.InspectScroll > 0:
			m.NFC.InspectScroll--
		case m.isDown(k):
			m.NFC.InspectScroll++
		case m.isLeft(k) && len(d.SectorKeys) > 0:
			m.NFC.InspectSector = (m.NFC.InspectSector - 1 + len(d.SectorKeys)) % len(d.SectorKeys)
			m.NFC.InspectScroll = 0
		case m.isRight(k) && len(d.SectorKeys) > 0:
			m.NFC.InspectSector = (m.NFC.InspectSector + 1) % len(d.SectorKeys)
			m.NFC.InspectScroll = 0
		case k == "esc":
			m.NFC.InspectInSec = false
			m.NFC.InspectScroll = 0
		}
		return m, nil
	}

	switch {
	case m.isLeft(k) || k == "m":
		delta := -1
		if k == "m" {
			delta = 1
		}
		m.NFC.InspectPage = nfcInspectPage((int(m.NFC.InspectPage) + delta + len(pages)) % len(pages))
		m.NFC.InspectScroll = 0
	case m.isRight(k):
		m.NFC.InspectPage = nfcInspectPage((int(m.NFC.InspectPage) + 1) % len(pages))
		m.NFC.InspectScroll = 0
	case m.isUp(k):
		if page == "Sectors" && len(d.SectorKeys) > 0 {
			m.NFC.InspectSector = (m.NFC.InspectSector - 1 + len(d.SectorKeys)) % len(d.SectorKeys)
		} else if m.NFC.InspectScroll > 0 {
			m.NFC.InspectScroll--
		}
	case m.isDown(k):
		if page == "Sectors" && len(d.SectorKeys) > 0 {
			m.NFC.InspectSector = (m.NFC.InspectSector + 1) % len(d.SectorKeys)
		} else {
			m.NFC.InspectScroll++
		}
	case k == "enter":
		if page == "Sectors" && len(d.SectorKeys) > 0 {
			m.NFC.InspectInSec = true
			m.NFC.InspectScroll = 0
		}
	case k == "v":
		m.NFC.InspectReveal = !m.NFC.InspectReveal
	case k == "r":
		m.NFC.ReloadSaved()
		m.NFC.InspectRescan = true
		m.NFC.InspectRescanCur = clampIndex(m.NFC.KeyListIdx+1, len(m.NFC.KeyLists)+1)
	case k == "e":
		m.Save.BeginNFC(m.NFC.Dir, d)
	case k == "o":
		m.Save.BeginNFCJSON(m.NFC.Dir, d)
	case k == "c":
		m.NFC.LastDump = &d
		m.NFC.WriteCloneIdx = -1
		m.NFC.Inspecting = false
		m.ActiveTabs[ViewNFC] = int(NFCTabWrite)
		m.NFC.WriteCursor = 5
		return m, m.setStatus("Ready to clone " + d.UIDHex(""))
	}
	return m, nil
}

func (m AppModel) handleNFCWriteKey(k string) (tea.Model, tea.Cmd) {
	if m.NFC.Writing {
		if k == "esc" || k == " " {
			m.NFC.StopWrite()
			return m, m.setStatus("Write cancelled")
		}
		return m, nil
	}
	if m.NFC.WriteConfirmWipe {
		switch k {
		case "y", "enter":
			m.NFC.WriteConfirmWipe = false
			return m, m.startNFCWipe()
		case "n", "esc":
			m.NFC.WriteConfirmWipe = false
			return m, nil
		}
		return m, nil
	}

	items := m.NFC.writeMenuItems()
	cur := clampIndex(m.NFC.WriteCursor, len(items))
	it := items[cur]

	switch {
	case m.isUp(k):
		m.NFC.WriteCursor = (m.NFC.WriteCursor - 1 + len(items)) % len(items)
	case m.isDown(k):
		m.NFC.WriteCursor = (m.NFC.WriteCursor + 1) % len(items)
	case m.isLeft(k) || m.isRight(k):
		delta := 1
		if m.isLeft(k) {
			delta = -1
		}
		switch it.id {
		case "source":
			m.NFC.cycleCloneSource(delta)
		case "blk0":
			m.NFC.WriteCloneBlock0 = !m.NFC.WriteCloneBlock0
		}
	case k == "enter" || k == " ":
		switch it.id {
		case "uri":
			m.NFC.WritePromptKind = "uri"
			m.NFC.WritePromptBuf = "https://"
			m.NFC.WritePromptEdit.End(m.NFC.WritePromptBuf)
			m.NFC.WritePromptErr = ""
		case "text":
			m.NFC.WritePromptKind = "text"
			m.NFC.WritePromptBuf = ""
			m.NFC.WritePromptEdit.End("")
			m.NFC.WritePromptErr = ""
		case "wifi":
			m.NFC.WritePromptKind = "wifi_ssid"
			m.NFC.WritePromptBuf = ""
			m.NFC.WritePromptEdit.End("")
			m.NFC.WritePromptErr = ""
		case "source":
			m.NFC.cycleCloneSource(1)
		case "blk0":
			m.NFC.WriteCloneBlock0 = !m.NFC.WriteCloneBlock0
		case "clone":
			src, ok := m.NFC.selectedCloneSource()
			if !ok {
				m.NFC.WriteErr = "No source dump selected"
				return m, nil
			}
			return m, m.startNFCClone(*src)
		case "uid":
			m.NFC.WritePromptKind = "magic_uid"
			m.NFC.WritePromptBuf = ""
			m.NFC.WritePromptEdit.End("")
			m.NFC.WritePromptErr = ""
		case "wipe":
			m.NFC.WriteConfirmWipe = true
		}
	}
	return m, nil
}

func (v *NFCView) cycleCloneSource(delta int) {
	hasLast := v.LastDump != nil
	n := len(v.Files)
	if !hasLast && n == 0 {
		return
	}
	minIdx := 0
	if hasLast {
		minIdx = -1
	}
	span := n - minIdx
	idx := v.WriteCloneIdx - minIdx
	idx = (idx + delta + span) % span
	v.WriteCloneIdx = minIdx + idx
}

func (m AppModel) handleNFCWritePromptKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	switch k {
	case "esc":
		m.NFC.WritePromptKind = ""
		m.NFC.WritePromptErr = ""
		return m, nil
	case "enter":
		val := strings.TrimSpace(m.NFC.WritePromptBuf)
		switch m.NFC.WritePromptKind {
		case "uri":
			if val == "" {
				m.NFC.WritePromptErr = "Enter a URI"
				return m, nil
			}
			m.NFC.WritePromptKind = ""
			tlv := nfc.BuildNDEFURI(val)
			return m, m.startNFCWriteNDEF("NDEF URI", tlv)
		case "text":
			if val == "" {
				m.NFC.WritePromptErr = "Enter text"
				return m, nil
			}
			m.NFC.WritePromptKind = ""
			tlv := nfc.BuildNDEFText("en", val)
			return m, m.startNFCWriteNDEF("NDEF Text", tlv)
		case "wifi_ssid":
			if val == "" {
				m.NFC.WritePromptErr = "Enter SSID"
				return m, nil
			}
			m.NFC.WriteWiFiSSID = val
			m.NFC.WritePromptKind = "wifi_key"
			m.NFC.WritePromptBuf = ""
			m.NFC.WritePromptEdit.End("")
			m.NFC.WritePromptErr = ""
			return m, nil
		case "wifi_key":
			ssid := m.NFC.WriteWiFiSSID
			m.NFC.WritePromptKind = ""
			tlv := nfc.BuildNDEFWiFi(ssid, val)
			return m, m.startNFCWriteNDEF("NDEF WiFi", tlv)
		case "magic_uid":
			uid4, ok := parseUID4Hex(val)
			if !ok {
				m.NFC.WritePromptErr = "Need 8 hex chars (4 bytes)"
				return m, nil
			}
			m.NFC.WritePromptKind = ""
			return m, m.startNFCMagicUID(uid4)
		}
		return m, nil
	}
	m.NFC.WritePromptEdit.HandleKey(&m.NFC.WritePromptBuf, msg, nil)
	return m, nil
}

func parseUID4Hex(s string) ([4]byte, bool) {
	return nfc.ParsePassword4(s)
}

func (m *AppModel) startNFCWriteNDEF(op string, tlv []byte) tea.Cmd {
	m.NFC.StopWrite()
	m.NFC.WriteSeq++
	seq := m.NFC.WriteSeq
	ctx, cancel := context.WithCancel(context.Background())
	m.NFC.Writing = true
	m.NFC.WriteCancel = cancel
	m.NFC.WriteOpName = op
	m.NFC.WriteStatus = "Hold NTAG/UL near RFID2..."
	m.NFC.WriteErr = ""
	m.NFC.WriteProg = nfc.ReadProgress{}
	bus := m.NFC.BusFactory()
	gain := m.NFC.RxGainIdx
	return func() tea.Msg {
		pages, err := nfc.WriteUltralightNDEF(ctx, bus, gain, tlv, nil)
		return nfcWriteDoneMsg{
			seq:    seq,
			op:     op,
			status: fmt.Sprintf("Wrote %d pages (%d B)", pages, len(tlv)),
			err:    err,
		}
	}
}

func (m *AppModel) startNFCClone(dump nfc.CardDump) tea.Cmd {
	m.NFC.StopWrite()
	m.NFC.WriteSeq++
	seq := m.NFC.WriteSeq
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan nfc.ReadProgress, 16)
	m.NFC.Writing = true
	m.NFC.WriteCancel = cancel
	m.NFC.WriteCh = ch
	m.NFC.WriteOpName = "Clone " + dump.UIDHex("")
	m.NFC.WriteStatus = "Hold target card near RFID2..."
	m.NFC.WriteErr = ""
	m.NFC.WriteProg = nfc.ReadProgress{}
	bus := m.NFC.BusFactory()
	gain := m.NFC.RxGainIdx
	blk0 := m.NFC.WriteCloneBlock0
	keys := m.NFC.ClassicKeys
	cmd := func() tea.Msg {
		defer close(ch)
		emit := func(p nfc.ReadProgress) {
			select {
			case ch <- p:
			default:
			}
		}
		var written, failed int
		var err error
		switch dump.Family {
		case nfc.FamilyMifareClassic:
			written, failed, err = nfc.WriteMifareClassicDump(ctx, bus, gain, dump, blk0, keys, emit)
		case nfc.FamilyUltralight:
			written, failed, err = nfc.WriteUltralightDump(ctx, bus, gain, dump, nil, emit)
		default:
			err = fmt.Errorf("cannot clone %s", dump.Family)
		}
		return nfcWriteDoneMsg{
			seq:    seq,
			op:     "Clone",
			status: fmt.Sprintf("Wrote %d (fail %d)", written, failed),
			err:    err,
		}
	}
	return tea.Batch(cmd, waitNFCWriteCmd(seq, ch))
}

func (m *AppModel) startNFCMagicUID(uid4 [4]byte) tea.Cmd {
	m.NFC.StopWrite()
	m.NFC.WriteSeq++
	seq := m.NFC.WriteSeq
	m.NFC.Writing = true
	m.NFC.WriteOpName = "UID " + nfc.FormatHex(uid4[:], "")
	m.NFC.WriteStatus = "Hold Gen1A/CUID card near RFID2..."
	m.NFC.WriteErr = ""
	m.NFC.WriteProg = nfc.ReadProgress{}
	bus := m.NFC.BusFactory()
	gain := m.NFC.RxGainIdx
	keys := m.NFC.ClassicKeys
	return func() tea.Msg {
		kind, err := nfc.SetMagicUID(bus, gain, uid4, keys)
		return nfcWriteDoneMsg{
			seq:    seq,
			op:     "Set UID",
			status: fmt.Sprintf("%s UID -> %s", kind, nfc.FormatHex(uid4[:], "")),
			err:    err,
		}
	}
}

func (m *AppModel) startNFCWipe() tea.Cmd {
	m.NFC.StopWrite()
	m.NFC.WriteSeq++
	seq := m.NFC.WriteSeq
	ctx, cancel := context.WithCancel(context.Background())
	m.NFC.Writing = true
	m.NFC.WriteCancel = cancel
	m.NFC.WriteOpName = "Wipe Tag"
	m.NFC.WriteStatus = "Hold tag near RFID2..."
	m.NFC.WriteErr = ""
	m.NFC.WriteProg = nfc.ReadProgress{}
	bus := m.NFC.BusFactory()
	gain := m.NFC.RxGainIdx
	keys := m.NFC.ClassicKeys
	return func() tea.Msg {
		if err := bus.Open(); err != nil {
			return nfcWriteDoneMsg{seq: seq, op: "Wipe", err: err}
		}
		p := nfc.NewPCD(bus)
		_ = p.SetRxGainPreset(gain)
		if err := p.Init(); err != nil {
			_ = bus.Close()
			return nfcWriteDoneMsg{seq: seq, op: "Wipe", err: err}
		}
		sel, err := p.SelectTag(true)
		_ = bus.Close()
		if err != nil {
			return nfcWriteDoneMsg{seq: seq, op: "Wipe", err: err}
		}
		fam, _, _, _ := nfc.IdentifyFromATQASAK(sel.ATQA, sel.SAK)
		if fam == nfc.FamilyUltralight {
			wiped, werr := nfc.WipeUltralight(ctx, bus, gain, nil)
			return nfcWriteDoneMsg{seq: seq, op: "Wipe", status: fmt.Sprintf("Formatted %d pages", wiped), err: werr}
		}
		if fam == nfc.FamilyMifareClassic {
			wiped, failed, werr := nfc.WipeMifareClassic(ctx, bus, gain, keys)
			return nfcWriteDoneMsg{seq: seq, op: "Wipe", status: fmt.Sprintf("Wiped %d blks (fail %d)", wiped, failed), err: werr}
		}
		return nfcWriteDoneMsg{seq: seq, op: "Wipe", err: fmt.Errorf("wipe unsupported for %s", fam)}
	}
}

func (m AppModel) handleNFCToolsKey(k string) (tea.Model, tea.Cmd) {
	if m.NFC.APDUConsole {
		totalPresets := len(nfc.APDUPresets) + 1 // +1 for Custom
		switch {
		case m.isLeft(k):
			m.NFC.APDUPresetIdx = (m.NFC.APDUPresetIdx - 1 + totalPresets) % totalPresets
		case m.isRight(k):
			m.NFC.APDUPresetIdx = (m.NFC.APDUPresetIdx + 1) % totalPresets
		case m.isUp(k) && m.NFC.APDUScroll > 0:
			m.NFC.APDUScroll--
		case m.isDown(k):
			m.NFC.APDUScroll++
		case k == "e":
			if m.NFC.APDUPresetIdx < len(nfc.APDUPresets) {
				m.NFC.APDUCustomHex = nfc.APDUPresets[m.NFC.APDUPresetIdx].Hex
				m.NFC.APDUPresetIdx = len(nfc.APDUPresets)
			}
			m.NFC.APDUEditing = true
			m.NFC.APDUEdit.End(m.NFC.APDUCustomHex)
			m.NFC.APDUEditErr = ""
		case k == "enter" || k == " ":
			if m.NFC.APDUPresetIdx == len(nfc.APDUPresets) && strings.TrimSpace(m.NFC.APDUCustomHex) == "" {
				m.NFC.APDUEditing = true
				m.NFC.APDUEdit.End("")
				return m, nil
			}
			hexStr := m.NFC.APDUCustomHex
			if m.NFC.APDUPresetIdx < len(nfc.APDUPresets) {
				hexStr = nfc.APDUPresets[m.NFC.APDUPresetIdx].Hex
			}
			apdu, err := nfc.ParseHexAPDU(hexStr)
			if err != nil {
				m.NFC.APDUErr = err.Error()
				return m, nil
			}
			m.NFC.ToolSeq++
			m.NFC.APDUBusy = true
			m.NFC.APDUErr = ""
			return m, runNFCAPDUCmd(m.NFC.ToolSeq, m.NFC.BusFactory(), m.NFC.RxGainIdx, apdu)
		}
		return m, nil
	}

	items := m.NFC.toolsMenuItems()
	toolsCount := len(items)
	cur := clampIndex(m.NFC.ToolsCursor, toolsCount)
	switch {
	case m.isUp(k):
		m.NFC.ToolsCursor = (cur - 1 + toolsCount) % toolsCount
	case m.isDown(k):
		m.NFC.ToolsCursor = (cur + 1) % toolsCount
	case m.isLeft(k):
		switch items[cur].id {
		case "gain":
			m.NFC.RxGainIdx = (m.NFC.RxGainIdx - 1 + len(nfc.RxGainPresets)) % len(nfc.RxGainPresets)
		case "dict":
			m.NFC.cycleKeyList(-1)
			return m, m.setStatus("List: " + m.NFC.ActiveKeyList().Name)
		}
	case m.isRight(k):
		switch items[cur].id {
		case "gain":
			m.NFC.RxGainIdx = (m.NFC.RxGainIdx + 1) % len(nfc.RxGainPresets)
		case "dict":
			m.NFC.cycleKeyList(1)
			return m, m.setStatus("List: " + m.NFC.ActiveKeyList().Name)
		}
	case k == "r":
		m.NFC.Probing = true
		return m, probeNFCCmd(m.NFC.BusFactory(), m.NFC.RxGainIdx)
	case k == "enter" || k == " ":
		switch items[cur].id {
		case "probe":
			m.NFC.Probing = true
			return m, probeNFCCmd(m.NFC.BusFactory(), m.NFC.RxGainIdx)
		case "gain":
			m.NFC.RxGainIdx = (m.NFC.RxGainIdx + 1) % len(nfc.RxGainPresets)
		case "magic", "prng":
			m.NFC.ToolSeq++
			m.NFC.ToolRunning = true
			m.NFC.ToolErr = ""
			m.NFC.ToolStatus = "Probing card..."
			return m, runNFCMagicCmd(m.NFC.ToolSeq, m.NFC.BusFactory(), m.NFC.RxGainIdx)
		case "pwd":
			m.NFC.ToolPwdPrompt = true
			m.NFC.ToolPwdBuf = ""
			m.NFC.ToolPwdEdit.End("")
			m.NFC.ToolPwdErr = ""
		case "apdu":
			m.NFC.APDUConsole = true
			m.NFC.APDUScroll = 0
		case "dict":
			m.NFC.ReloadSaved()
			m.NFC.DictMgrOpen = true
			m.NFC.DictMgrFromTab = NFCTabTools
			m.NFC.DictMgrCursor = 0
		case "compare":
			m.NFC.openCompareSetup(NFCTabTools, -1)
		}
	}
	return m, nil
}

func (m AppModel) handleNFCDictManagerKey(k string) (tea.Model, tea.Cmd) {
	if m.NFC.DictMgrDelConfirm {
		switch k {
		case "y", "enter":
			rows := m.NFC.dictMgrRows()
			cur := clampIndex(m.NFC.DictMgrCursor, len(rows))
			kl, ok := m.NFC.keyListForMgrRow(cur, rows)
			m.NFC.DictMgrDelConfirm = false
			if ok && kl.Custom {
				if err := nfc.DeleteKeyList(kl.Path); err != nil {
					return m, m.setStatus("Delete failed: " + err.Error())
				}
				m.NFC.ReloadSaved()
				m.NFC.DictMgrCursor = clampIndex(m.NFC.DictMgrCursor, len(m.NFC.dictMgrRows()))
				return m, m.setStatus("Deleted " + kl.Name)
			}
			return m, nil
		case "n", "esc":
			m.NFC.DictMgrDelConfirm = false
			return m, nil
		}
		return m, nil
	}

	if m.NFC.DictMgrEditPath != "" {
		total := 1 + len(m.NFC.DictMgrEditKeys)
		switch {
		case m.isUp(k):
			m.NFC.DictMgrEditCursor = (m.NFC.DictMgrEditCursor - 1 + total) % total
		case m.isDown(k):
			m.NFC.DictMgrEditCursor = (m.NFC.DictMgrEditCursor + 1) % total
		case k == "enter":
			if m.NFC.DictMgrEditCursor == 0 {
				m.NFC.DictMgrAddKeyPrompt = true
				m.NFC.DictMgrAddKeyInput = ""
				m.NFC.DictMgrAddKeyEdit.End("")
				m.NFC.DictMgrAddKeyErr = ""
			}
		case k == "x":
			if m.NFC.DictMgrEditCursor > 0 {
				idx := m.NFC.DictMgrEditCursor - 1
				if err := nfc.RemoveKeyFromList(m.NFC.DictMgrEditPath, idx); err != nil {
					return m, m.setStatus("Remove failed: " + err.Error())
				}
				m.NFC.DictMgrEditKeys = nfc.LoadKeyFile(m.NFC.DictMgrEditPath)
				m.NFC.DictMgrEditCursor = clampIndex(m.NFC.DictMgrEditCursor, 1+len(m.NFC.DictMgrEditKeys))
				m.NFC.ReloadSaved()
				return m, m.setStatus("Key removed")
			}
		}
		return m, nil
	}

	rows := m.NFC.dictMgrRows()
	switch {
	case m.isUp(k):
		m.NFC.DictMgrCursor = (m.NFC.DictMgrCursor - 1 + len(rows)) % len(rows)
	case m.isDown(k):
		m.NFC.DictMgrCursor = (m.NFC.DictMgrCursor + 1) % len(rows)
	case k == "r":
		m.NFC.ReloadSaved()
		return m, m.setStatus("Reloaded key lists")
	case k == "x":
		cur := clampIndex(m.NFC.DictMgrCursor, len(rows))
		if kl, ok := m.NFC.keyListForMgrRow(cur, rows); ok && kl.Custom {
			m.NFC.DictMgrDelConfirm = true
		}
	case k == "v":
		cur := clampIndex(m.NFC.DictMgrCursor, len(rows))
		if kl, ok := m.NFC.keyListForMgrRow(cur, rows); ok && kl.Custom {
			m.NFC.DictMgrEditPath = kl.Path
			m.NFC.DictMgrEditName = kl.Name
			m.NFC.DictMgrEditKeys = nfc.LoadKeyFile(kl.Path)
			m.NFC.DictMgrEditCursor = 0
		} else if ok {
			return m, m.setStatus("Select a custom .dic to edit")
		}
	case k == "enter" || k == " ":
		cur := clampIndex(m.NFC.DictMgrCursor, len(rows))
		row := rows[cur]
		switch row.id {
		case "new":
			m.NFC.DictMgrNewPrompt = true
			m.NFC.DictMgrNewInput = ""
			m.NFC.DictMgrNewEdit.End("")
			m.NFC.DictMgrNewErr = ""
		case "import":
			if m.NFC.LastDump != nil {
				name := "card-" + m.NFC.LastDump.UIDHex("") + ".dic"
				p, cnt, err := nfc.ExportDumpKeysToDict(m.NFC.DictDir, name, *m.NFC.LastDump)
				if err != nil {
					return m, m.setStatus("Import failed: " + err.Error())
				}
				m.NFC.ReloadSaved()
				return m, m.setStatus(fmt.Sprintf("Saved %d keys to %s", cnt, filepath.Base(p)))
			}
		case "list":
			if kl, ok := m.NFC.keyListForMgrRow(cur, rows); ok {
				for i, item := range m.NFC.KeyLists {
					if item.Name == kl.Name {
						m.NFC.KeyListIdx = i
						m.NFC.ClassicKeys = item.Keys
						break
					}
				}
				m.NFC.DictMgrOpen = false
				return m, m.setStatus("Active: " + kl.Name)
			}
		}
	}
	return m, nil
}

func (v NFCView) keyListForMgrRow(rowIdx int, rows []nfcMenuItem) (nfc.KeyList, bool) {
	if rowIdx < 0 || rowIdx >= len(rows) || rows[rowIdx].id != "list" {
		return nfc.KeyList{}, false
	}
	headerRows := 1
	if v.hasLastClassicKeys() {
		headerRows = 2
	}
	klIdx := rowIdx - headerRows
	if klIdx < 0 || klIdx >= len(v.KeyLists) {
		return nfc.KeyList{}, false
	}
	return v.KeyLists[klIdx], true
}

func (m AppModel) handleNFCTextPromptKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.NFC.DictMgrAddKeyPrompt {
		k := msg.String()
		switch k {
		case "esc":
			m.NFC.DictMgrAddKeyPrompt = false
			m.NFC.DictMgrAddKeyErr = ""
			return m, nil
		case "enter":
			key, ok := nfc.ParseKey6(m.NFC.DictMgrAddKeyInput)
			if !ok {
				m.NFC.DictMgrAddKeyErr = "Need 12 hex chars (6 bytes)"
				return m, nil
			}
			added, err := nfc.AppendKeyToList(m.NFC.DictMgrEditPath, key)
			if err != nil {
				m.NFC.DictMgrAddKeyErr = err.Error()
				return m, nil
			}
			m.NFC.DictMgrAddKeyPrompt = false
			m.NFC.DictMgrAddKeyErr = ""
			m.NFC.DictMgrEditKeys = nfc.LoadKeyFile(m.NFC.DictMgrEditPath)
			m.NFC.ReloadSaved()
			if !added {
				return m, m.setStatus("Key already in list")
			}
			return m, m.setStatus("Added " + nfc.FormatHex(key[:], ""))
		}
		m.NFC.DictMgrAddKeyEdit.HandleKey(&m.NFC.DictMgrAddKeyInput, msg, nil)
		return m, nil
	}
	if m.NFC.DictMgrNewPrompt {
		k := msg.String()
		switch k {
		case "esc":
			m.NFC.DictMgrNewPrompt = false
			m.NFC.DictMgrNewErr = ""
			return m, nil
		case "enter":
			p, err := nfc.CreateKeyListFile(m.NFC.DictDir, m.NFC.DictMgrNewInput)
			if err != nil {
				m.NFC.DictMgrNewErr = err.Error()
				return m, nil
			}
			m.NFC.DictMgrNewPrompt = false
			m.NFC.DictMgrNewErr = ""
			m.NFC.ReloadSaved()
			m.NFC.DictMgrEditPath = p
			m.NFC.DictMgrEditName = filepath.Base(p)
			m.NFC.DictMgrEditKeys = nfc.LoadKeyFile(p)
			m.NFC.DictMgrEditCursor = 0
			return m, m.setStatus("Created " + filepath.Base(p))
		}
		m.NFC.DictMgrNewEdit.HandleKey(&m.NFC.DictMgrNewInput, msg, nil)
		return m, nil
	}
	if m.NFC.WritePromptKind != "" {
		return m.handleNFCWritePromptKey(msg)
	}
	if m.NFC.ToolPwdPrompt {
		k := msg.String()
		switch k {
		case "esc":
			m.NFC.ToolPwdPrompt = false
			m.NFC.ToolPwdErr = ""
			return m, nil
		case "enter":
			val := strings.TrimSpace(m.NFC.ToolPwdBuf)
			var manual *[4]byte
			if val != "" {
				pw, ok := nfc.ParsePassword4(val)
				if !ok {
					m.NFC.ToolPwdErr = "Need 8 hex chars or blank for dict"
					return m, nil
				}
				manual = &pw
			}
			m.NFC.ToolPwdPrompt = false
			m.NFC.ToolSeq++
			m.NFC.ToolRunning = true
			m.NFC.ToolErr = ""
			m.NFC.ToolStatus = "Testing PWD_AUTH..."
			return m, runNFCPwdCmd(context.Background(), m.NFC.ToolSeq, m.NFC.BusFactory(), m.NFC.RxGainIdx, manual)
		}
		m.NFC.ToolPwdEdit.HandleKey(&m.NFC.ToolPwdBuf, msg, nil)
		return m, nil
	}
	if m.NFC.APDUEditing {
		k := msg.String()
		switch k {
		case "esc":
			m.NFC.APDUEditing = false
			m.NFC.APDUEditErr = ""
			return m, nil
		case "enter":
			apdu, err := nfc.ParseHexAPDU(m.NFC.APDUCustomHex)
			if err != nil {
				m.NFC.APDUEditErr = err.Error()
				return m, nil
			}
			m.NFC.APDUEditing = false
			m.NFC.APDUEditErr = ""
			m.NFC.ToolSeq++
			m.NFC.APDUBusy = true
			m.NFC.APDUErr = ""
			return m, runNFCAPDUCmd(m.NFC.ToolSeq, m.NFC.BusFactory(), m.NFC.RxGainIdx, apdu)
		}
		m.NFC.APDUEdit.HandleKey(&m.NFC.APDUCustomHex, msg, nil)
		return m, nil
	}
	return m, nil
}

func (m AppModel) nfcHints() []Hint {
	if m.NFC.WritePromptKind != "" || m.NFC.ToolPwdPrompt || m.NFC.APDUEditing || m.NFC.DictMgrNewPrompt || m.NFC.DictMgrAddKeyPrompt {
		return []Hint{{Key: "Ent", Desc: "ok"}, {Key: "Esc", Desc: "cancel"}}
	}
	if m.NFC.WriteConfirmWipe || m.NFC.SavedDelete || m.NFC.DictMgrDelConfirm {
		return []Hint{{Key: "y/Ent", Desc: "confirm"}, {Key: "n/Esc", Desc: "cancel"}}
	}
	if m.NFC.CompareOpen {
		return m.nfcCompareHints()
	}
	if m.NFC.DictMgrOpen {
		if m.NFC.DictMgrEditPath != "" {
			return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "add"}, {Key: "x", Desc: "del"}, {Key: "Esc", Desc: "back"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "use"}, {Key: "v", Desc: "edit"}, {Key: "x", Desc: "del"}, {Key: "Esc", Desc: "back"}}
	}
	if m.NFC.Inspecting {
		if m.NFC.InspectRescan {
			return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "crack"}, {Key: "Esc", Desc: "back"}}
		}
		if m.NFC.InspectInSec {
			return []Hint{{Key: "↑↓", Desc: "scr"}, {Key: "←→", Desc: "sec"}, {Key: "Esc", Desc: "back"}}
		}
		return []Hint{{Key: "←→", Desc: "page"}, {Key: "r", Desc: "rescan"}, {Key: "e", Desc: "save"}, {Key: "c", Desc: "clone"}, {Key: "Esc", Desc: "back"}}
	}
	switch NFCTab(m.ActiveTabs[ViewNFC]) {
	case NFCTabSaved:
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "open"}, {Key: "v", Desc: "cmp"}, {Key: "c", Desc: "clone"}, {Key: "x", Desc: "del"}, {Key: "Esc", Desc: "tabs"}}
	case NFCTabWrite:
		if m.NFC.Writing {
			return []Hint{{Key: "Esc", Desc: "stop"}, {Key: "q", Desc: "stop"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "opt"}, {Key: "Ent", Desc: "run"}, {Key: "Esc", Desc: "tabs"}}
	case NFCTabTools:
		if m.NFC.APDUConsole {
			return []Hint{{Key: "←→", Desc: "pre"}, {Key: "e", Desc: "edit"}, {Key: "Ent", Desc: "send"}, {Key: "Esc", Desc: "back"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "chg"}, {Key: "Ent", Desc: "run"}, {Key: "r", Desc: "probe"}, {Key: "Esc", Desc: "tabs"}}
	default:
		if m.NFC.Polling || m.NFC.Reading {
			return []Hint{{Key: "Space", Desc: "stop"}, {Key: "Esc", Desc: "stop"}, {Key: "q", Desc: "stop"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Space", Desc: "read"}, {Key: "Ent", Desc: "run"}, {Key: "r", Desc: "probe"}, {Key: "Esc", Desc: "tabs"}}
	}
}
