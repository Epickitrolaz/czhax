package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/config"
	"github.com/czhax/czhax/internal/nfc"
)

func TestNFCViewsAllSizesAndStates(t *testing.T) {
	sizes := []struct {
		name string
		w, h int
	}{
		{"CZ_53x14", 53, 14},
		{"CZ_45x10", 45, 10},
		{"CZ_40x10", 40, 10},
		{"Wide_100x30", 100, 30},
	}

	dumpClassic := nfc.CardDump{
		ReadAt:     time.Now(),
		Family:     nfc.FamilyMifareClassic,
		DeviceType: "Mifare Classic",
		Subtype:    "1K",
		UID:        []byte{0xDE, 0xAD, 0xBE, 0xEF},
		ATQA:       [2]byte{0x04, 0x00},
		SAK:        0x08,
		MifareSize: "1K",
		MagicType:  "Gen1A",
		PRNGType:   "Static",
		Blocks:     make([][]byte, 64),
		SectorKeys: make([]nfc.SectorKeyPair, 16),
	}
	dumpClassic.Blocks[0] = make([]byte, 16)
	tr := nfc.DefaultTransportTrailer([6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF})
	dumpClassic.Blocks[3] = tr[:]
	dumpClassic.SectorKeys[0] = nfc.SectorKeyPair{HasKeyA: true, HasKeyB: true, KeyA: [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, KeyB: [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}}

	dumpEMV := nfc.CardDump{
		ReadAt:     time.Now(),
		Family:     nfc.FamilyEMV,
		DeviceType: "EMV",
		Subtype:    "VISA CREDIT",
		UID:        []byte{0x01, 0x02, 0x03, 0x04},
		ATQA:       [2]byte{0x00, 0x04},
		SAK:        0x20,
		ATS:        []byte{0x05, 0x78, 0x80, 0x70, 0x02},
		EMV: &nfc.EMVInfo{
			AID:      []byte{0xA0, 0x00, 0x00, 0x00, 0x03, 0x10, 0x10},
			AppLabel: "VISA CREDIT",
			PAN:      "4111111111111111",
			Expiry:   "12/28",
		},
	}

	for _, sz := range sizes {
		cfg := config.Default()
		cfg.WorkDir = t.TempDir()
		m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.7.0")
		next, _ := m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(AppModel)

		m.ActiveView = ViewNFC
		m.Focus = FocusContent
		m.NFC.ProbeOK = true
		m.NFC.Chip = nfc.ChipInfo{Version: 0x15, Name: "WS1850S (RFID2)", Addr: 0x28}
		m.NFC.LastDump = &dumpClassic
		m.NFC.Files = []nfc.CardDump{dumpClassic, dumpEMV}

		// Read tab idle + reading + polling
		m.ActiveTabs[ViewNFC] = int(NFCTabRead)
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/ReadIdle")

		m.NFC.Reading = true
		m.NFC.ReadStage = "Crack"
		m.NFC.ReadTagSummary = "4A5E3135 1K"
		m.NFC.ReadMsg = "Key 4/96"
		m.NFC.ReadProgress = nfc.ReadProgress{
			Done:          4,
			Total:         96,
			KeysFoundA:    3,
			KeysFoundB:    2,
			BlocksRead:    12,
			TotalBlocks:   64,
			NumSectors:    16,
			CurrentSector: 3,
			CurrentKey:    "A0A1A2A3A4A5",
			LastHit:       "S00 A:A0A1A2A3A4A5",
			Elapsed:       1800 * time.Millisecond,
			SectorA:       []bool{true, true, false, false, true},
			SectorB:       []bool{true, false, true},
		}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/Reading")
		// Also test 4K (40 sectors) grid grouping on all viewport sizes
		m.NFC.ReadProgress.NumSectors = 40
		m.NFC.ReadProgress.TotalBlocks = 256
		m.NFC.ReadProgress.SectorA = make([]bool, 40)
		m.NFC.ReadProgress.SectorB = make([]bool, 40)
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/Reading4K")
		m.NFC.Reading = false

		m.NFC.Polling = true
		m.NFC.PollLog = []nfc.TagLogEntry{{Time: time.Now(), UID: []byte{0x04, 0xAA, 0xBB, 0xCC}, Type: "NTAG215", Count: 3}}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/Polling")
		m.NFC.Polling = false

		// Inspector pages + sector drill
		m.NFC.Inspecting = true
		m.NFC.InspectFromTab = NFCTabRead
		m.NFC.InspectDump = &dumpClassic
		for pg := nfcPageInfo; pg < nfcPageCount; pg++ {
			m.NFC.InspectPage = pg
			assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/InspectClassic")
		}
		m.NFC.InspectInSec = true
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/InspectSector")
		m.NFC.InspectInSec = false
		m.NFC.InspectRescan = true
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/InspectRescan")
		m.NFC.InspectRescan = false

		m.NFC.InspectDump = &dumpEMV
		m.NFC.InspectPage = nfcPageData
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/InspectEMV")
		m.NFC.Inspecting = false

		// Saved tab + delete confirm + side-by-side Compare
		m.ActiveTabs[ViewNFC] = int(NFCTabSaved)
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/Saved")
		m.NFC.SavedDelete = true
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/SavedDelete")
		m.NFC.SavedDelete = false

		dumpClassicB := dumpClassic
		dumpClassicB.Path = filepath.Join(t.TempDir(), "copy.nfc")
		dumpClassicB.Blocks = append([][]byte(nil), dumpClassic.Blocks...)
		dumpClassicB.Blocks[1] = []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10}
		dumpClassicB.SectorKeys = append([]nfc.SectorKeyPair(nil), dumpClassic.SectorKeys...)
		dumpClassicB.SectorKeys[0].KeyB = [6]byte{0xA0, 0xA1, 0xA2, 0xA3, 0xA4, 0xA5}
		m.NFC.Files = []nfc.CardDump{dumpClassic, dumpClassicB}
		m.NFC.openCompareSetup(NFCTabSaved, 0)
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/CompareSetup")
		m.NFC.runCompare()
		m.NFC.CompareMode = nfcCmpModeData
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/CompareData")
		m.NFC.CompareMode = nfcCmpModeKeys
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/CompareKeys")
		m.NFC.CompareMode = nfcCmpModeMeta
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/CompareMeta")
		m.NFC.CompareMode = nfcCmpModeData
		m.NFC.CompareDetail = true
		m.NFC.CompareDetailUnit = 1
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/CompareDetail")
		m.NFC.CompareOpen = false
		m.NFC.CompareDetail = false
		m.NFC.CompareResult = nil
		m.NFC.Files = []nfc.CardDump{dumpClassic, dumpEMV}

		// Write tab + prompts + wipe confirm + writing
		m.ActiveTabs[ViewNFC] = int(NFCTabWrite)
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/Write")
		for _, kind := range []string{"uri", "text", "wifi_ssid", "wifi_key", "magic_uid"} {
			m.NFC.WritePromptKind = kind
			m.NFC.WritePromptBuf = "test"
			assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/WritePrompt_"+kind)
		}
		m.NFC.WritePromptKind = ""
		m.NFC.WriteConfirmWipe = true
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/WriteWipeConfirm")
		m.NFC.WriteConfirmWipe = false
		m.NFC.Writing = true
		m.NFC.WriteOpName = "Clone DEADBEEF"
		m.NFC.WriteStatus = "Write 8/16"
		m.NFC.WriteProg = nfc.ReadProgress{Done: 8, Total: 16}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/Writing")
		m.NFC.Writing = false

		// Tools tab + PWD prompt + APDU console
		m.ActiveTabs[ViewNFC] = int(NFCTabTools)
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/Tools")
		m.NFC.ToolPwdPrompt = true
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/ToolsPwd")
		m.NFC.ToolPwdPrompt = false
		m.NFC.APDUConsole = true
		m.NFC.APDUUID = "01 02 03 04"
		m.NFC.APDUSW = "9000 OK"
		m.NFC.APDURespHex = "6F 10 84 0E 32 50 41 59 2E 53 59 53 2E 44 44 46 30 31 90 00"
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/APDU")
		m.NFC.APDUEditing = true
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/APDUEdit")
		m.NFC.APDUEditing = false
		m.NFC.APDUConsole = false

		// Key Lists Manager states
		m.NFC.DictMgrOpen = true
		m.NFC.DictMgrFromTab = NFCTabTools
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/DictMgr")
		m.NFC.DictMgrNewPrompt = true
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/DictMgrNew")
		m.NFC.DictMgrNewPrompt = false
		m.NFC.DictMgrEditPath = filepath.Join(m.NFC.DictDir, "test.dic")
		m.NFC.DictMgrEditName = "test.dic"
		m.NFC.DictMgrEditKeys = [][6]byte{{0xCA, 0xFE, 0xBA, 0xBE, 0x12, 0x34}}
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/DictMgrEdit")
		m.NFC.DictMgrAddKeyPrompt = true
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/DictMgrAddKey")
		m.NFC.DictMgrAddKeyPrompt = false
		m.NFC.DictMgrEditPath = ""
		m.NFC.DictMgrDelConfirm = true
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/DictMgrDel")
		m.NFC.DictMgrDelConfirm = false
		m.NFC.DictMgrOpen = false

		// ASCII border mode check
		m.Cfg.Border = config.BorderAscii
		m.ActiveTabs[ViewNFC] = int(NFCTabRead)
		assertFitsBounds(t, m.View(), sz.w, sz.h, sz.name+"/NFC/ASCII")
	}
}

