package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/czhax/czhax/internal/nfc"
	"github.com/czhax/czhax/internal/theme"
)

type nfcInspectPage int

const (
	nfcPageInfo nfcInspectPage = iota
	nfcPageData
	nfcPageHex
	nfcPageKeys
	nfcPageCount
)

// NFCView implements the 4-tab HF NFC workflow (Read / Saved / Write / Tools)
// backed by the WS1850S / MFRC522 front end on Cardputer Zero's Grove port.
type NFCView struct {
	ASCII   bool
	Marquee Marquee

	BusFactory func() nfc.Bus
	Dir        string
	DictDir    string

	// Hardware state
	Probing   bool
	ProbeOK   bool
	ProbeErr  string
	Chip      nfc.ChipInfo
	RxGainIdx int // 0..3 -> 33/38/43/48 dB

	// Dictionaries
	ClassicKeys [][6]byte
	DictStats   nfc.DictStats
	KeyLists    []nfc.KeyList
	KeyListIdx  int

	// Key Lists Manager modal (accessible from Read or Tools)
	DictMgrOpen         bool
	DictMgrFromTab      NFCTab
	DictMgrCursor       int
	DictMgrDelConfirm   bool
	DictMgrNewPrompt    bool
	DictMgrNewInput     string
	DictMgrNewEdit      TextEdit
	DictMgrNewErr       string
	DictMgrEditPath     string
	DictMgrEditName     string
	DictMgrEditKeys     [][6]byte
	DictMgrEditCursor   int
	DictMgrAddKeyPrompt bool
	DictMgrAddKeyInput  string
	DictMgrAddKeyEdit   TextEdit
	DictMgrAddKeyErr    string

	// Read tab
	ReadCursor     int
	Reading        bool
	ReadSeq        int
	ReadStage      string
	ReadTagSummary string
	ReadMsg        string
	ReadErr        string
	ReadProgress   nfc.ReadProgress
	ReadCancel     context.CancelFunc
	ReadCh         chan nfcReadUpdate
	LastDump       *nfc.CardDump

	// Continuous UID Poll Log
	Polling    bool
	PollSeq    int
	PollCursor int
	PollLog    []nfc.TagLogEntry
	PollCancel context.CancelFunc
	PollCh     chan nfc.TagLogEntry

	// Shared Tag Inspector (used by both Read and Saved tabs)
	Inspecting        bool
	InspectFromTab    NFCTab
	InspectDump       *nfc.CardDump
	InspectPage       nfcInspectPage
	InspectScroll     int
	InspectSector     int  // selected sector in Classic Data view
	InspectInSec      bool // drilled into sector blocks + access bits
	InspectReveal     bool // unmasked EMV PAN toggle
	InspectRescan     bool // dictionary picker overlay inside Inspector
	InspectRescanCur  int
	InspectRescanKeep bool // keep already-recovered keys/blocks when rescanning

	// Saved tab
	Files       []nfc.CardDump
	SavedCursor int
	SavedDelete bool

	// Write tab
	WriteCursor      int
	WriteCloneIdx    int // -1 = LastDump (if any), 0..N-1 = Files[i]
	WriteCloneBlock0 bool
	Writing          bool
	WriteSeq         int
	WriteOpName      string
	WriteStatus      string
	WriteErr         string
	WriteProg        nfc.ReadProgress
	WriteCancel      context.CancelFunc
	WriteCh          chan nfc.ReadProgress
	WriteConfirmWipe bool

	// Write text prompt state
	WritePromptKind string // "", "uri", "text", "wifi_ssid", "wifi_key", "magic_uid"
	WritePromptBuf  string
	WritePromptEdit TextEdit
	WritePromptErr  string
	WriteWiFiSSID   string

	// Tools tab
	ToolsCursor   int
	ToolRunning   bool
	ToolSeq       int
	ToolStatus    string
	ToolErr       string
	LastMagic     string
	LastPRNG      string
	ToolPwdPrompt bool
	ToolPwdBuf    string
	ToolPwdEdit   TextEdit
	ToolPwdErr    string

	// APDU Console modal inside Tools
	APDUConsole   bool
	APDUPresetIdx int // 0..len(APDUPresets)-1, len(APDUPresets) = Custom
	APDUCustomHex string
	APDUEditing   bool
	APDUEdit      TextEdit
	APDUEditErr   string
	APDUBusy      bool
	APDUUID       string
	APDUSW        string
	APDURespHex   string
	APDUErr       string
	APDUScroll    int

	// Side-by-side Dump Compare modal (accessible from Saved or Tools)
	CompareOpen       bool
	CompareFromTab    NFCTab
	CompareSetup      bool
	CompareSetupCur   int
	CompareLeftIdx    int
	CompareRightIdx   int
	CompareResult     *nfc.DumpComparison
	CompareMode       int
	CompareDiffOnly   bool
	CompareByteOffset int
	CompareCursor     int
	CompareDetail     bool
	CompareDetailUnit int
}

type nfcReadUpdate struct {
	prog nfc.ReadProgress
	done bool
	err  error
}

// NewNFCView initializes an NFCView with embedded + user MIFARE Classic dictionaries.
func NewNFCView(nfcDir, dictDir string) NFCView {
	lists, stats := nfc.ListKeyLists(dictDir)
	var keys [][6]byte
	if len(lists) > 0 {
		keys = lists[0].Keys
	}
	v := NFCView{
		BusFactory:    func() nfc.Bus { return nfc.NewLinuxBus() },
		Dir:           nfcDir,
		DictDir:       dictDir,
		RxGainIdx:     2, // 43 dB default
		ClassicKeys:   keys,
		DictStats:     stats,
		KeyLists:      lists,
		WriteCloneIdx:     -1,
		InspectRescanKeep: true,
		APDUCustomHex:     nfc.APDUPresets[0].Hex,
	}
	v.ReloadSaved()
	return v
}

// ActiveKeyList returns the currently selected MIFARE Classic key dictionary.
func (v NFCView) ActiveKeyList() nfc.KeyList {
	if len(v.KeyLists) > 0 {
		return v.KeyLists[clampIndex(v.KeyListIdx, len(v.KeyLists))]
	}
	return nfc.KeyList{Name: "Built-in", Keys: v.ClassicKeys}
}

func (v *NFCView) cycleKeyList(delta int) {
	if len(v.KeyLists) == 0 {
		return
	}
	v.KeyListIdx = (v.KeyListIdx + delta + len(v.KeyLists)) % len(v.KeyLists)
	v.ClassicKeys = v.ActiveKeyList().Keys
}

