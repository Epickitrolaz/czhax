package ui

import (
	"os"
	"path/filepath"

	"github.com/czhax/czhax/internal/boot"
	"github.com/czhax/czhax/internal/theme"
)

type SystemOption int

const (
	SysOptUpdate SystemOption = iota
	SysOptRestart
	SysOptTerminal
	SysOptBoot
	SysOptSleep
	SysOptReboot
	SysOptShutdown
	sysOptCount
)

type SystemView struct {
	Cursor    int
	Updating  bool
	Confirm   string // "", "reboot", or "shutdown"
	Note      string
	BootState boot.State
	ASCII     bool
	Marquee   Marquee
}

func NewSystemView() SystemView {
	return SystemView{
		BootState: boot.DetectState(""),
	}
}

func (v *SystemView) Move(delta int) {
	v.Cursor = (v.Cursor + delta + int(sysOptCount)) % int(sysOptCount)
	v.Confirm = ""
}

func (v *SystemView) RefreshBootState() {
	v.BootState = boot.DetectState("")
}

func shellName() string {
	sh := os.Getenv("SHELL")
	if sh == "" {
		return "sh"
	}
	return filepath.Base(sh)
}

func (v SystemView) RenderLines(w, h int, pal theme.Palette, version string, focused bool) []string {
	if v.Confirm != "" {
		verb := "Reboot"
		warn := "Reboot this unit now"
		if v.Confirm == "shutdown" {
			verb = "Power Off"
			warn = "Power off this unit now"
		}
		return RenderConfirm(ConfirmOpts{
			Title:   "System " + verb,
			Warning: warn,
			Detail:  "Active tasks will stop cleanly",
			Verb:    verb,
			Focused: focused,
			ASCII:   v.ASCII,
		}, w, h, pal, v.Marquee)
	}

	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)

	verLbl := version
	if v.Updating {
		verLbl = "updating…"
	}
	bootLbl := "[OFF]"
	if v.BootState.Enabled {
		bootLbl = "[ON]"
	}

	badge := RenderInfoBadge(version, pal)
	if v.Updating {
		badge = RenderBadge(BadgeRun, pal)
	}
	lines := []string{
		PaneHeaderMarquee("System Tools", badge, w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	type sysRow struct {
		opt    SystemOption
		name   string
		val    string
		ok     bool
		warn   bool
		danger bool
	}

	rows := []sysRow{
		{opt: SysOptUpdate, name: "Update CZHax", val: verLbl, warn: v.Updating},
		{opt: SysOptRestart, name: "Restart CZHax", val: "relaunch"},
		{opt: SysOptTerminal, name: "Terminal Shell", val: shellName()},
		{opt: SysOptBoot, name: "Start on Boot", val: bootLbl, ok: v.BootState.Enabled},
		{opt: SysOptSleep, name: "Sleep Mode", val: "low pwr"},
		{opt: SysOptReboot, name: "Reboot", val: "restart"},
		{opt: SysOptShutdown, name: "Shutdown", val: "poweroff", danger: true},
	}

	listH := h - 1
	showNote := v.Note != "" && h >= 4
	if showNote {
		listH--
	}

	cur := clampIndex(v.Cursor, len(rows))
	start, end := ScrollWindow(len(rows), cur, max(1, listH))
	for i := start; i < end; i++ {
		it := rows[i]
		valStyle := muted
		if it.ok {
			valStyle = ok
		} else if it.danger {
			valStyle = danger
		} else if it.warn {
			valStyle = warn
		}
		lines = append(lines, MenuRow(it.name, it.val, i == cur, focused, v.ASCII, valStyle, w, pal))
	}

	if showNote {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		lines = append(lines, " "+warn.Render(v.Marquee.Truncate(v.Note, max(6, w-1))))
	}

	return v.Marquee.SplitLinesPadded(lines, w, h)
}
