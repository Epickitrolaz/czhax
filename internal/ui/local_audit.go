package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/czhax/czhax/internal/localscan"
	"github.com/czhax/czhax/internal/theme"
)

// LocalAuditMode is the audit tab's screen state.
type LocalAuditMode int

const (
	auditModeSetup LocalAuditMode = iota
	auditModeRunning
	auditModeResults
	auditModeDetail
)

// LocalAuditKind selects the vulnerability scan or the web service probe.
type LocalAuditKind int

const (
	auditKindVuln LocalAuditKind = iota
	auditKindWeb
)

func (k LocalAuditKind) String() string {
	if k == auditKindWeb {
		return "Web services"
	}
	return "Vulnerability scan"
}

type localAuditField int

const (
	auditFieldKind localAuditField = iota
	auditFieldStart
)

// LocalAuditView owns Local -> Audit: an automatic discovery + NSE
// vulnerability scan, and a fast common-service/default-path HTTP probe, with
// a savable plain-text report for either.
type LocalAuditView struct {
	Kind   LocalAuditKind
	Mode   LocalAuditMode
	Target string
	Hosts  []string

	NmapPath string
	Cursor   int
	Note     string

	Running bool
	Seq     int
	Cancel  context.CancelFunc
	Started time.Time
	Elapsed time.Duration
	Phase   string
	Pct     float64
	HasPct  bool
	Lines   []string
	Err     string

	Vuln     localscan.VulnResult
	Findings []localscan.VulnFinding
	Web      localscan.WebResult
	Services []localscan.WebService

	ChV chan localscan.VulnProgress
	ChW chan localscan.WebProgress

	ItemCursor   int
	DetailScroll int

	ASCII   bool
	Marquee Marquee
}

func NewLocalAuditView() LocalAuditView {
	return LocalAuditView{NmapPath: localscan.FindNmap()}
}

// SyncTarget refreshes the target and the host list from the Local scan tab.
func (v *LocalAuditView) SyncTarget(target string, hosts []localscan.Host) {
	target = strings.TrimSpace(target)
	if v.Running {
		return
	}
	reset := v.Target != target
	hadTarget := strings.TrimSpace(v.Target) != ""
	if reset {
		v.Target = target
		v.Findings = nil
		v.Services = nil
		v.Mode = auditModeSetup
		v.DetailScroll = 0
	}
	v.Hosts = v.Hosts[:0]
	if !reset || !hadTarget {
		for _, h := range hosts {
			if h.IP != "" {
				v.Hosts = append(v.Hosts, h.IP)
			}
		}
	}
	if v.NmapPath == "" {
		v.NmapPath = localscan.FindNmap()
	}
}

func (v LocalAuditView) fields() []localAuditField {
	return []localAuditField{auditFieldKind, auditFieldStart}
}

// MoveCursor moves the setup selection.
func (v *LocalAuditView) MoveCursor(delta int) {
	n := len(v.fields())
	v.Cursor = (clampIndex(v.Cursor, n) + delta + n) % n
}

// AdjustKind switches between the two audit modes.
func (v *LocalAuditView) AdjustKind(delta int) {
	if v.Running {
		return
	}
	if delta%2 != 0 {
		if v.Kind == auditKindVuln {
			v.Kind = auditKindWeb
		} else {
			v.Kind = auditKindVuln
		}
	}
	v.ItemCursor = 0
	v.DetailScroll = 0
	v.Err = ""
}

func (v *LocalAuditView) beginRun() {
	v.Running = true
	v.Mode = auditModeRunning
	v.Started = time.Now()
	v.Elapsed = 0
	v.Phase = "starting"
	v.Pct = 0
	v.HasPct = false
	v.Lines = nil
	v.Err = ""
	v.ItemCursor = 0
	v.DetailScroll = 0
	v.Findings = nil
	v.Services = nil
}