// ReloadSaved refreshes saved .nfc / .json files from v.Dir and reloads user dictionaries.
func (v *NFCView) ReloadSaved() {
	prevName := ""
	if len(v.KeyLists) > 0 && v.KeyListIdx >= 0 && v.KeyListIdx < len(v.KeyLists) {
		prevName = v.KeyLists[v.KeyListIdx].Name
	}
	v.Files = nfc.ListNFCFiles(v.Dir)
	v.SavedCursor = clampIndex(v.SavedCursor, len(v.Files))
	if v.LastDump == nil && len(v.Files) > 0 && v.WriteCloneIdx < 0 {
		v.WriteCloneIdx = 0
	}
	if v.WriteCloneIdx >= len(v.Files) {
		if v.LastDump != nil {
			v.WriteCloneIdx = -1
		} else {
			v.WriteCloneIdx = clampIndex(v.WriteCloneIdx, len(v.Files))
		}
	}
	v.KeyLists, v.DictStats = nfc.ListKeyLists(v.DictDir)
	v.KeyListIdx = 0
	for i, kl := range v.KeyLists {
		if kl.Name == prevName {
			v.KeyListIdx = i
			break
		}
	}
	v.ClassicKeys = v.ActiveKeyList().Keys
}

func (v NFCView) IsTextInput() bool {
	return v.WritePromptKind != "" || v.ToolPwdPrompt || v.APDUEditing || v.DictMgrNewPrompt || v.DictMgrAddKeyPrompt
}

func (v NFCView) IsActive() bool {
	return v.Reading || v.Polling || v.Writing || v.ToolRunning || v.APDUBusy || v.Probing
}

// HandleEsc closes inner modals/inspectors or stops active NFC operations.
func (v *NFCView) HandleEsc() bool {
	if v.Reading {
		v.StopRead()
		return true
	}
	if v.Polling {
		v.StopPoll()
		return true
	}
	if v.Writing {
		v.StopWrite()
		return true
	}
	if v.WriteConfirmWipe {
		v.WriteConfirmWipe = false
		return true
	}
	if v.WritePromptKind != "" {
		v.WritePromptKind = ""
		v.WritePromptErr = ""
		return true
	}
	if v.SavedDelete {
		v.SavedDelete = false
		return true
	}
	if v.Inspecting {
		if v.InspectRescan {
			v.InspectRescan = false
			return true
		}
		if v.InspectInSec {
			v.InspectInSec = false
			v.InspectScroll = 0
			return true
		}
		v.Inspecting = false
		v.InspectDump = nil
		v.InspectScroll = 0
		return true
	}
	if v.ToolPwdPrompt {
		v.ToolPwdPrompt = false
		v.ToolPwdErr = ""
		return true
	}
	if v.APDUEditing {
		v.APDUEditing = false
		v.APDUEditErr = ""
		return true
	}
	if v.APDUConsole {
		v.APDUConsole = false
		v.APDUScroll = 0
		return true
	}
	if v.DictMgrAddKeyPrompt {
		v.DictMgrAddKeyPrompt = false
		v.DictMgrAddKeyErr = ""
		return true
	}
	if v.DictMgrNewPrompt {
		v.DictMgrNewPrompt = false
		v.DictMgrNewErr = ""
		return true
	}
	if v.DictMgrDelConfirm {
		v.DictMgrDelConfirm = false
		return true
	}
	if v.DictMgrEditPath != "" {
		v.DictMgrEditPath = ""
		v.DictMgrEditName = ""
		v.DictMgrEditKeys = nil
		v.DictMgrEditCursor = 0
		return true
	}
	if v.DictMgrOpen {
		v.DictMgrOpen = false
		return true
	}
	if v.CompareOpen {
		if v.CompareDetail {
			v.CompareDetail = false
			v.CompareCursor = 0
			return true
		}
		if !v.CompareSetup && v.CompareResult != nil {
			v.CompareSetup = true
			v.CompareCursor = 0
			return true
		}
		v.CompareOpen = false
		v.CompareResult = nil
		return true
	}
	return false
}

func (v NFCView) chipTag() string {
	if v.Probing {
		return "Probing..."
	}
	if v.ProbeOK {
		return v.Chip.Name
	}
	if v.ProbeErr != "" {
		return "Not found"
	}
	return "Probe"
}

func (v NFCView) statusBadge(tab NFCTab, pal theme.Palette) string {
	if v.IsActive() {
		return RenderBadge(BadgeRun, pal)
	}
	switch tab {
	case NFCTabWrite:
		if v.WriteErr != "" {
			return RenderBadge(BadgeErr, pal)
		}
	case NFCTabTools:
		if v.ToolErr != "" || (v.ProbeErr != "" && !v.ProbeOK) {
			return RenderBadge(BadgeErr, pal)
		}
	default:
		if v.ReadErr != "" || (v.ProbeErr != "" && !v.ProbeOK && v.LastDump == nil) {
			return RenderBadge(BadgeErr, pal)
		}
	}
	if v.ProbeOK || v.LastDump != nil {
		return RenderBadge(BadgeReady, pal)
	}
	return RenderBadge(BadgeIdle, pal)
}

// RenderLines renders the active NFC tab inside w x h cells.
func (v NFCView) RenderLines(w, h int, pal theme.Palette, tab NFCTab, focused bool) []string {
	switch tab {
	case NFCTabSaved:
		return v.renderSaved(w, h, pal, focused)
	case NFCTabWrite:
		return v.renderWrite(w, h, pal, focused)
	case NFCTabTools:
		return v.renderTools(w, h, pal, focused)
	default:
		return v.renderRead(w, h, pal, focused)
	}
}