func TestNFCNavigationAndSaveFlow(t *testing.T) {
	cfg := config.Default()
	cfg.WorkDir = t.TempDir()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.7.0")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 53, Height: 14})
	m = next.(AppModel)

	m.ActiveView = ViewNFC
	m.Focus = FocusContent
	m.ActiveTabs[ViewNFC] = int(NFCTabRead)

	// Simulate completed read message -> opens Inspector automatically.
	d := nfc.CardDump{
		Family:     nfc.FamilyUltralight,
		DeviceType: "NTAG/Ultralight",
		Subtype:    "NTAG213",
		UID:        []byte{0x04, 0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0x01},
		ATQA:       [2]byte{0x44, 0x00},
		SAK:        0x00,
		PagesTotal: 45,
		PagesRead:  45,
		Pages:      [][]byte{{0x04, 0xAA, 0xBB, 0x89}},
	}
	m.NFC.Reading = true
	m.NFC.ReadSeq = 1
	nextM, _, handled := m.handleNFCAsyncMsg(nfcReadUpdateMsg{
		seq: 1,
		u:   nfcReadUpdate{done: true, prog: nfc.ReadProgress{Dump: &d}},
	})
	if !handled {
		t.Fatal("expected nfcReadUpdateMsg to be handled")
	}
	m = nextM
	if !m.NFC.Inspecting || m.NFC.LastDump == nil {
		t.Fatal("expected Inspector to open after read")
	}

	// Press 'e' to open SaveDialog and Enter to save .nfc file.
	m = sendKey(m, "e")
	if !m.Save.Active || m.Save.Ext != ".nfc" {
		t.Fatalf("expected active .nfc SaveDialog, got %+v", m.Save)
	}
	m, cmd := func() (AppModel, tea.Cmd) {
		nxt, c := m.handleSaveKey(tea.KeyMsg{Type: tea.KeyEnter})
		return nxt.(AppModel), c
	}()
	if cmd == nil {
		t.Fatal("expected save command")
	}
	saveMsg := cmd()
	mNext, _ := m.Update(saveMsg)
	m = mNext.(AppModel)
	if len(m.NFC.Files) != 1 || !strings.HasSuffix(m.NFC.Files[0].Path, ".nfc") {
		t.Fatalf("expected 1 saved .nfc file, got %+v", m.NFC.Files)
	}

	// Esc closes Inspector, second Esc returns to FocusTabs.
	m = sendKey(m, "esc")
	if m.NFC.Inspecting || m.Focus != FocusContent {
		t.Fatalf("expected Inspector closed and FocusContent retained, got inspecting=%v focus=%v", m.NFC.Inspecting, m.Focus)
	}
	m = sendKey(m, "esc")
	if m.Focus != FocusTabs {
		t.Fatalf("expected FocusTabs on second Esc, got %v", m.Focus)
	}
}

