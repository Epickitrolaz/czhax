package ui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/localscan"
	"github.com/czhax/czhax/internal/workdir"
)

type localAuditVulnProgressMsg struct {
	seq int
	p   localscan.VulnProgress
}

type localAuditVulnDoneMsg struct {
	seq int
	res localscan.VulnResult
	err error
}

type localAuditWebProgressMsg struct {
	seq int
	p   localscan.WebProgress
}

type localAuditWebDoneMsg struct {
	seq int
	res localscan.WebResult
	err error
}

func runLocalAuditVulnCmd(ctx context.Context, seq int, cfg localscan.VulnConfig, ch chan localscan.VulnProgress) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		res, err := localscan.RunVulnScan(ctx, cfg, func(p localscan.VulnProgress) {
			select {
			case ch <- p:
			default:
			}
		})
		return localAuditVulnDoneMsg{seq: seq, res: res, err: err}
	}
}

func waitLocalAuditVulnCmd(seq int, ch <-chan localscan.VulnProgress) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		p, ok := <-ch
		if !ok {
			return nil
		}
		return localAuditVulnProgressMsg{seq: seq, p: p}
	}
}

func runLocalAuditWebCmd(ctx context.Context, seq int, cfg localscan.WebProbeConfig, ch chan localscan.WebProgress) tea.Cmd {
	return func() tea.Msg {
		defer close(ch)
		res, err := localscan.RunWebProbe(ctx, cfg, func(p localscan.WebProgress) {
			select {
			case ch <- p:
			default:
			}
		})
		return localAuditWebDoneMsg{seq: seq, res: res, err: err}
	}
}

func waitLocalAuditWebCmd(seq int, ch <-chan localscan.WebProgress) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		p, ok := <-ch
		if !ok {
			return nil
		}
		return localAuditWebProgressMsg{seq: seq, p: p}
	}
}

func (m AppModel) startLocalAudit() (tea.Model, tea.Cmd) {
	if m.LocalAudit.Kind == auditKindWeb {
		ctx, seq, cfg, ok := m.LocalAudit.StartWeb()
		if !ok {
			return m, m.setStatus(m.LocalAudit.Err)
		}
		ch := make(chan localscan.WebProgress, 64)
		m.LocalAudit.ChW = ch
		return m, tea.Batch(
			m.setStatus("Probing web services..."),
			runLocalAuditWebCmd(ctx, seq, cfg, ch),
			waitLocalAuditWebCmd(seq, ch),
			localScanTickCmd(),
		)
	}
	if m.LocalAudit.NmapPath == "" {
		m.LocalAudit.NmapPath = localscan.FindNmap()
	}
	if m.LocalAudit.NmapPath == "" {
		m.LocalAudit.Err = "nmap not installed (install nmap)"
		return m, m.setStatus("nmap not installed")
	}
	ctx, seq, cfg, ok := m.LocalAudit.StartVuln()
	if !ok {
		return m, m.setStatus(m.LocalAudit.Err)
	}
	ch := make(chan localscan.VulnProgress, 64)
	m.LocalAudit.ChV = ch
	return m, tea.Batch(
		m.setStatus("Auditing "+cfg.Target+"..."),
		runLocalAuditVulnCmd(ctx, seq, cfg, ch),
		waitLocalAuditVulnCmd(seq, ch),
		localScanTickCmd(),
	)
}

func (m AppModel) handleLocalAuditKey(k string) (tea.Model, tea.Cmd) {
	v := &m.LocalAudit
	_, mainW, bodyH := m.dimensions()
	switch v.Mode {
	case auditModeRunning:
		if k == "esc" || k == "q" || k == " " {
			v.Stop()
			return m, m.setStatus("Stopping audit...")
		}
		return m, nil

	case auditModeResults:
		switch {
		case m.isUp(k):
			v.MoveItem(-1)
		case m.isDown(k):
			v.MoveItem(1)
		case k == "enter" || k == " ":
			if v.itemCount() > 0 {
				v.DetailScroll = 0
				v.Mode = auditModeDetail
			}
		case k == "s":
			return m.startLocalAudit()
		case k == "e" || k == "w" || k == "W":
			if title, prefix, body := v.Report(); body != "" {
				m.Save.BeginReport(workdir.Reports(m.WorkDir), title, prefix, body)
			}
			return m, nil
		}
		return m, nil

	case auditModeDetail:
		switch {
		case m.isUp(k):
			v.MoveDetailScroll(-1, mainW, bodyH)
		case m.isDown(k):
			v.MoveDetailScroll(1, mainW, bodyH)
		case k == "e" || k == "w" || k == "W":
			if title, prefix, body := v.Report(); body != "" {
				m.Save.BeginReport(workdir.Reports(m.WorkDir), title, prefix, body)
			}
		}
		return m, nil

	default: // setup
		switch {
		case m.isUp(k):
			v.MoveCursor(-1)
		case m.isDown(k):
			v.MoveCursor(1)
		case m.isLeft(k):
			v.AdjustKind(-1)
		case m.isRight(k):
			v.AdjustKind(1)
		case k == "enter" || k == " ":
			if v.fields()[clampIndex(v.Cursor, len(v.fields()))] == auditFieldStart {
				return m.startLocalAudit()
			}
			v.AdjustKind(1)
		case k == "e" || k == "w" || k == "W":
			if title, prefix, body := v.Report(); body != "" {
				m.Save.BeginReport(workdir.Reports(m.WorkDir), title, prefix, body)
			}
		}
		return m, nil
	}
}

func (m AppModel) localAuditHints() []Hint {
	v := m.LocalAudit
	switch v.Mode {
	case auditModeRunning:
		return []Hint{{Key: "Esc", Desc: "stop"}, {Key: "q", Desc: "stop"}}
	case auditModeResults:
		if v.itemCount() > 0 {
			return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "Ent", Desc: "info"}, {Key: "s", Desc: "again"}, {Key: "e", Desc: "save"}, {Key: "Esc", Desc: "setup"}}
		}
		return []Hint{{Key: "Ent", Desc: "scan"}, {Key: "Esc", Desc: "setup"}}
	case auditModeDetail:
		return []Hint{{Key: "↑↓", Desc: "scr"}, {Key: "e", Desc: "save"}, {Key: "Esc", Desc: "back"}}
	default:
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "mode"}, {Key: "Ent", Desc: "start"}, {Key: "e", Desc: "save"}, {Key: "Esc", Desc: "tabs"}}
	}
}

// reportSavedMsg reports the outcome of writing a plain-text report.
type reportSavedMsg struct {
	path string
	err  error
}
