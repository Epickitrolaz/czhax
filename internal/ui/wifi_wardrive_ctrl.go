package ui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/wardrive"
)

// wifiWardriveDoneMsg reports a finished survey session.
type wifiWardriveDoneMsg struct {
	seq int
	res wardrive.Result
	err error
}

// wifiWardriveTickMsg repaints the live survey counters once a second.
type wifiWardriveTickMsg struct {
	seq int
}

func runWifiWardriveCmd(ctx context.Context, runner *wardrive.Runner, seq int) tea.Cmd {
	return func() tea.Msg {
		return wifiWardriveDoneMsg{seq: seq, res: runner.Run(ctx)}
	}
}

func wifiWardriveTickCmd(seq int) tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg {
		return wifiWardriveTickMsg{seq: seq}
	})
}

// startWifiWardrive launches the configured survey.
func (m AppModel) startWifiWardrive() (tea.Model, tea.Cmd) {
	ctx, seq, runner, err := m.WifiWardrive.Start()
	if err != nil {
		m.WifiWardrive.Err = err.Error()
		return m, m.setStatus("Wardrive: " + err.Error())
	}
	return m, tea.Batch(
		m.setStatus("Wardrive: survey started"),
		runWifiWardriveCmd(ctx, runner, seq),
		wifiWardriveTickCmd(seq),
	)
}

// handleWifiWardriveKey handles FocusContent keys for the Ward tab.
func (m AppModel) handleWifiWardriveKey(k string) (tea.Model, tea.Cmd) {
	v := &m.WifiWardrive
	switch v.Mode {
	case wardriveModePickIface:
		switch {
		case m.isUp(k):
			v.MovePick(-1)
		case m.isDown(k):
			v.MovePick(1)
		case k == " ":
			v.TogglePick()
		case k == "enter":
			v.Mode = wardriveModeSetup
		}
	case wardriveModePickBand:
		switch {
		case m.isUp(k):
			v.MoveBandPick(-1)
		case m.isDown(k):
			v.MoveBandPick(1)
		case k == "enter", k == " ":
			v.SelectBand()
		}
	case wardriveModePickFormats:
		switch {
		case m.isUp(k):
			v.MoveFmtPick(-1)
		case m.isDown(k):
			v.MoveFmtPick(1)
		case k == " ":
			v.ToggleFmt()
		case k == "enter":
			v.Mode = wardriveModeSetup
		}
	case wardriveModeRunning:
		if k == "g" {
			if err := v.OpenGPS(); err != nil {
				v.Note = err.Error()
			}
		}
	case wardriveModeDone:
		if k == "enter" || k == " " {
			v.Mode = wardriveModeSetup
			v.Err = ""
			v.Note = ""
		}
	case wardriveModeGPS:
		// Esc is handled by HandleEsc; the tester has no other actions.
	default:
		switch {
		case m.isUp(k):
			v.MoveCursor(-1)
		case m.isDown(k):
			v.MoveCursor(1)
		case m.isLeft(k):
			v.Adjust(-1)
		case m.isRight(k):
			v.Adjust(1)
		case k == "g":
			if err := v.OpenGPS(); err != nil {
				v.Note = err.Error()
				v.NoteErr = true
			}
		case k == " ":
			if v.Cursor == int(wdFieldStart) {
				return m.startWifiWardrive()
			}
			v.Toggle()
		case k == "enter":
			if v.Cursor == int(wdFieldStart) {
				return m.startWifiWardrive()
			}
			v.Toggle()
		}
	}
	return m, nil
}

// wifiWardriveHints returns the footer hints for the Ward tab.
func (m AppModel) wifiWardriveHints() []Hint {
	v := m.WifiWardrive
	switch v.Mode {
	case wardriveModeRunning:
		if v.Active {
			return []Hint{{Key: "Esc", Desc: "stop"}, {Key: "g", Desc: "gps"}}
		}
		return []Hint{{Key: "Esc", Desc: "back"}}
	case wardriveModeDone:
		return []Hint{{Key: "Ent", Desc: "again"}, {Key: "Esc", Desc: "setup"}}
	case wardriveModeGPS:
		return []Hint{{Key: "Esc", Desc: "close"}}
	case wardriveModePickIface:
		return []Hint{{Key: "Space", Desc: "toggle"}, {Key: "Ent", Desc: "done"}, {Key: "Esc", Desc: "back"}}
	case wardriveModePickBand:
		return []Hint{{Key: "↑↓", Desc: "plan"}, {Key: "Ent", Desc: "pick"}, {Key: "Esc", Desc: "back"}}
	case wardriveModePickFormats:
		return []Hint{{Key: "↑↓", Desc: "format"}, {Key: "Space", Desc: "toggle"}, {Key: "Ent", Desc: "done"}, {Key: "Esc", Desc: "back"}}
	default:
		enter := "pick"
		if v.Cursor == int(wdFieldStart) {
			enter = "start"
		}
		return []Hint{
			{Key: "↑↓", Desc: "field"},
			{Key: "←→", Desc: "value"},
			{Key: "Space", Desc: "toggle"},
			{Key: "Ent", Desc: enter},
			{Key: "g", Desc: "gps"},
			{Key: "Esc", Desc: "tabs"},
		}
	}
}