func TestNFCNoNavKeyConflicts(t *testing.T) {
	modes := []config.NavKeyMode{config.NavWASD, config.NavArrowsVim, config.NavFnSoft, config.NavArrows}
	d := nfc.CardDump{
		Path:       filepath.Join(t.TempDir(), "card.nfc"),
		Family:     nfc.FamilyMifareClassic,
		DeviceType: "Mifare Classic",
		Subtype:    "1K",
		UID:        []byte{0xDE, 0xAD, 0xBE, 0xEF},
		MifareSize: "1K",
		SectorKeys: make([]nfc.SectorKeyPair, 16),
		Blocks:     make([][]byte, 64),
	}

	for _, mode := range modes {
		cfg := config.Default()
		cfg.WorkDir = t.TempDir()
		cfg.NavMode = mode
		m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.7.6")
		next, _ := m.Update(tea.WindowSizeMsg{Width: 53, Height: 14})
		m = next.(AppModel)

		m.ActiveView = ViewNFC
		m.Focus = FocusContent
		m.NFC.LastDump = &d
		m.NFC.Files = []nfc.CardDump{d, d}

		// 1. Read menu: 'e' saves .nfc, 'o' exports .json, and WASD/Vim nav keys do not trigger save.
		m.ActiveTabs[ViewNFC] = int(NFCTabRead)
		if mode == config.NavWASD {
			m = sendKey(m, "s")
			if m.Save.Active {
				t.Fatalf("[%s] 's' in Read should navigate down, not open SaveDialog", mode)
			}
			if m.NFC.ReadCursor != 1 {
				t.Fatalf("[%s] 's' in Read did not move cursor down (got %d)", mode, m.NFC.ReadCursor)
			}
		}
		m = sendKey(m, "e")
		if !m.Save.Active || m.Save.Ext != ".nfc" {
			t.Fatalf("[%s] 'e' in Read failed to open .nfc SaveDialog", mode)
		}
		m = sendKey(m, "esc")
		m = sendKey(m, "o")
		if !m.Save.Active || m.Save.Ext != ".json" {
			t.Fatalf("[%s] 'o' in Read failed to open .json SaveDialog", mode)
		}
		m = sendKey(m, "esc")

		// 2. Saved tab: 'c' sends to Write/Clone, 'x' confirms delete; 'w'/'s' navigate in NavWASD.
		m.ActiveTabs[ViewNFC] = int(NFCTabSaved)
		m.NFC.SavedCursor = 0
		if mode == config.NavWASD {
			m = sendKey(m, "s")
			if m.NFC.SavedCursor != 1 {
				t.Fatalf("[%s] 's' in Saved did not move down (got %d)", mode, m.NFC.SavedCursor)
			}
			m = sendKey(m, "w")
			if m.ActiveTabs[ViewNFC] != int(NFCTabSaved) || m.NFC.SavedCursor != 0 {
				t.Fatalf("[%s] 'w' in Saved should move up, not clone (tab=%d cur=%d)", mode, m.ActiveTabs[ViewNFC], m.NFC.SavedCursor)
			}
		}
		m = sendKey(m, "x")
		if !m.NFC.SavedDelete {
			t.Fatalf("[%s] 'x' in Saved did not open delete confirm", mode)
		}
		m = sendKey(m, "esc")
		m = sendKey(m, "c")
		if m.ActiveTabs[ViewNFC] != int(NFCTabWrite) {
			t.Fatalf("[%s] 'c' in Saved did not switch to Write tab", mode)
		}

		// 3. Inspector: 'e' saves .nfc, 'o' exports .json, 'c' clones; 'w'/'s'/'j'/'k' navigate.
		m.ActiveTabs[ViewNFC] = int(NFCTabRead)
		m.NFC.Inspecting = true
		m.NFC.InspectFromTab = NFCTabRead
		m.NFC.InspectDump = &d
		m.NFC.InspectPage = nfcPageInfo

		if mode == config.NavWASD {
			m = sendKey(m, "d")
			if m.NFC.InspectPage != nfcPageData {
				t.Fatalf("[%s] 'd' in Inspector did not advance page", mode)
			}
			m = sendKey(m, "a")
			if m.NFC.InspectPage != nfcPageInfo {
				t.Fatalf("[%s] 'a' in Inspector did not go to previous page", mode)
			}
		}
		if mode == config.NavArrowsVim {
			m = sendKey(m, "l")
			if m.NFC.InspectPage != nfcPageData {
				t.Fatalf("[%s] 'l' in Inspector did not advance page", mode)
			}
			m = sendKey(m, "j")
			if m.Save.Active {
				t.Fatalf("[%s] 'j' in Inspector must navigate, not open SaveDialog", mode)
			}
		}
		m = sendKey(m, "e")
		if !m.Save.Active || m.Save.Ext != ".nfc" {
			t.Fatalf("[%s] 'e' in Inspector failed to open .nfc SaveDialog", mode)
		}
		m = sendKey(m, "esc")
		m = sendKey(m, "o")
		if !m.Save.Active || m.Save.Ext != ".json" {
			t.Fatalf("[%s] 'o' in Inspector failed to open .json SaveDialog", mode)
		}
		m = sendKey(m, "esc")
		m = sendKey(m, "c")
		if m.NFC.Inspecting || m.ActiveTabs[ViewNFC] != int(NFCTabWrite) {
			t.Fatalf("[%s] 'c' in Inspector failed to jump to Write/Clone", mode)
		}

		// 4. Compare view: 'm' cycles mode, 'f' toggles diff filter, 'u' swaps A/B, and nav keys navigate.
		m.ActiveTabs[ViewNFC] = int(NFCTabSaved)
		dA := d
		dB := d
		dB.Blocks = make([][]byte, 64)
		dB.Blocks[0] = make([]byte, 16)
		dB.Blocks[0][0] = 0xAA
		if err := nfc.SaveNFCFile(filepath.Join(m.NFC.Dir, "a.nfc"), dA); err != nil {
			t.Fatal(err)
		}
		if err := nfc.SaveNFCFile(filepath.Join(m.NFC.Dir, "b.nfc"), dB); err != nil {
			t.Fatal(err)
		}
		m.NFC.ReloadSaved()
		m.NFC.LastDump = nil
		m.NFC.SavedCursor = 0
		m = sendKey(m, "v")
		if !m.NFC.CompareOpen || !m.NFC.CompareSetup {
			t.Fatalf("[%s] 'v' in Saved failed to open Compare setup", mode)
		}
		m = sendKey(m, " ")
		if m.NFC.CompareSetup || m.NFC.CompareResult == nil {
			t.Fatalf("[%s] Space in Compare setup failed to run comparison", mode)
		}
		if mode == config.NavWASD {
			m = sendKey(m, "s")
			if m.NFC.CompareSetup || m.NFC.CompareResult == nil {
				t.Fatalf("[%s] 's' in Compare should navigate down", mode)
			}
		}
		if mode == config.NavArrowsVim {
			m = sendKey(m, "j")
			if m.NFC.CompareSetup || m.NFC.CompareResult == nil {
				t.Fatalf("[%s] 'j' in Compare should navigate down", mode)
			}
		}
		prevMode := m.NFC.CompareMode
		m = sendKey(m, "m")
		if m.NFC.CompareMode == prevMode {
			t.Fatalf("[%s] 'm' in Compare failed to cycle mode", mode)
		}
		prevFilter := m.NFC.CompareDiffOnly
		m = sendKey(m, "f")
		if m.NFC.CompareDiffOnly == prevFilter {
			t.Fatalf("[%s] 'f' in Compare failed to toggle diff filter", mode)
		}
		leftBefore := m.NFC.CompareResult.LeftName
		m = sendKey(m, "u")
		if m.NFC.CompareResult.LeftName == leftBefore {
			t.Fatalf("[%s] 'u' in Compare failed to swap A and B", mode)
		}
	}
}