// StartVuln prepares a vulnerability audit run.
func (v *LocalAuditView) StartVuln() (context.Context, int, localscan.VulnConfig, bool) {
	if v.Running {
		return nil, 0, localscan.VulnConfig{}, false
	}
	if strings.TrimSpace(v.Target) == "" {
		v.Err = "No target: choose an interface in Scan"
		return nil, 0, localscan.VulnConfig{}, false
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.Seq++
	v.Cancel = cancel
	v.beginRun()
	cfg := localscan.VulnConfig{Target: v.Target, Hosts: append([]string(nil), v.Hosts...)}
	return ctx, v.Seq, cfg, true
}

// StartWeb prepares a common-service probe run.
func (v *LocalAuditView) StartWeb() (context.Context, int, localscan.WebProbeConfig, bool) {
	if v.Running {
		return nil, 0, localscan.WebProbeConfig{}, false
	}
	if strings.TrimSpace(v.Target) == "" {
		v.Err = "No target: choose an interface in Scan"
		return nil, 0, localscan.WebProbeConfig{}, false
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.Seq++
	v.Cancel = cancel
	v.beginRun()
	cfg := localscan.WebProbeConfig{Target: v.Target, Hosts: append([]string(nil), v.Hosts...)}
	return ctx, v.Seq, cfg, true
}

// Stop cancels the active run.
func (v *LocalAuditView) Stop() {
	if v.Cancel != nil {
		v.Cancel()
		v.Cancel = nil
	}
}

// ApplyVulnProgress upserts streamed audit state.
func (v *LocalAuditView) ApplyVulnProgress(seq int, p localscan.VulnProgress) {
	if !v.Running || seq != v.Seq {
		return
	}
	if p.Phase != "" {
		v.Phase = p.Phase
	}
	if p.HasPct {
		v.Pct, v.HasPct = p.Percent, true
	}
	if p.Line != "" {
		v.Lines = append(v.Lines, p.Line)
		if len(v.Lines) > 100 {
			v.Lines = v.Lines[len(v.Lines)-100:]
		}
	}
	if len(p.Findings) > 0 {
		v.Findings = p.Findings
	}
}

// ApplyWebProgress upserts streamed probe state.
func (v *LocalAuditView) ApplyWebProgress(seq int, p localscan.WebProgress) {
	if !v.Running || seq != v.Seq {
		return
	}
	v.Phase = "http"
	if p.Total > 0 {
		pct := float64(p.Done) / float64(p.Total) * 100
		if pct > 100 {
			pct = 100
		}
		v.Pct = pct
		v.HasPct = true
	}
	if p.Line != "" {
		v.Lines = append(v.Lines, p.Line)
		if len(v.Lines) > 100 {
			v.Lines = v.Lines[len(v.Lines)-100:]
		}
	}
	if len(p.Services) > 0 {
		v.Services = p.Services
	}
}

// FinishVuln stores the completed audit.
func (v *LocalAuditView) FinishVuln(seq int, res localscan.VulnResult, err error) {
	if seq != v.Seq {
		return
	}
	v.Running = false
	v.Cancel = nil
	v.Vuln = res
	v.Findings = res.Findings
	v.Hosts = hostIPs(res.Hosts)
	v.finish(err)
}

// FinishWeb stores the completed probe.
func (v *LocalAuditView) FinishWeb(seq int, res localscan.WebResult, err error) {
	if seq != v.Seq {
		return
	}
	v.Running = false
	v.Cancel = nil
	v.Web = res
	v.Services = res.Services
	v.finish(err)
}

func (v *LocalAuditView) finish(err error) {
	if !v.Started.IsZero() {
		v.Elapsed = time.Since(v.Started)
	}
	v.Mode = auditModeResults
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "canceled") {
		v.Err = err.Error()
	}
	if v.Kind == auditKindVuln && len(v.Findings) == 0 {
		v.Note = "No script findings"
	}
	if v.Kind == auditKindWeb && len(v.Services) == 0 {
		v.Note = "No HTTP services"
	}
}

func hostIPs(hosts []localscan.Host) []string {
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		if h.IP != "" {
			out = append(out, h.IP)
		}
	}
	return out
}