func (v NFCView) renderRead(w, h int, pal theme.Palette, focused bool) []string {
	if v.DictMgrOpen && v.DictMgrFromTab == NFCTabRead {
		return v.renderDictManager(w, h, pal, focused)
	}
	if v.Inspecting && v.InspectDump != nil && v.InspectFromTab == NFCTabRead {
		return v.renderInspector(w, h, pal, focused)
	}
	if v.Polling {
		return v.renderPoll(w, h, pal, focused)
	}
	if v.Reading {
		return v.renderReading(w, h, pal)
	}

	lines := []string{
		PaneHeaderMarquee("NFC Reader", v.statusBadge(NFCTabRead, pal), w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	items := v.readMenuItems()
	cur := clampIndex(v.ReadCursor, len(items))
	mut := styleMuted(pal)
	acc := styleAccentPlain(pal)
	visH := h - 1
	if v.ReadErr != "" && visH > 1 {
		visH--
	}
	start, end := ScrollWindow(len(items), cur, visH)
	for i := start; i < end; i++ {
		if items[i].isForm {
			lines = append(lines, FormRow(items[i].label, items[i].tag, 9, i == cur, focused, v.ASCII, acc, w, pal))
			continue
		}
		st := mut
		if items[i].accent {
			st = acc
		}
		lines = append(lines, MenuRow(items[i].label, items[i].tag, i == cur, focused, v.ASCII, st, w, pal))
	}
	if v.ReadErr != "" && len(lines) < h {
		lines = append(lines, styleDangerBold(pal).Render(" "+v.Marquee.Truncate(v.ReadErr, max(4, w-1))))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

type nfcMenuItem struct {
	id     string
	label  string
	tag    string
	isForm bool
	accent bool
}

func (v NFCView) activeKeyListShort() string {
	kl := v.ActiveKeyList()
	name := kl.Name
	switch name {
	case "All (User+Built-in)":
		name = "All"
	case "All Custom":
		name = "Custom"
	}
	return fmt.Sprintf("%s (%d)", name, len(kl.Keys))
}

func (v NFCView) readMenuItems() []nfcMenuItem {
	items := make([]nfcMenuItem, 0, 7)
	if v.LastDump != nil {
		sub := v.LastDump.Subtype
		if sub == "" {
			sub = string(v.LastDump.Family)
		}
		items = append(items, nfcMenuItem{
			id:     "inspect",
			label:  "Inspect Last",
			tag:    v.LastDump.UIDHex("") + " " + sub,
			accent: true,
		})
	}
	kl := v.ActiveKeyList()
	items = append(items,
		nfcMenuItem{id: "read", label: "Read Tag", tag: "Auto"},
		nfcMenuItem{id: "dict", label: "Classic Dict", tag: fmt.Sprintf("%dk", len(kl.Keys))},
		nfcMenuItem{id: "keylist", label: "Key List", tag: v.activeKeyListShort(), isForm: true, accent: true},
		nfcMenuItem{id: "poll", label: "Poll / Log", tag: fmt.Sprintf("%d seen", len(v.PollLog))},
	)
	if v.LastDump != nil {
		items = append(items,
			nfcMenuItem{id: "save", label: "Save .nfc", tag: "Flipper"},
			nfcMenuItem{id: "json", label: "Export .json", tag: "Chameleon"},
		)
	} else {
		items = append(items, nfcMenuItem{id: "probe", label: "Probe Chip", tag: v.chipTag()})
	}
	return items
}

func (v NFCView) renderReading(w, h int, pal theme.Palette) []string {
	stage := v.ReadStage
	if stage == "" {
		stage = "Read"
	}
	if stage == "Dict" || v.ReadProgress.NumSectors > 0 {
		stage = "Crack"
	}
	lines := []string{
		PaneHeaderMarquee("NFC "+stage, RenderBadge(BadgeRun, pal), w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	tag := v.ReadTagSummary
	if tag == "" {
		tag = "Hold tag near RFID2 (<20mm)..."
	}
	if v.ReadProgress.Elapsed > 0 {
		tag += fmt.Sprintf(" · %.1fs", v.ReadProgress.Elapsed.Seconds())
	}
	lines = append(lines, PaneRow("Tag", tag, 5, w, pal))

	p := v.ReadProgress
	if p.NumSectors > 0 {
		keyLine := p.Message
		if p.CurrentKey != "" && p.Total > 0 {
			keyLine = fmt.Sprintf("%s %d/%d", p.CurrentKey, p.Done, p.Total)
		}
		if keyLine == "" {
			keyLine = "Cracking sectors..."
		}
		lines = append(lines, PaneRow("Key", keyLine, 5, w, pal))

		if p.Total > 0 {
			ratio := float64(p.Done) / float64(p.Total)
			pct := int(ratio*100 + 0.5)
			if pct > 100 {
				pct = 100
			}
			pctStr := fmt.Sprintf(" %3d%%", pct)
			barW := max(6, w-1-len(pctStr))
			lines = append(lines, " "+MiniBar(ratio, barW, v.ASCII)+styleSecondary(pal).Render(pctStr))
		}

		lines = append(lines, PaneRowStyled("A", renderSectorMatrix(p.SectorA, p.NumSectors, p.CurrentSector, p.KeysFoundA, w-7, v.ASCII, pal), 5, w, pal))
		lines = append(lines, PaneRowStyled("B", renderSectorMatrix(p.SectorB, p.NumSectors, p.CurrentSector, p.KeysFoundB, w-7, v.ASCII, pal), 5, w, pal))

		if len(lines) < h {
			blkVal := fmt.Sprintf("%d/%d blocks", p.BlocksRead, p.TotalBlocks)
			lines = append(lines, PaneRow("Blk", blkVal, 5, w, pal))
		}
		if len(lines) < h && p.LastHit != "" {
			lines = append(lines, PaneRowStyled("Hit", styleSuccessBold(pal).Render(v.Marquee.Truncate(p.LastHit, max(4, w-7))), 5, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	msg := v.ReadMsg
	if msg == "" {
		msg = "Scanning..."
	}
	lines = append(lines, PaneRow("Stat", msg, 5, w, pal))
	if p.Total > 0 {
		ratio := float64(p.Done) / float64(p.Total)
		lines = append(lines, " "+MiniBar(ratio, max(6, w-2), v.ASCII))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func renderSectorMatrix(found []bool, numSectors, curSector, count, maxW int, ascii bool, pal theme.Palette) string {
	cntStr := fmt.Sprintf(" %d/%d", count, numSectors)
	gridW := maxW - len(cntStr)
	if gridW < 4 {
		return styleText(pal).Render(fmt.Sprintf("%d/%d", count, numSectors))
	}

	fillCh, halfCh, curCh, emptyCh := "█", "▄", "▒", "░"
	if ascii {
		fillCh, halfCh, curCh, emptyCh = "#", "+", "?", "-"
	}
	okSty := styleSuccessBold(pal)
	curSty := styleWarningBold(pal)
	mutSty := styleMuted(pal)

	var sb strings.Builder
	if numSectors <= gridW {
		for s := 0; s < numSectors; s++ {
			has := s < len(found) && found[s]
			switch {
			case has:
				sb.WriteString(okSty.Render(fillCh))
			case s == curSector:
				sb.WriteString(curSty.Render(curCh))
			default:
				sb.WriteString(mutSty.Render(emptyCh))
			}
		}
	} else {
		// Group pairs of sectors (e.g., 40 sectors in 4K -> 20 cells) so all fit on 34-col panes.
		step := (numSectors + gridW - 1) / gridW
		for s := 0; s < numSectors; s += step {
			hits, grp := 0, 0
			hasCur := false
			for j := 0; j < step && s+j < numSectors; j++ {
				grp++
				if s+j < len(found) && found[s+j] {
					hits++
				}
				if s+j == curSector {
					hasCur = true
				}
			}
			switch {
			case hits == grp:
				sb.WriteString(okSty.Render(fillCh))
			case hits > 0:
				sb.WriteString(okSty.Render(halfCh))
			case hasCur:
				sb.WriteString(curSty.Render(curCh))
			default:
				sb.WriteString(mutSty.Render(emptyCh))
			}
		}
	}
	sb.WriteString(styleSecondary(pal).Render(cntStr))
	return sb.String()
}
func (v NFCView) renderPoll(w, h int, pal theme.Palette, focused bool) []string {
	badge := RenderBadge(BadgeRun, pal)
	lines := []string{
		PaneHeaderMarquee("NFC Poll Log", badge, w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if len(v.PollLog) == 0 {
		lines = append(lines, styleMuted(pal).Render(" Hold tag near RFID2 (<20mm)..."))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	cur := clampIndex(v.PollCursor, len(v.PollLog))
	visH := h - 1
	start, end := ScrollWindow(len(v.PollLog), cur, visH)
	mut := styleMuted(pal)
	for i := start; i < end; i++ {
		e := v.PollLog[i]
		tag := fmt.Sprintf("%s x%d", e.Type, e.Count)
		lines = append(lines, MenuRow(nfc.FormatHex(e.UID, ""), tag, i == cur, focused, v.ASCII, mut, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v NFCView) renderSaved(w, h int, pal theme.Palette, focused bool) []string {
	if v.CompareOpen && v.CompareFromTab == NFCTabSaved {
		return v.renderCompare(w, h, pal, focused)
	}
	if v.Inspecting && v.InspectDump != nil && v.InspectFromTab == NFCTabSaved {
		return v.renderInspector(w, h, pal, focused)
	}
	if v.SavedDelete && len(v.Files) > 0 {
		cur := clampIndex(v.SavedCursor, len(v.Files))
		name := filepath.Base(v.Files[cur].Path)
		return RenderConfirm(ConfirmOpts{
			Title:   "Delete NFC Dump",
			Warning: name,
			Detail:  "Removes file from disk",
			Verb:    "Delete",
			Focused: focused,
			ASCII:   v.ASCII,
		}, w, h, pal, v.Marquee)
	}

	badge := RenderInfoBadge(ScrollBadge(clampIndex(v.SavedCursor, len(v.Files)), len(v.Files)), pal)
	lines := []string{
		PaneHeaderMarquee("Saved NFC", badge, w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if len(v.Files) == 0 {
		lines = append(lines, styleMuted(pal).Render(" No .nfc/.json files in nfc/"))
		lines = append(lines, styleMuted(pal).Render(" Read a tag and press e to save"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	cur := clampIndex(v.SavedCursor, len(v.Files))
	visH := h - 1
	start, end := ScrollWindow(len(v.Files), cur, visH)
	mut := styleMuted(pal)
	for i := start; i < end; i++ {
		f := v.Files[i]
		name := filepath.Base(f.Path)
		tag := f.Subtype
		if tag == "" {
			tag = string(f.Family)
		}
		lines = append(lines, MenuRow(name, tag, i == cur, focused, v.ASCII, mut, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v NFCView) renderWrite(w, h int, pal theme.Palette, focused bool) []string {
	if v.WriteConfirmWipe {
		return RenderConfirm(ConfirmOpts{
			Title:   "Wipe / Format Tag",
			Warning: "Erases user pages / sectors",
			Detail:  "Hold target tag near RFID2",
			Verb:    "Wipe",
			Focused: focused,
			ASCII:   v.ASCII,
		}, w, h, pal, v.Marquee)
	}
	if v.WritePromptKind != "" {
		title, sub, extra := "NFC Input", "", "Enter confirm · Esc cancel"
		switch v.WritePromptKind {
		case "uri":
			title = DrillTitle("Write NDEF URI", v.ASCII)
			sub = "URI (e.g. https://example.com):"
		case "text":
			title = DrillTitle("Write NDEF Text", v.ASCII)
			sub = "UTF-8 text payload:"
		case "wifi_ssid":
			title = DrillTitle("Write NDEF WiFi", v.ASCII)
			sub = "Wi-Fi SSID:"
			extra = "Enter next · Esc cancel"
		case "wifi_key":
			title = DrillTitle("Write NDEF WiFi", v.ASCII)
			sub = "Password for " + v.WriteWiFiSSID + " (blank=open):"
		case "magic_uid":
			title = DrillTitle("Set Magic UID", v.ASCII)
			sub = "4-byte hex UID (auto BCC):"
			extra = "DEADBEEF · Gen1A or Gen2 CUID"
		}
		return RenderPrompt(PromptOpts{
			Title:     title,
			Subtitle:  sub,
			Value:     v.WritePromptBuf,
			Cursor:    v.WritePromptEdit.Cursor,
			CursorSet: true,
			Extra:     extra,
			Err:       v.WritePromptErr,
			Focused:   focused,
		}, w, h, pal, v.Marquee)
	}
	if v.Writing {
		lines := []string{
			PaneHeaderMarquee("NFC Write", RenderBadge(BadgeRun, pal), w, pal, v.Marquee),
		}
		if h <= 1 {
			return v.Marquee.SplitLinesPadded(lines, w, h)
		}
		lines = append(lines, PaneRow("Op", v.WriteOpName, 6, w, pal))
		lines = append(lines, PaneRow("Stat", v.WriteStatus, 6, w, pal))
		if v.WriteProg.Total > 0 {
			ratio := float64(v.WriteProg.Done) / float64(v.WriteProg.Total)
			lines = append(lines, " "+MiniBar(ratio, max(6, w-2), v.ASCII))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	lines := []string{
		PaneHeaderMarquee("NFC Write", v.statusBadge(NFCTabWrite, pal), w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	items := v.writeMenuItems()
	cur := clampIndex(v.WriteCursor, len(items))
	visH := h - 1
	if (v.WriteStatus != "" || v.WriteErr != "") && visH > 1 {
		visH--
	}
	start, end := ScrollWindow(len(items), cur, visH)
	mut := styleMuted(pal)
	ok := styleSuccessBold(pal)
	acc := styleAccentPlain(pal)
	for i := start; i < end; i++ {
		it := items[i]
		if it.isForm {
			st := mut
			if it.accent {
				st = ok
			}
			lines = append(lines, FormRow(it.label, it.tag, 9, i == cur, focused, v.ASCII, st, w, pal))
		} else {
			st := mut
			if it.accent {
				st = acc
			}
			lines = append(lines, MenuRow(it.label, it.tag, i == cur, focused, v.ASCII, st, w, pal))
		}
	}
	if v.WriteErr != "" && len(lines) < h {
		lines = append(lines, styleDangerBold(pal).Render(" "+v.Marquee.Truncate(v.WriteErr, max(4, w-1))))
	} else if v.WriteStatus != "" && len(lines) < h {
		lines = append(lines, styleSuccess(pal).Render(" "+v.Marquee.Truncate(v.WriteStatus, max(4, w-1))))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

type nfcWriteItem struct {
	id     string
	label  string
	tag    string
	isForm bool
	accent bool
}

func (v NFCView) cloneSourceLabel() string {
	if v.WriteCloneIdx < 0 && v.LastDump != nil {
		return "Last:" + v.LastDump.UIDHex("")
	}
	if v.WriteCloneIdx >= 0 && v.WriteCloneIdx < len(v.Files) {
		return filepath.Base(v.Files[v.WriteCloneIdx].Path)
	}
	if v.LastDump != nil {
		return "Last:" + v.LastDump.UIDHex("")
	}
	return "None"
}

func (v NFCView) selectedCloneSource() (*nfc.CardDump, bool) {
	if v.WriteCloneIdx < 0 && v.LastDump != nil {
		return v.LastDump, true
	}
	if v.WriteCloneIdx >= 0 && v.WriteCloneIdx < len(v.Files) {
		d := v.Files[v.WriteCloneIdx]
		return &d, true
	}
	if v.LastDump != nil {
		return v.LastDump, true
	}
	return nil, false
}

func (v NFCView) writeMenuItems() []nfcWriteItem {
	blk0Val := "[OFF]"
	if v.WriteCloneBlock0 {
		blk0Val = "[ON Magic]"
	}
	return []nfcWriteItem{
		{id: "uri", label: "NDEF URI", tag: "https://"},
		{id: "text", label: "NDEF Text", tag: "UTF-8"},
		{id: "wifi", label: "NDEF WiFi", tag: "WSC"},
		{id: "source", label: "Source", tag: v.cloneSourceLabel(), isForm: true, accent: true},
		{id: "blk0", label: "Block 0", tag: blk0Val, isForm: true, accent: v.WriteCloneBlock0},
		{id: "clone", label: "Clone Dump", tag: "Write"},
		{id: "uid", label: "Set Magic UID", tag: "Gen1A/2"},
		{id: "wipe", label: "Wipe Tag", tag: "Format"},
	}
}

func (v NFCView) toolsMenuItems() []nfcWriteItem {
	gain := nfc.RxGainPresets[clampIndex(v.RxGainIdx, len(nfc.RxGainPresets))].Label
	magicTag := v.LastMagic
	if magicTag == "" {
		magicTag = "Gen1A/2"
	}
	prngTag := v.LastPRNG
	if prngTag == "" {
		prngTag = "Nonces"
	}
	return []nfcWriteItem{
		{id: "probe", label: "HW Probe", tag: v.chipTag()},
		{id: "gain", label: "Rx Gain", tag: gain, isForm: true, accent: true},
		{id: "magic", label: "Magic Probe", tag: magicTag},
		{id: "prng", label: "PRNG Check", tag: prngTag},
		{id: "pwd", label: "NTAG PWD", tag: "0x1B/Dict"},
		{id: "apdu", label: "APDU Console", tag: "ISO-DEP"},
		{id: "dict", label: "Key Lists", tag: v.activeKeyListShort(), isForm: true, accent: true},
		{id: "compare", label: "Compare Files", tag: "A vs B"},
	}
}

func (v NFCView) renderTools(w, h int, pal theme.Palette, focused bool) []string {
	if v.CompareOpen && v.CompareFromTab == NFCTabTools {
		return v.renderCompare(w, h, pal, focused)
	}
	if v.DictMgrOpen && v.DictMgrFromTab == NFCTabTools {
		return v.renderDictManager(w, h, pal, focused)
	}
	if v.APDUEditing {
		return RenderPrompt(PromptOpts{
			Title:     DrillTitle("Custom APDU", v.ASCII),
			Subtitle:  "Hex APDU (CLA INS P1 P2 [Lc Data Le]):",
			Value:     v.APDUCustomHex,
			Cursor:    v.APDUEdit.Cursor,
			CursorSet: true,
			Extra:     "Enter send · Esc cancel",
			Err:       v.APDUEditErr,
			Focused:   focused,
		}, w, h, pal, v.Marquee)
	}
	if v.APDUConsole {
		return v.renderAPDUConsole(w, h, pal, focused)
	}
	if v.ToolPwdPrompt {
		return RenderPrompt(PromptOpts{
			Title:     DrillTitle("NTAG PWD Auth", v.ASCII),
			Subtitle:  "4-byte hex password (blank = dict):",
			Value:     v.ToolPwdBuf,
			Cursor:    v.ToolPwdEdit.Cursor,
			CursorSet: true,
			Extra:     "e.g. FFFFFFFF · Enter run",
			Err:       v.ToolPwdErr,
			Focused:   focused,
		}, w, h, pal, v.Marquee)
	}

	lines := []string{
		PaneHeaderMarquee("NFC Tools", v.statusBadge(NFCTabTools, pal), w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	items := v.toolsMenuItems()

	cur := clampIndex(v.ToolsCursor, len(items))
	visH := h - 1
	if (v.ToolStatus != "" || v.ToolErr != "") && visH > 1 {
		visH--
	}
	start, end := ScrollWindow(len(items), cur, visH)
	mut := styleMuted(pal)
	acc := styleAccentPlain(pal)
	for i := start; i < end; i++ {
		it := items[i]
		if it.isForm {
			lines = append(lines, FormRow(it.label, it.tag, 8, i == cur, focused, v.ASCII, acc, w, pal))
		} else {
			lines = append(lines, MenuRow(it.label, it.tag, i == cur, focused, v.ASCII, mut, w, pal))
		}
	}
	if v.ToolErr != "" && len(lines) < h {
		lines = append(lines, styleDangerBold(pal).Render(" "+v.Marquee.Truncate(v.ToolErr, max(4, w-1))))
	} else if v.ToolStatus != "" && len(lines) < h {
		lines = append(lines, styleSuccess(pal).Render(" "+v.Marquee.Truncate(v.ToolStatus, max(4, w-1))))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v NFCView) renderAPDUConsole(w, h int, pal theme.Palette, focused bool) []string {
	badge := RenderBadge(BadgeReady, pal)
	if v.APDUBusy {
		badge = RenderBadge(BadgeRun, pal)
	} else if v.APDUErr != "" {
		badge = RenderBadge(BadgeErr, pal)
	}
	lines := []string{
		PaneHeaderMarquee(DrillTitle("APDU Console", v.ASCII), badge, w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	presetName := "Custom"
	hexCmd := v.APDUCustomHex
	if v.APDUPresetIdx < len(nfc.APDUPresets) {
		presetName = nfc.APDUPresets[v.APDUPresetIdx].Name
		hexCmd = nfc.APDUPresets[v.APDUPresetIdx].Hex
	}
	lines = append(lines, FormRow("Preset", presetName, 7, true, focused, v.ASCII, styleAccentPlain(pal), w, pal))
	lines = append(lines, PaneRow("TX", hexCmd, 7, w, pal))
	if v.APDUErr != "" {
		lines = append(lines, styleDangerBold(pal).Render(" "+v.Marquee.Truncate(v.APDUErr, max(4, w-1))))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if v.APDUUID != "" {
		lines = append(lines, PaneRow("UID", v.APDUUID, 7, w, pal))
	}
	if v.APDUSW != "" {
		lines = append(lines, PaneRowStyled("SW", styleSuccessBold(pal).Render(v.APDUSW), 7, w, pal))
	}
	if v.APDURespHex != "" {
		chunkW := max(8, w-2)
		var respLines []string
		for i := 0; i < len(v.APDURespHex); i += chunkW {
			end := min(len(v.APDURespHex), i+chunkW)
			respLines = append(respLines, " "+v.APDURespHex[i:end])
		}
		remH := max(0, h-len(lines))
		scr := clampIndex(v.APDUScroll, len(respLines))
		for i := scr; i < len(respLines) && len(lines) < h; i++ {
			lines = append(lines, styleText(pal).Render(respLines[i]))
		}
		_ = remH
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v NFCView) renderInspector(w, h int, pal theme.Palette, focused bool) []string {
	d := *v.InspectDump
	if v.InspectRescan {
		return v.renderInspectRescan(w, h, pal, focused)
	}
	if v.InspectInSec && d.Family == FamilyClassicOr(d.Family) {
		return v.renderClassicSectorDetail(w, h, pal, focused, d)
	}

	pageNames := v.inspectorPages(d)
	page := pageNames[clampIndex(int(v.InspectPage), len(pageNames))]
	badge := RenderInfoBadge(page, pal)
	title := DrillTitle(d.UIDHex(""), v.ASCII)
	lines := []string{
		PaneHeaderMarquee(title, badge, w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	rows := v.buildInspectorRows(d, page, w, pal)
	visH := h - 1
	scr := clampIndex(v.InspectScroll, max(1, len(rows)-visH+1))
	end := min(len(rows), scr+visH)
	for i := scr; i < end; i++ {
		lines = append(lines, rows[i])
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func FamilyClassicOr(f nfc.CardFamily) nfc.CardFamily {
	if f == nfc.FamilyMifareClassic {
		return f
	}
	return nfc.CardFamily("")
}

func (v NFCView) inspectorPages(d nfc.CardDump) []string {
	switch d.Family {
	case nfc.FamilyMifareClassic:
		return []string{"Info", "Sectors", "Hex", "Keys"}
	case nfc.FamilyUltralight:
		return []string{"Info", "NDEF", "Pages"}
	default:
		return []string{"Info", "Data"}
	}
}

func (v NFCView) buildInspectorRows(d nfc.CardDump, page string, w int, pal theme.Palette) []string {
	var rows []string
	switch page {
	case "Info":
		typ := d.DeviceType
		if d.Subtype != "" && d.Subtype != typ {
			typ += " " + d.Subtype
		}
		rows = append(rows, PaneRow("Type", typ, 7, w, pal))
		rows = append(rows, PaneRow("UID", d.UIDHex(" "), 7, w, pal))
		rows = append(rows, PaneRow("RF", fmt.Sprintf("ATQA %02X%02X SAK %02X", d.ATQA[0], d.ATQA[1], d.SAK), 7, w, pal))
		if len(d.ATS) > 0 {
			rows = append(rows, PaneRow("ATS", nfc.FormatHex(d.ATS, " "), 7, w, pal))
		}
		if d.MagicType != "" {
			rows = append(rows, PaneRowStyled("Magic", styleWarningBold(pal).Render(d.MagicType), 7, w, pal))
		}
		if d.PRNGType != "" {
			rows = append(rows, PaneRow("PRNG", d.PRNGType, 7, w, pal))
		}
		if d.Family == nfc.FamilyMifareClassic {
			ka, kb, br := 0, 0, 0
			for _, sk := range d.SectorKeys {
				if sk.HasKeyA {
					ka++
				}
				if sk.HasKeyB {
					kb++
				}
			}
			for _, b := range d.Blocks {
				if len(b) == 16 {
					br++
				}
			}
			rows = append(rows, PaneRow("Keys", fmt.Sprintf("A:%d/%d B:%d/%d", ka, len(d.SectorKeys), kb, len(d.SectorKeys)), 7, w, pal))
			rows = append(rows, PaneRow("Blocks", fmt.Sprintf("%d/%d read", br, len(d.Blocks)), 7, w, pal))
		}
		if d.Family == nfc.FamilyUltralight {
			rows = append(rows, PaneRow("Pages", fmt.Sprintf("%d/%d read", d.PagesRead, d.PagesTotal), 7, w, pal))
			if d.HasPassword {
				rows = append(rows, PaneRow("PWD", fmt.Sprintf("%s (PACK %s)", nfc.FormatHex(d.Password[:], ""), nfc.FormatHex(d.Pack[:], "")), 7, w, pal))
			}
			if d.HasCounters {
				rows = append(rows, PaneRow("Cnt", fmt.Sprintf("%d / %d / %d", d.Counters[0], d.Counters[1], d.Counters[2]), 7, w, pal))
			}
			if d.HasSignature {
				rows = append(rows, PaneRow("Sig", nfc.FormatHex(d.Signature[:8], "")+"...", 7, w, pal))
			}
		}
		if d.NDEF != nil && len(d.NDEF.Records) > 0 {
			rows = append(rows, PaneRowStyled("NDEF", styleSuccess(pal).Render(d.NDEF.Records[0].Summary), 7, w, pal))
		}

	case "Sectors":
		for s := 0; s < len(d.SectorKeys); s++ {
			sk := d.SectorKeys[s]
			aMark, bMark := "--", "--"
			if sk.HasKeyA {
				aMark = "A"
			}
			if sk.HasKeyB {
				bMark = "B"
			}
			tag := fmt.Sprintf("[%s/%s]", aMark, bMark)
			first, cnt := nfc.SectorBlocks(s)
			trIdx := first + cnt - 1
			if trIdx < len(d.Blocks) && len(d.Blocks[trIdx]) == 16 {
				tr := nfc.ParseSectorTrailer(d.Blocks[trIdx])
				if tr.Valid {
					tag += " " + strings.Fields(tr.Blocks[0].Summary)[0]
				}
			}
			lbl := fmt.Sprintf("Sec %02d", s)
			rows = append(rows, MenuRow(lbl, tag, s == v.InspectSector, true, v.ASCII, styleMuted(pal), w, pal))
		}

	case "Hex":
		for b, blk := range d.Blocks {
			if len(blk) == 16 {
				rows = append(rows, fmt.Sprintf("%02X:%s", b, nfc.FormatHex(blk, "")))
			} else {
				rows = append(rows, styleMuted(pal).Render(fmt.Sprintf("%02X: ?? ?? ?? ?? ?? ?? ?? ??", b)))
			}
		}

	case "Keys":
		for s, sk := range d.SectorKeys {
			ka, kb := "????????????", "????????????"
			if sk.HasKeyA {
				ka = nfc.FormatHex(sk.KeyA[:], "")
			}
			if sk.HasKeyB {
				kb = nfc.FormatHex(sk.KeyB[:], "")
			}
			if w < 40 {
				rows = append(rows, PaneRow(fmt.Sprintf("S%02d", s), ka+" "+kb, 4, w, pal))
			} else {
				rows = append(rows, PaneRow(fmt.Sprintf("S%02d", s), ka+" / "+kb, 4, w, pal))
			}
		}

	case "NDEF":
		if d.NDEF == nil || len(d.NDEF.Records) == 0 {
			rows = append(rows, styleMuted(pal).Render(" No NDEF records found"))
		} else {
			for i, r := range d.NDEF.Records {
				rows = append(rows, PaneRow(fmt.Sprintf("Rec %d", i+1), r.Type, 6, w, pal))
				rows = append(rows, PaneRow("Val", r.Summary, 6, w, pal))
			}
		}

	case "Pages":
		for i, pg := range d.Pages {
			if len(pg) == 4 {
				rows = append(rows, fmt.Sprintf("P%03d: %s  %s", i, nfc.FormatHex(pg, " "), printableASCII(pg)))
			} else {
				rows = append(rows, styleMuted(pal).Render(fmt.Sprintf("P%03d: ?? ?? ?? ??", i)))
			}
		}

	case "Data":
		if d.DESFire != nil {
			df := d.DESFire
			rows = append(rows, PaneRow("Model", df.ModelStr, 7, w, pal))
			rows = append(rows, PaneRow("HW/SW", fmt.Sprintf("v%d.%d / v%d.%d", df.HWMajor, df.HWMinor, df.SWMajor, df.SWMinor), 7, w, pal))
			rows = append(rows, PaneRow("Prod", fmt.Sprintf("W%02X / 20%02X", df.ProdWeek, df.ProdYear), 7, w, pal))
			rows = append(rows, PaneRow("Batch", nfc.FormatHex(df.BatchNo[:], ""), 7, w, pal))
			for i, aid := range df.AIDs {
				rows = append(rows, PaneRow(fmt.Sprintf("AID %d", i+1), nfc.FormatHex(aid[:], ""), 7, w, pal))
			}
		}
		if d.EMV != nil {
			e := d.EMV
			if e.AppLabel != "" {
				rows = append(rows, PaneRow("App", e.AppLabel, 7, w, pal))
			}
			if len(e.AID) > 0 {
				rows = append(rows, PaneRow("AID", nfc.FormatHex(e.AID, ""), 7, w, pal))
			}
			if e.PAN != "" {
				pan := e.MaskedPAN()
				if v.InspectReveal {
					pan = e.PAN
				}
				rows = append(rows, PaneRow("PAN", pan, 7, w, pal))
			}
			if e.Expiry != "" {
				rows = append(rows, PaneRow("Exp", e.Expiry, 7, w, pal))
			}
			if e.Cardholder != "" {
				rows = append(rows, PaneRow("Name", e.Cardholder, 7, w, pal))
			}
			if e.CountryCode != "" {
				rows = append(rows, PaneRow("Ctry", e.CountryCode, 7, w, pal))
			}
			for i, rec := range e.Records {
				rows = append(rows, PaneRow(fmt.Sprintf("Rec %d", i+1), rec, 7, w, pal))
			}
		}
		if d.NDEF != nil && len(d.NDEF.Records) > 0 {
			for i, r := range d.NDEF.Records {
				rows = append(rows, PaneRow(fmt.Sprintf("NDEF%d", i+1), r.Summary, 7, w, pal))
			}
		}
		if len(rows) == 0 {
			rows = append(rows, styleMuted(pal).Render(" No extra ISO-DEP records"))
		}
	}
	return rows
}

func (v NFCView) renderInspectRescan(w, h int, pal theme.Palette, focused bool) []string {
	lines := []string{
		PaneHeaderMarquee(DrillTitle("Rescan Card", v.ASCII), RenderBadge(BadgeReady, pal), w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	total := len(v.KeyLists) + 1 // +1 for Keep Found toggle row
	cur := clampIndex(v.InspectRescanCur, total)
	visH := h - 1
	start, end := ScrollWindow(total, cur, visH)
	acc := styleAccentPlain(pal)
	mut := styleMuted(pal)
	ok := styleSuccessBold(pal)
	for i := start; i < end; i++ {
		if i == 0 {
			val := "[OFF]"
			st := mut
			if v.InspectRescanKeep {
				val = "[ON]"
				st = ok
			}
			lines = append(lines, FormRow("Keep Keys", val, 10, i == cur, focused, v.ASCII, st, w, pal))
			continue
		}
		kl := v.KeyLists[i-1]
		tag := fmt.Sprintf("%dk", len(kl.Keys))
		st := mut
		if i-1 == v.KeyListIdx {
			tag = "* " + tag
			st = acc
		}
		lines = append(lines, MenuRow(kl.Name, tag, i == cur, focused, v.ASCII, st, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v NFCView) renderClassicSectorDetail(w, h int, pal theme.Palette, focused bool, d nfc.CardDump) []string {
	s := clampIndex(v.InspectSector, len(d.SectorKeys))
	first, cnt := nfc.SectorBlocks(s)
	lines := []string{
		PaneHeaderMarquee(DrillTitle(fmt.Sprintf("Sector %02d", s), v.ASCII), RenderInfoBadge(fmt.Sprintf("B%d-%d", first, first+cnt-1), pal), w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	var rows []string
	for i := 0; i < cnt; i++ {
		b := first + i
		if b < len(d.Blocks) && len(d.Blocks[b]) == 16 {
			blk := d.Blocks[b]
			rows = append(rows, fmt.Sprintf("B%02X %s", b, nfc.FormatHex(blk, "")))
			if vb, ok := nfc.ParseValueBlock(blk); ok {
				rows = append(rows, PaneRow("Val", fmt.Sprintf("%d (adr %02X)", vb.Value, vb.Addr), 5, w, pal))
			}
			if i == cnt-1 {
				tr := nfc.ParseSectorTrailer(blk)
				if tr.Valid {
					rows = append(rows, PaneRow("D0", tr.Blocks[0].Summary, 5, w, pal))
					rows = append(rows, PaneRow("Tr", tr.Blocks[3].Summary, 5, w, pal))
				}
			}
		} else {
			rows = append(rows, styleMuted(pal).Render(fmt.Sprintf("B%02X ????????????????????????????????", b)))
		}
	}
	visH := h - 1
	scr := clampIndex(v.InspectScroll, max(1, len(rows)-visH+1))
	for i := scr; i < len(rows) && len(lines) < h; i++ {
		lines = append(lines, rows[i])
	}
	_ = focused
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func printableASCII(b []byte) string {
	var out strings.Builder
	for _, c := range b {
		if c >= 0x20 && c <= 0x7E {
			out.WriteByte(c)
		} else {
			out.WriteByte('.')
		}
	}
	return out.String()
}

func (v NFCView) hasLastClassicKeys() bool {
	if v.LastDump == nil || v.LastDump.Family != nfc.FamilyMifareClassic {
		return false
	}
	for _, sk := range v.LastDump.SectorKeys {
		if sk.HasKeyA || sk.HasKeyB {
			return true
		}
	}
	return false
}

func (v NFCView) dictMgrRows() []nfcMenuItem {
	rows := []nfcMenuItem{
		{id: "new", label: "+ New Key List", tag: ".dic", accent: true},
	}
	if v.hasLastClassicKeys() {
		rows = append(rows, nfcMenuItem{id: "import", label: "+ Save Last Keys", tag: v.LastDump.UIDHex(""), accent: true})
	}
	active := v.ActiveKeyList().Name
	for _, kl := range v.KeyLists {
		tag := fmt.Sprintf("%dk", len(kl.Keys))
		if kl.Name == active {
			tag = "* " + tag
		}
		rows = append(rows, nfcMenuItem{
			id:     "list",
			label:  kl.Name,
			tag:    tag,
			accent: kl.Name == active,
		})
	}
	return rows
}

func (v NFCView) renderDictManager(w, h int, pal theme.Palette, focused bool) []string {
	if v.DictMgrAddKeyPrompt {
		return RenderPrompt(PromptOpts{
			Title:     DrillTitle("Add Key (Hex)", v.ASCII),
			Subtitle:  "12 hex chars for " + v.DictMgrEditName + ":",
			Value:     v.DictMgrAddKeyInput,
			Cursor:    v.DictMgrAddKeyEdit.Cursor,
			CursorSet: true,
			Extra:     "e.g. A0B1C2D3E4F5 · Enter save",
			Err:       v.DictMgrAddKeyErr,
			Focused:   focused,
		}, w, h, pal, v.Marquee)
	}
	if v.DictMgrNewPrompt {
		return RenderPrompt(PromptOpts{
			Title:     DrillTitle("New Key List", v.ASCII),
			Subtitle:  "File name in nfc/dictionaries/:",
			Value:     v.DictMgrNewInput,
			Cursor:    v.DictMgrNewEdit.Cursor,
			CursorSet: true,
			Extra:     "e.g. office.dic · Enter create",
			Err:       v.DictMgrNewErr,
			Focused:   focused,
		}, w, h, pal, v.Marquee)
	}
	if v.DictMgrDelConfirm {
		rows := v.dictMgrRows()
		cur := clampIndex(v.DictMgrCursor, len(rows))
		return RenderConfirm(ConfirmOpts{
			Title:   "Delete Key List",
			Warning: rows[cur].label,
			Detail:  "Removes custom .dic file",
			Verb:    "Delete",
			Focused: focused,
			ASCII:   v.ASCII,
		}, w, h, pal, v.Marquee)
	}
	if v.DictMgrEditPath != "" {
		badge := RenderInfoBadge(fmt.Sprintf("%d keys", len(v.DictMgrEditKeys)), pal)
		lines := []string{
			PaneHeaderMarquee(DrillTitle(v.DictMgrEditName, v.ASCII), badge, w, pal, v.Marquee),
		}
		if h <= 1 {
			return v.Marquee.SplitLinesPadded(lines, w, h)
		}
		total := 1 + len(v.DictMgrEditKeys)
		cur := clampIndex(v.DictMgrEditCursor, total)
		visH := h - 1
		start, end := ScrollWindow(total, cur, visH)
		acc := styleAccentPlain(pal)
		mut := styleMuted(pal)
		for i := start; i < end; i++ {
			if i == 0 {
				lines = append(lines, MenuRow("+ Add Key (Hex)", "12 hex", i == cur, focused, v.ASCII, acc, w, pal))
				continue
			}
			k := v.DictMgrEditKeys[i-1]
			lines = append(lines, MenuRow(nfc.FormatHex(k[:], ""), fmt.Sprintf("#%d", i), i == cur, focused, v.ASCII, mut, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	badge := RenderInfoBadge(fmt.Sprintf("%d files", v.DictStats.UserFiles), pal)
	lines := []string{
		PaneHeaderMarquee(DrillTitle("Key Lists", v.ASCII), badge, w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	rows := v.dictMgrRows()
	cur := clampIndex(v.DictMgrCursor, len(rows))
	visH := h - 1
	start, end := ScrollWindow(len(rows), cur, visH)
	acc := styleAccentPlain(pal)
	mut := styleMuted(pal)
	for i := start; i < end; i++ {
		st := mut
		if rows[i].accent {
			st = acc
		}
		lines = append(lines, MenuRow(rows[i].label, rows[i].tag, i == cur, focused, v.ASCII, st, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v *NFCView) StopRead() {
	if v.ReadCancel != nil {
		v.ReadCancel()
		v.ReadCancel = nil
	}
	v.Reading = false
}

func (v *NFCView) StopPoll() {
	if v.PollCancel != nil {
		v.PollCancel()
		v.PollCancel = nil
	}
	v.Polling = false
}

func (v *NFCView) StopWrite() {
	if v.WriteCancel != nil {
		v.WriteCancel()
		v.WriteCancel = nil
	}
	v.Writing = false
}

func (v *NFCView) StopAll() {
	v.StopRead()
	v.StopPoll()
	v.StopWrite()
}