func TestNFCErrBadgeIsolationAndClear(t *testing.T) {
	cfg := config.Default()
	cfg.WorkDir = t.TempDir()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.7.6")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 53, Height: 14})
	m = next.(AppModel)
	m.ActiveView = ViewNFC
	m.Focus = FocusContent

	// An error on Read tab must NOT show ERR on Write or Tools tabs.
	m.NFC.ProbeOK = true
	m.NFC.ReadErr = "no tag in field"
	m.ActiveTabs[ViewNFC] = int(NFCTabRead)
	if !strings.Contains(m.View(), "ERR") {
		t.Fatal("expected ERR badge on Read tab when ReadErr is set")
	}
	m.ActiveTabs[ViewNFC] = int(NFCTabWrite)
	if strings.Contains(m.View(), "ERR") {
		t.Fatal("expected Write tab badge not to inherit ReadErr")
	}
	m.ActiveTabs[ViewNFC] = int(NFCTabTools)
	if strings.Contains(m.View(), "ERR") {
		t.Fatal("expected Tools tab badge not to inherit ReadErr")
	}

	// A stale ProbeErr is cleared once any NFC action succeeds (e.g., Write or Read or Probe).
	m.NFC.ProbeOK = false
	m.NFC.ProbeErr = "timeout"
	m.NFC.WriteSeq = 1
	mNext, _, _ := m.handleNFCAsyncMsg(nfcWriteDoneMsg{seq: 1, op: "Write", status: "Wrote 4 pages"})
	m = mNext
	if m.NFC.ProbeErr != "" || !m.NFC.ProbeOK {
		t.Fatalf("expected ProbeErr cleared and ProbeOK=true after successful write, got err=%q ok=%v", m.NFC.ProbeErr, m.NFC.ProbeOK)
	}
	m.ActiveTabs[ViewNFC] = int(NFCTabWrite)
	if strings.Contains(m.View(), "ERR") || !strings.Contains(m.View(), "RDY") {
		t.Fatalf("expected RDY badge after successful write, view:\n%s", m.View())
	}
}

