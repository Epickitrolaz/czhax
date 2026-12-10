package ui

import (
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/subghz"
	"github.com/czhax/czhax/internal/theme"
)

type saveTarget int

const (
	saveTargetSubGHz saveTarget = iota
	saveTargetMic
	saveTargetSDR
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
	Err    string
	ASCII  bool

	// Sub-GHz payload.
	FreqHz uint32
	Preset string
	Raw    []int32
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
}

func (s SaveDialog) Render(w, h int, pal theme.Palette, mq Marquee) []string {
	subtitle := "Directory: " + s.Dir
	return RenderPrompt(PromptOpts{
		Title:    DrillTitle(s.Title, s.ASCII),
		Subtitle: subtitle,
		Value:    s.Value,
		Extra:    "Enter save · Esc cancel",
		Err:      s.Err,
		Focused:  true,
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
	switch msg.Type {
	case tea.KeyBackspace, tea.KeyDelete:
		s.Value = dropLastRune(s.Value)
	case tea.KeyCtrlU:
		s.Value = ""
	case tea.KeySpace:
		s.Value += " "
	case tea.KeyRunes:
		s.Value += string(msg.Runes)
	}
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
		}
		m.Save.Active = false
		return m, nil
	}
	m.Save.inputKey(msg)
	return m, nil
}