// HandleEsc closes the inner level first.
func (v *LocalAuditView) HandleEsc() bool {
	switch v.Mode {
	case auditModeRunning:
		if v.Running {
			v.Stop()
		}
		return true
	case auditModeDetail:
		v.Mode = auditModeResults
		return true
	case auditModeResults:
		v.Mode = auditModeSetup
		v.Err = ""
		v.Note = ""
		return true
	default:
		return false
	}
}

func (v LocalAuditView) itemCount() int {
	if v.Kind == auditKindWeb {
		return len(v.Services)
	}
	return len(v.Findings)
}

// MoveItem moves the result selection.
func (v *LocalAuditView) MoveItem(delta int) {
	n := v.itemCount()
	if n == 0 {
		v.ItemCursor = 0
		return
	}
	v.ItemCursor = (clampIndex(v.ItemCursor, n) + delta + n) % n
}

// Report returns the report title, filename prefix and body for the current
// results. Empty body means there is nothing to save.
func (v LocalAuditView) Report() (title, prefix, body string) {
	if v.Kind == auditKindWeb {
		if len(v.Services) == 0 {
			return "", "", ""
		}
		return "Save Web Report", "web", localscan.FormatWebReport(v.Web)
	}
	if len(v.Findings) == 0 && len(v.Vuln.Hosts) == 0 {
		return "", "", ""
	}
	return "Save Audit Report", "audit", localscan.FormatVulnReport(v.Vuln)
}

// ReportKindName is used for status messages.
func (v LocalAuditView) ReportKindName() string {
	if v.Kind == auditKindWeb {
		return "web"
	}
	return "audit"
}

func (v LocalAuditView) RenderLines(w, h int, pal theme.Palette, focused bool) []string {
	switch v.Mode {
	case auditModeRunning:
		return v.renderRunning(w, h, pal)
	case auditModeResults:
		return v.renderResults(w, h, pal, focused)
	case auditModeDetail:
		return v.renderDetail(w, h, pal)
	default:
		return v.renderSetup(w, h, pal, focused)
	}
}

func (v LocalAuditView) auditTimer() string {
	elapsed := v.Elapsed
	if v.Running && !v.Started.IsZero() {
		elapsed = time.Since(v.Started)
	}
	status := fmt.Sprintf("%ds", int(elapsed.Seconds()))
	if v.HasPct {
		status += fmt.Sprintf(" · %.0f%%", v.Pct)
	}
	return status
}

