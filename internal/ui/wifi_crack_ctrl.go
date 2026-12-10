package ui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/wifi"
)

type wifiCrackLineMsg struct {
	seq  int
	line string
}

type wifiCrackDoneMsg struct {
	seq int
	res wifi.CrackResult
	err error
}

func runWifiCrackCmd(ctx context.Context, seq int, cfg wifi.CrackConfig, ch chan string) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		res, err := wifi.RunCrack(ctx, cfg, func(line string) {
			select {
			case ch <- line:
			default:
				select {
				case <-ch:
				default:
				}
				select {
				case ch <- line:
				default:
				}
			}
		})
		return wifiCrackDoneMsg{seq: seq, res: res, err: err}
	}
}

func waitWifiCrackLineCmd(seq int, ch <-chan string) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		line, ok := <-ch
		if !ok {
			return nil
		}
		return wifiCrackLineMsg{seq: seq, line: line}
	}
}

func (m AppModel) startWifiCrack() (tea.Model, tea.Cmd) {
	ctx, seq, cfg, ch, err := m.WifiCrack.Start()
	if err != nil {
		m.WifiCrack.Err = err.Error()
		return m, m.setStatus("Crack: " + err.Error())
	}
	return m, tea.Batch(
		m.setStatus("Cracking "+cfg.Capture+"..."),
		runWifiCrackCmd(ctx, seq, cfg, ch),
		waitWifiCrackLineCmd(seq, ch),
		wifiHelperTickCmd(),
	)
}

func (m AppModel) handleWifiCrackKey(k string) (tea.Model, tea.Cmd) {
	v := &m.WifiCrack
	switch v.Mode {
	case crackModeRunning:
		if k == "esc" || k == "q" || k == " " {
			v.Stop()
			return m, m.setStatus("Stopping crack...")
		}
		return m, nil

	case crackModeDone:
		switch {
		case k == "enter" || k == " " || k == "s":
			return m.startWifiCrack()
		case k == "r":
			v.Reload()
		}
		return m, nil

	case crackModePickCapture, crackModePickWordlist:
		switch {
		case m.isUp(k):
			v.MovePick(-1)
		case m.isDown(k):
			v.MovePick(1)
		case k == "enter" || k == " ":
			v.ConfirmPick()
		case k == "r":
			v.Reload()
			v.PickCursor = clampIndex(v.PickCursor, max(1, v.pickerCount()))
		}
		return m, nil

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
		case k == "r":
			v.Reload()
			return m, m.setStatus("Reloaded captures/wordlists")
		case k == "enter" || k == " ":
			f := v.fields()[clampIndex(v.Cursor, len(v.fields()))]
			if f == crackFieldStart {
				return m.startWifiCrack()
			}
			if f == crackFieldCapture || f == crackFieldWordlist {
				if !v.OpenPick() {
					return m, m.setStatus("No captures found")
				}
				return m, nil
			}
			v.Adjust(1)
		}
		return m, nil
	}
}

func (m AppModel) wifiCrackHints() []Hint {
	v := m.WifiCrack
	switch v.Mode {
	case crackModeRunning:
		return []Hint{{Key: "Esc", Desc: "stop"}, {Key: "q", Desc: "stop"}}
	case crackModeDone:
		if v.Result.Password != "" {
			return []Hint{{Key: "Ent", Desc: "again"}, {Key: "r", Desc: "reload"}, {Key: "Esc", Desc: "setup"}}
		}
		return []Hint{{Key: "Ent", Desc: "retry"}, {Key: "Esc", Desc: "setup"}}
	case crackModePickCapture, crackModePickWordlist:
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "use"}, {Key: "r", Desc: "reload"}, {Key: "Esc", Desc: "back"}}
	default:
		action := "start"
		f := v.fields()[clampIndex(v.Cursor, len(v.fields()))]
		if f == crackFieldCapture || f == crackFieldWordlist {
			action = "list"
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "chg"}, {Key: "r", Desc: "reload"}, {Key: "Ent", Desc: action}, {Key: "Esc", Desc: "tabs"}}
	}
}
