package ui

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/config"
	"github.com/czhax/czhax/internal/sysinfo"
	"github.com/czhax/czhax/internal/theme"
)

type StatusView struct {
	Scroll  int
	Marquee Marquee
}

func (v *StatusView) Move(delta int, totalRows, visibleH int) {
	maxScroll := max(0, totalRows-visibleH)
	v.Scroll += delta
	if v.Scroll < 0 {
		v.Scroll = 0
	}
	if v.Scroll > maxScroll {
		v.Scroll = maxScroll
	}
}

func (v StatusView) BuildRows(w int, pal theme.Palette, cfg config.Config, snap sysinfo.Snapshot) []string {
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)
	txt := styleText(pal)
	ascii := cfg.Border == config.BorderAscii

	const labelW = 6
	valW := max(6, w-labelW-2)

	ipView := danger.Render("offline")
	if snap.NetUp && snap.PrimaryIP != "" {
		ipView = ok.Render(v.Marquee.Truncate(snap.PrimaryIP, valW))
	}

	var memRatio, diskRatio float64
	if snap.MemTotalMB > 0 {
		memRatio = float64(snap.MemUsedMB) / float64(snap.MemTotalMB)
	}
	if snap.DiskTotGB > 0 {
		diskRatio = (snap.DiskTotGB - snap.DiskFreeGB) / snap.DiskTotGB
	}

	barW := 8
	if w < 34 {
		barW = 5
	}
	memBar := lipgloss.NewStyle().Bold(true).Foreground(barColor(pal, memRatio)).Render(MiniBar(memRatio, barW, ascii))
	diskBar := lipgloss.NewStyle().Bold(true).Foreground(barColor(pal, diskRatio)).Render(MiniBar(diskRatio, barW, ascii))

	tempView := muted.Render("n/a")
	if snap.HasTemp {
		tempView = lipgloss.NewStyle().Bold(true).Foreground(tempColor(pal, snap.TempC)).Render(fmt.Sprintf("%.1fC", snap.TempC))
	}

	batView := muted.Render("AC power")
	batLeftView := muted.Render("AC power")
	if snap.HasBattery {
		bStyle := ok
		if snap.BatteryPct <= 20 {
			bStyle = danger
		} else if snap.BatteryPct <= 50 {
			bStyle = warn
		}
		state := "disch"
		if snap.Charging {
			state = "chg"
		}
		batView = bStyle.Render(fmt.Sprintf("%d%%", snap.BatteryPct)) + " " + muted.Render("("+state+")")

		switch {
		case snap.Charging && snap.HasFullTime:
			batLeftView = ok.Render("full in " + sysinfo.FormatDuration(snap.BatTimeToFull))
		case snap.Charging:
			batLeftView = ok.Render("charging")
		case snap.HasBatTime:
			tStyle := ok
			if snap.BatTimeLeft <= 30*60*1e9 {
				tStyle = danger
			} else if snap.BatTimeLeft <= 90*60*1e9 {
				tStyle = warn
			}
			batLeftView = tStyle.Render(sysinfo.FormatDuration(snap.BatTimeLeft) + " left")
		default:
			batLeftView = muted.Render("estimating...")
		}
	}

	return []string{
		PaneRowStyled("Host", txt.Render(v.Marquee.Truncate(snap.Hostname, valW)), labelW, w, pal),
		PaneRowStyled("IP", ipView, labelW, w, pal),
		PaneRowStyled("RAM", memBar+" "+txt.Render(fmt.Sprintf("%d/%dM", snap.MemUsedMB, snap.MemTotalMB)), labelW, w, pal),
		PaneRowStyled("Disk", diskBar+" "+txt.Render(fmt.Sprintf("%.1f/%.1fG", snap.DiskFreeGB, snap.DiskTotGB)), labelW, w, pal),
		PaneRowStyled("Bat", batView, labelW, w, pal),
		PaneRowStyled("Left", batLeftView, labelW, w, pal),
		PaneRowStyled("Temp", tempView+"  "+styleSecondary(pal).Render("Load ")+txt.Render(snap.Load1), labelW, w, pal),
		PaneRowStyled("Up", txt.Render(sysinfo.FormatDuration(snap.Uptime)), labelW, w, pal),
	}
}

func (v StatusView) RenderLines(w, h int, pal theme.Palette, cfg config.Config, snap sysinfo.Snapshot, focused bool) []string {
	hw := "Linux " + snap.Arch
	if snap.IsCardZero {
		hw = "CardZero CM0"
	}
	header := PaneHeader("Device", RenderInfoBadge(hw, pal), w, pal)
	if h <= 1 {
		return v.Marquee.SplitLinesPadded([]string{header}, w, h)
	}

	rows := v.BuildRows(w, pal, cfg, snap)
	bodyH := h - 1
	maxS := max(0, len(rows)-bodyH)
	sc := min(v.Scroll, maxS)
	end := min(len(rows), sc+bodyH)
	if focused && maxS > 0 {
		badge := fmt.Sprintf("%s %d-%d/%d", hw, sc+1, end, len(rows))
		header = PaneHeader("Device", RenderInfoBadge(badge, pal), w, pal)
	}
	lines := make([]string, 0, h)
	lines = append(lines, header)
	lines = append(lines, rows[sc:end]...)
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func barColor(pal theme.Palette, ratio float64) lipgloss.Color {
	if ratio >= 0.85 {
		return pal.Danger
	}
	if ratio >= 0.60 {
		return pal.Warning
	}
	return pal.Success
}

func tempColor(pal theme.Palette, c float64) lipgloss.Color {
	if c >= 75 {
		return pal.Danger
	}
	if c >= 55 {
		return pal.Warning
	}
	return pal.Success
}