func TestNFCCustomKeyListFlow(t *testing.T) {
	cfg := config.Default()
	cfg.WorkDir = t.TempDir()
	cfg.NavMode = config.NavWASD
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.7.6")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 53, Height: 14})
	m = next.(AppModel)
	m.ActiveView = ViewNFC
	m.Focus = FocusContent
	m.ActiveTabs[ViewNFC] = int(NFCTabTools)
	m.NFC.ToolsCursor = 6 // Key Lists

	// Enter opens Key Lists manager; Enter on "+ New Key List" prompts for filename.
	m = sendKey(m, "enter")
	if !m.NFC.DictMgrOpen {
		t.Fatal("expected Key Lists manager to open")
	}
	m = sendKey(m, "enter")
	if !m.NFC.DictMgrNewPrompt {
		t.Fatal("expected New Key List prompt")
	}
	for _, r := range "building" {
		m = sendKey(m, string(r))
	}
	m = sendKey(m, "enter")
	if m.NFC.DictMgrNewPrompt || m.NFC.DictMgrEditName != "building.dic" {
		t.Fatalf("expected building.dic edit view, got prompt=%v name=%q err=%q", m.NFC.DictMgrNewPrompt, m.NFC.DictMgrEditName, m.NFC.DictMgrNewErr)
	}

	// Add a custom key inside building.dic.
	m = sendKey(m, "enter")
	if !m.NFC.DictMgrAddKeyPrompt {
		t.Fatal("expected Add Key prompt")
	}
	for _, r := range "A0B1C2D3E4F5" {
		m = sendKey(m, string(r))
	}
	m = sendKey(m, "enter")
	if len(m.NFC.DictMgrEditKeys) != 1 || nfc.FormatHex(m.NFC.DictMgrEditKeys[0][:], "") != "A0B1C2D3E4F5" {
		t.Fatalf("expected A0B1C2D3E4F5 in DictMgrEditKeys, got %+v", m.NFC.DictMgrEditKeys)
	}

	// Esc back to list, select building.dic as active key list.
	m = sendKey(m, "esc")
	if m.NFC.DictMgrEditPath != "" {
		t.Fatal("expected Esc to return to Key Lists list")
	}
	// Move down to building.dic (rows: +New, All, Built-in, All Custom, building.dic) and activate.
	for i := 0; i < 4; i++ {
		m = sendKey(m, "s") // NavWASD down
	}
	m = sendKey(m, "enter")
	if m.NFC.DictMgrOpen || m.NFC.ActiveKeyList().Name != "building.dic" {
		t.Fatalf("expected building.dic active and manager closed, got open=%v active=%q", m.NFC.DictMgrOpen, m.NFC.ActiveKeyList().Name)
	}
	if len(m.NFC.ActiveKeyList().Keys) != 1 {
		t.Fatalf("expected 1 key in building.dic, got %d", len(m.NFC.ActiveKeyList().Keys))
	}

	// Open Inspector on a Classic dump, press 'r' to open Rescan Card picker, toggle Keep Keys, and start rescan.
	d := nfc.CardDump{
		Family:     nfc.FamilyMifareClassic,
		DeviceType: "Mifare Classic",
		Subtype:    "1K",
		UID:        []byte{0x0A, 0x09, 0x58, 0xB7},
		MifareSize: "1K",
		SectorKeys: make([]nfc.SectorKeyPair, 16),
		Blocks:     make([][]byte, 64),
	}
	m.ActiveTabs[ViewNFC] = int(NFCTabRead)
	m.NFC.Inspecting = true
	m.NFC.InspectFromTab = NFCTabRead
	m.NFC.InspectDump = &d
	m = sendKey(m, "r")
	if !m.NFC.InspectRescan {
		t.Fatal("expected 'r' in Inspector to open Rescan Card picker")
	}
	m = sendKey(m, "w") // move up to Keep Keys row (NavWASD)
	if m.NFC.InspectRescanCur == 0 {
		m = sendKey(m, "d") // toggle Keep Keys
		if m.NFC.InspectRescanKeep {
			t.Fatal("expected Keep Keys toggled OFF")
		}
		m = sendKey(m, "a") // toggle back ON
		if !m.NFC.InspectRescanKeep {
			t.Fatal("expected Keep Keys toggled ON")
		}
	}
	m = sendKey(m, "s") // move down to first dictionary
	m = sendKey(m, "enter")
	if !m.NFC.Reading || m.NFC.InspectRescan {
		t.Fatalf("expected rescan to start reading, reading=%v rescan=%v", m.NFC.Reading, m.NFC.InspectRescan)
	}
	m.NFC.StopAll()
}

