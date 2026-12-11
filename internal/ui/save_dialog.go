package ui

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/nfc"
	"github.com/czhax/czhax/internal/subghz"
	"github.com/czhax/czhax/internal/theme"
)

type saveTarget int

const (
	saveTargetSubGHz saveTarget = iota
	saveTargetMic
	saveTargetSDR
	saveTargetReport
	saveTargetNFC
	saveTargetNFCJSON
)

// SaveDialog is the shared "save as" prompt used before any feature writes a
// new capture file. It keeps the target-specific payload until the user picks
// a name, so no file is created with a surprise auto-generated name.
type SaveDialog struct {
	Active bool
	Target saveTarget
	Title  string
	Dir    string
	Ext    string
	Value  string
	Edit   TextEdit
	Err    string
	ASCII  bool

	// Sub-GHz payload.
	FreqHz uint32
	Preset string
	Raw    []int32

	// Plain-text report payload (scan / audit / web probe).
	Body string

	// NFC dump payload.
	NFCDump nfc.CardDump
}

func defaultSaveName(prefix, ext string) string {
	return prefix + "-" + time.Now().Format("20060102-150405") + ext
}

func (s *SaveDialog) BeginSubGHz(dir string, freqHz uint32, preset string, raw []int32) {
	*s = SaveDialog{
		Active: true,
		Target: saveTargetSubGHz,
		Title:  "Save Capture",
		Dir:    dir,
		Ext:    ".sub",
		Value:  defaultSaveName("sub", ".sub"),
		FreqHz: freqHz,
		Preset: preset,
		Raw:    append([]int32(nil), raw...),
	}
	s.Edit.End(s.Value)
}

func (s *SaveDialog) BeginMic(dir string) {
	*s = SaveDialog{
		Active: true,
		Target: saveTargetMic,
		Title:  "Save Recording",
		Dir:    dir,
		Ext:    ".wav",
		Value:  defaultSaveName("mic", ".wav"),
	}
	s.Edit.End(s.Value)
}

func (s *SaveDialog) BeginSDR(dir string) {
	*s = SaveDialog{
		Active: true,
		Target: saveTargetSDR,
		Title:  "Save SDR Recording",
		Dir:    dir,
		Ext:    ".wav",
		Value:  defaultSaveName("sdr", ".wav"),
	}
	s.Edit.End(s.Value)
}

// BeginReport opens the save prompt for a plain-text scan or audit report.
func (s *SaveDialog) BeginReport(dir, title, prefix, body string) {
	if prefix == "" {
		prefix = "report"
	}
	*s = SaveDialog{
		Active: true,
		Target: saveTargetReport,
		Title:  title,
		Dir:    dir,
		Ext:    ".txt",
		Value:  defaultSaveName(prefix, ".txt"),
		Body:   body,
	}
	s.Edit.End(s.Value)
}

// BeginNFC opens the save prompt for a Flipper-compatible .nfc capture.
func (s *SaveDialog) BeginNFC(dir string, dump nfc.CardDump) {
	*s = SaveDialog{
		Active:  true,
		Target:  saveTargetNFC,
		Title:   "Save NFC (.nfc)",
		Dir:     dir,
		Ext:     ".nfc",
		Value:   nfc.NewNFCFilename(dump),
		NFCDump: dump,
	}
	s.Edit.End(s.Value)
}

// BeginNFCJSON opens the save prompt for a Chameleon Ultra .json capture.
func (s *SaveDialog) BeginNFCJSON(dir string, dump nfc.CardDump) {
	name := strings.TrimSuffix(nfc.NewNFCFilename(dump), ".nfc") + ".json"
	*s = SaveDialog{
		Active:  true,
		Target:  saveTargetNFCJSON,
		Title:   "Export Chameleon JSON",
		Dir:     dir,
		Ext:     ".json",
		Value:   name,
		NFCDump: dump,
	}
	s.Edit.End(s.Value)
}

func (s SaveDialog) Render(w, h int, pal theme.Palette, mq Marquee) []string {
	subtitle := "Directory: " + s.Dir
	return RenderPrompt(PromptOpts{
		Title:     DrillTitle(s.Title, s.ASCII),
		Subtitle:  subtitle,
		Value:     s.Value,
		Cursor:    s.Edit.Cursor,
		CursorSet: true,
		Extra:     "Enter save · Esc cancel",
		Err:       s.Err,
		Focused:   true,
	}, w, h, pal, mq)
}

func saveNameValid(name string) bool {
	name = strings.TrimSpace(name)
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}

func withExtension(name, ext string) string {
	if filepath.Ext(name) == "" {
		return name + ext
	}
	return name
}

func (s *SaveDialog) inputKey(msg tea.KeyMsg) {
	s.Edit.HandleKey(&s.Value, msg, nil)
}

// saveSubGHzCmd writes a capture to an explicit path chosen by the user.
func saveSubGHzCmd(path string, freqHz uint32, preset string, raw []int32) tea.Cmd {
	return func() tea.Msg {
		err := subghz.WriteSubFile(path, freqHz, preset, raw)
		return subSaveDoneMsg{path: path, err: err}
	}
}

func (m AppModel) handleSaveKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	switch k {
	case "esc":
		m.Save.Active = false
		m.Save.Err = ""
		return m, nil
	case "enter":
		name := strings.TrimSpace(m.Save.Value)
		if !saveNameValid(name) {
			m.Save.Err = "Enter a simple file name"
			return m, nil
		}
		path := filepath.Join(m.Save.Dir, withExtension(name, m.Save.Ext))
		switch m.Save.Target {
		case saveTargetSubGHz:
			raw := append([]int32(nil), m.Save.Raw...)
			freq, preset := m.Save.FreqHz, m.Save.Preset
			m.Save.Active = false
			return m, saveSubGHzCmd(path, freq, preset, raw)
		case saveTargetMic:
			ctx, seq, recPath, ok := m.Files.StartRecordingNamed(name)
			if !ok {
				m.Save.Err = "Recording already in progress"
				return m, nil
			}
			m.Save.Active = false
			return m, tea.Batch(m.setStatus("Recording..."), recordMicCmd(ctx, seq, recPath), filesRecordTickCmd())
		case saveTargetSDR:
			recPath, err := m.SDR.StartRecordingNamed(name)
			if err != nil {
				m.Save.Err = err.Error()
				return m, nil
			}
			m.Save.Active = false
			return m, m.setStatus("Recording " + filepath.Base(recPath))
		case saveTargetReport:
			body := m.Save.Body
			m.Save.Active = false
			return m, func() tea.Msg {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					return reportSavedMsg{path: path, err: err}
				}
				err := os.WriteFile(path, []byte(body), 0o644)
				return reportSavedMsg{path: path, err: err}
			}
		case saveTargetNFC:
			dump := m.Save.NFCDump
			m.Save.Active = false
			return m, func() tea.Msg {
				err := nfc.SaveNFCFile(path, dump)
				return nfcSaveDoneMsg{path: path, err: err}
			}
		case saveTargetNFCJSON:
			dump := m.Save.NFCDump
			m.Save.Active = false
			return m, func() tea.Msg {
				err := nfc.ExportChameleonJSON(path, dump)
				return nfcSaveDoneMsg{path: path, err: err}
			}
		}
		m.Save.Active = false
		return m, nil
	}
	m.Save.inputKey(msg)
	return m, nil
}