func (v LocalAuditView) renderSetup(w, h int, pal theme.Palette, focused bool) []string {
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	muted := styleMuted(pal)
	danger := styleDangerBold(pal)
	txt := styleText(pal)

	badge := RenderBadge(BadgeReady, pal)
	if v.NmapPath == "" && v.Kind == auditKindVuln {
		badge = RenderBadge(BadgeErr, pal)
	}
	title := "Audit"
	if v.Target != "" {
		title += " · " + v.Target
	}
	rows := []string{PaneHeaderMarquee(title, badge, w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	cur := clampIndex(v.Cursor, len(v.fields()))
	for i, f := range v.fields() {
		switch f {
		case auditFieldKind:
			rows = append(rows, FormRow("Mode", v.Kind.String(), 6, i == cur, focused, v.ASCII, txt, w, pal))
		case auditFieldStart:
			rows = append(rows, MenuRow("Start", "Enter", i == cur, focused, v.ASCII, warn, w, pal))
		}
	}
	scope := "auto discovery"
	if len(v.Hosts) > 0 {
		scope = fmt.Sprintf("%d hosts from scan", len(v.Hosts))
	}
	rows = append(rows, PaneRowStyled("Scope", muted.Render(scope), 6, w, pal))
	if h > len(rows) {
		switch {
		case v.Err != "":
			rows = append(rows, " "+danger.Render(v.Marquee.Truncate(v.Err, max(6, w-1))))
		case v.NmapPath == "" && v.Kind == auditKindVuln:
			rows = append(rows, " "+warn.Render("nmap not installed"))
		case v.Target == "":
			rows = append(rows, " "+muted.Render("Pick an interface in Scan first"))
		default:
			rows = append(rows, " "+ok.Render(v.Marquee.Truncate("Ent: start · w: save last report", max(6, w-1))))
		}
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v LocalAuditView) renderRunning(w, h int, pal theme.Palette) []string {
	warn := styleWarningBold(pal)
	muted := styleMuted(pal)
	txt := styleText(pal)
	danger := styleDangerBold(pal)

	rows := []string{
		PaneHeaderMarquee("Audit · "+v.Kind.String(), RenderBadge(BadgeRun, pal), w, pal, v.Marquee),
		PaneRow("Target", v.Target, 6, w, pal),
		PaneRowStyled("State", warn.Render(v.Phase)+" "+muted.Render(v.auditTimer()), 6, w, pal),
	}
	avail := max(0, h-len(rows))
	if v.Err != "" && avail > 0 {
		rows = append(rows, " "+danger.Render(v.Marquee.Truncate(v.Err, max(6, w-1))))
		avail--
	}
	tail := v.Lines
	if len(tail) > avail {
		tail = tail[len(tail)-avail:]
	}
	for _, ln := range tail {
		rows = append(rows, " "+txt.Render(v.Marquee.Truncate(ln, max(6, w-1))))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v LocalAuditView) renderResults(w, h int, pal theme.Palette, focused bool) []string {
	ok := styleSuccessBold(pal)
	muted := styleMuted(pal)
	danger := styleDangerBold(pal)
	warn := styleWarningBold(pal)

	count := v.itemCount()
	badge := ok.Render(fmt.Sprintf("%d", count))
	title := "Audit · Findings"
	if v.Kind == auditKindWeb {
		title = "Audit · Web services"
	}
	rows := []string{PaneHeaderMarquee(DrillTitle(title, v.ASCII), badge, w, pal, v.Marquee)}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	if v.Err != "" && h >= 4 {
		rows = append(rows, " "+danger.Render(v.Marquee.Truncate(v.Err, max(6, w-1))))
	}
	avail := max(0, h-len(rows))
	if count == 0 {
		msg := v.Note
		if msg == "" {
			msg = "No results"
		}
		rows = append(rows, " "+muted.Render(v.Marquee.Truncate(msg, max(6, w-1))))
		return v.Marquee.SplitLinesPadded(rows, w, h)
	}
	cursor := clampIndex(v.ItemCursor, count)
	start, end := ScrollWindow(count, cursor, avail)
	for i := start; i < end; i++ {
		if v.Kind == auditKindWeb {
			s := v.Services[i]
			rows = append(rows, MenuRow(s.Addr(), v.Marquee.Truncate(s.Line(), max(4, w-20)), i == cursor, focused, v.ASCII, muted, w, pal))
			continue
		}
		f := v.Findings[i]
		st := muted
		switch f.Severity {
		case "CRIT", "HIGH":
			st = danger
		case "MED":
			st = warn
		}
		tag := f.Severity + " " + f.Title
		rows = append(rows, MenuRow(f.Target(), v.Marquee.Truncate(tag, max(4, w-20)), i == cursor, focused, v.ASCII, st, w, pal))
	}
	return v.Marquee.SplitLinesPadded(rows, w, h)
}

func (v LocalAuditView) renderDetail(w, h int, pal theme.Palette) []string {
	if v.Kind == auditKindWeb {
		return v.renderWebDetail(w, h, pal)
	}
	return v.renderVulnDetail(w, h, pal)
}

func (v LocalAuditView) renderVulnDetail(w, h int, pal theme.Palette) []string {
	if v.ItemCursor < 0 || v.ItemCursor >= len(v.Findings) {
		return v.renderResults(w, h, pal, false)
	}
	f := v.Findings[v.ItemCursor]
	header := PaneHeaderMarquee(DrillTitle("Finding · "+f.Host, v.ASCII), RenderInfoBadge(f.Severity, pal), w, pal, v.Marquee)
	rows := []string{}
	labelW := 6
	if f.Port > 0 {
		rows = append(rows, PaneRow("Port", fmt.Sprintf("%d/%s %s", f.Port, f.Protocol, f.Service), labelW, w, pal))
	}
	if f.Script != "" {
		rows = append(rows, PaneRow("Script", f.Script, labelW, w, pal))
	}
	rows = append(rows, PaneRow("Title", f.Title, labelW, w, pal))
	if f.Detail != "" {
		for _, line := range strings.Split(f.Detail, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			for _, part := range wrapRunes(line, max(6, w-2)) {
				rows = append(rows, "  "+styleText(pal).Render(part))
			}
		}
	}
	return v.scrollDetailRows(header, rows, w, h)
}

func (v LocalAuditView) renderWebDetail(w, h int, pal theme.Palette) []string {
	if v.ItemCursor < 0 || v.ItemCursor >= len(v.Services) {
		return v.renderResults(w, h, pal, false)
	}
	s := v.Services[v.ItemCursor]
	header := PaneHeaderMarquee(DrillTitle("Web · "+s.Addr(), v.ASCII), RenderInfoBadge(s.Scheme, pal), w, pal, v.Marquee)
	rows := []string{}
	labelW := 6
	rows = append(rows, PaneRow("Status", fmt.Sprintf("%d", s.Status), labelW, w, pal))
	if s.Title != "" {
		rows = append(rows, PaneRow("Title", s.Title, labelW, w, pal))
	}
	if s.Server != "" {
		rows = append(rows, PaneRow("Server", s.Server, labelW, w, pal))
	}
	if s.Auth != "" {
		rows = append(rows, PaneRow("Auth", s.Auth, labelW, w, pal))
	}
	if len(s.Paths) > 0 {
		rows = append(rows, PaneRowStyled("Paths", styleSuccessBold(pal).Render(fmt.Sprintf("%d", len(s.Paths))), labelW, w, pal))
		for _, p := range s.Paths {
			line := fmt.Sprintf("%s %d %s", p.Path, p.Status, p.Title)
			rows = append(rows, "  "+styleText(pal).Render(v.Marquee.Truncate(line, max(6, w-2))))
		}
	}
	return v.scrollDetailRows(header, rows, w, h)
}

func (v LocalAuditView) scrollDetailRows(header string, rows []string, w, h int) []string {
	bodyH := max(1, h-1)
	if len(rows) > bodyH {
		maxScroll := len(rows) - bodyH
		sc := min(max(0, v.DetailScroll), maxScroll)
		rows = rows[sc : sc+bodyH]
	}
	out := append([]string{header}, rows...)
	return v.Marquee.SplitLinesPadded(out, w, h)
}

// wrapRunes splits a long line into width-bounded chunks without breaking
// multi-byte characters.
func wrapRunes(s string, width int) []string {
	if width < 1 {
		width = 1
	}
	runes := []rune(s)
	var out []string
	for len(runes) > width {
		out = append(out, string(runes[:width]))
		runes = runes[width:]
	}
	if len(runes) > 0 {
		out = append(out, string(runes))
	}
	if len(out) == 0 {
		out = []string{""}
	}
	return out
}

// MoveDetailScroll scrolls a long finding/result detail.
func (v *LocalAuditView) MoveDetailScroll(delta, w, h int) {
	rows := 0
	if v.Kind == auditKindWeb {
		if v.ItemCursor >= 0 && v.ItemCursor < len(v.Services) {
			s := v.Services[v.ItemCursor]
			rows = 5 + len(s.Paths)
		}
	} else if v.ItemCursor >= 0 && v.ItemCursor < len(v.Findings) {
		f := v.Findings[v.ItemCursor]
		rows = 4
		for _, line := range strings.Split(f.Detail, "\n") {
			if strings.TrimSpace(line) != "" {
				rows++
			}
		}
	}
	maxScroll := max(0, rows-h)
	v.DetailScroll += delta
	if v.DetailScroll < 0 {
		v.DetailScroll = 0
	}
	if v.DetailScroll > maxScroll {
		v.DetailScroll = maxScroll
	}
}