func TestNFCCompareFlow(t *testing.T) {
	cfg := config.Default()
	cfg.WorkDir = t.TempDir()
	m := NewAppModel(cfg, filepath.Join(t.TempDir(), "config.json"), "v0.7.6")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 53, Height: 14})
	m = next.(AppModel)

	dir := m.NFC.Dir
	d1 := nfc.CardDump{
		Family:     nfc.FamilyMifareClassic,
		DeviceType: "Mifare Classic",
		Subtype:    "1K",
		UID:        []byte{0xDE, 0xAD, 0xBE, 0xEF},
		MifareSize: "1K",
		Blocks:     make([][]byte, 64),
		SectorKeys: make([]nfc.SectorKeyPair, 16),
	}
	d1.Blocks[0] = []byte{0xDE, 0xAD, 0xBE, 0xEF, 0x00, 0x08, 0x04, 0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}
	d1.Blocks[4] = []byte{0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x70, 0x80, 0x90, 0xA0, 0xB0, 0xC0, 0xD0, 0xE0, 0xF0, 0x01}

	d2 := d1
	d2.Blocks = make([][]byte, 64)
	d2.Blocks[0] = append([]byte(nil), d1.Blocks[0]...)
	d2.Blocks[4] = append([]byte(nil), d1.Blocks[4]...)
	d2.Blocks[4][10] = 0xFF // byte offset 10 (> 8) so byte pan reveals it on 53x14

	if err := nfc.SaveNFCFile(filepath.Join(dir, "card1.nfc"), d1); err != nil {
		t.Fatal(err)
	}
	if err := nfc.SaveNFCFile(filepath.Join(dir, "card2.nfc"), d2); err != nil {
		t.Fatal(err)
	}
	m.NFC.ReloadSaved()

	// Launch from Tools -> Compare Files.
	m.ActiveView = ViewNFC
	m.Focus = FocusContent
	m.ActiveTabs[ViewNFC] = int(NFCTabTools)
	m.NFC.ToolsCursor = 7 // Compare Files
	m = sendKey(m, "enter")
	if !m.NFC.CompareOpen || !m.NFC.CompareSetup {
		t.Fatalf("expected Compare setup from Tools, open=%v setup=%v", m.NFC.CompareOpen, m.NFC.CompareSetup)
	}

	// Move to Compare row and run.
	m = sendKey(m, "down")
	m = sendKey(m, "down")
	m = sendKey(m, "enter")
	if m.NFC.CompareSetup || m.NFC.CompareResult == nil {
		t.Fatalf("expected Compare result active")
	}
	if m.NFC.CompareResult.DiffTotal() != 1 || !m.NFC.CompareDiffOnly {
		t.Fatalf("expected 1 diff and DiffOnly=true, got diffs=%d diffOnly=%v", m.NFC.CompareResult.DiffTotal(), m.NFC.CompareDiffOnly)
	}

	// Pan byte slice to offset 8 on 53x14 (8-byte slice width) and check rendered line.
	m = sendKey(m, "right")
	if m.NFC.CompareByteOffset != 8 {
		t.Fatalf("expected CompareByteOffset=8 after right arrow, got %d", m.NFC.CompareByteOffset)
	}
	view := m.View()
	if !strings.Contains(view, "FF") {
		t.Fatalf("expected byte diff FF visible at offset 8, view:\n%s", view)
	}

	// Enter drills into single-block detail; Esc unwinds Detail -> Setup -> Tools.
	m = sendKey(m, "enter")
	if !m.NFC.CompareDetail || m.NFC.CompareDetailUnit != 4 {
		t.Fatalf("expected CompareDetail on block 4, detail=%v unit=%d", m.NFC.CompareDetail, m.NFC.CompareDetailUnit)
	}
	m = sendKey(m, "esc")
	if m.NFC.CompareDetail || m.NFC.CompareSetup {
		t.Fatalf("expected Esc from Detail back to Compare list")
	}
	m = sendKey(m, "esc")
	if !m.NFC.CompareSetup || !m.NFC.CompareOpen {
		t.Fatalf("expected second Esc back to Compare setup")
	}
	m = sendKey(m, "esc")
	if m.NFC.CompareOpen || m.Focus != FocusContent {
		t.Fatalf("expected third Esc to close Compare and keep FocusContent")
	}
}
