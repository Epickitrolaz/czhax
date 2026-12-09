package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/theme"
	"github.com/czhax/czhax/internal/wifi"
)

type WifiView struct {
	Selected   int
	Scroll     int
	Scanning   bool
	ASCII      bool
	Interfaces []wifi.Interface
	Marquee    Marquee
}

func NewWifiView() WifiView {
	return WifiView{}
}

func (v *WifiView) SetInterfaces(ifaces []wifi.Interface) {
	v.Interfaces = ifaces
	v.Scanning = false
	if len(v.Interfaces) == 0 {
		v.Selected = 0
		v.Scroll = 0
		return
	}
	if v.Selected >= len(v.Interfaces) {
		v.Selected = len(v.Interfaces) - 1
	}
	if v.Selected < 0 {
		v.Selected = 0
	}
}

func (v *WifiView) MoveInterface(delta int) {
	n := len(v.Interfaces)
	if n <= 1 {
		return
	}
	v.Selected = (v.Selected + delta + n) % n
	v.Scroll = 0
}

func (v *WifiView) MoveScroll(delta int, w, h int, pal theme.Palette) {
	if len(v.Interfaces) == 0 {
		v.Scroll = 0
		return
	}
	detailH := max(1, h-1)
	totalRows := len(v.BuildRows(w, pal, v.Interfaces[v.Selected]))
	maxScroll := max(0, totalRows-detailH)
	v.Scroll += delta
	if v.Scroll < 0 {
		v.Scroll = 0
	}
	if v.Scroll > maxScroll {
		v.Scroll = maxScroll
	}
}

func (v WifiView) BuildRows(w int, pal theme.Palette, inf wifi.Interface) []string {
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)
	txt := styleText(pal)

	const labelW = 6
	valW := max(6, w-labelW-2)

	var stateView string
	if inf.Up {
		stateView = ok.Render("UP")
		if len(inf.Addrs) > 0 {
			ip := strings.Split(inf.Addrs[0], "/")[0]
			stateView += " " + txt.Render(v.Marquee.Truncate(ip, max(4, valW-3)))
		}
	} else {
		stateView = danger.Render("DOWN")
	}

	modeStr := inf.Mode
	if modeStr == "" {
		modeStr = "unknown"
	}
	modeStyled := txt.Render(modeStr)
	if strings.EqualFold(modeStr, "monitor") {
		modeStyled = warn.Render(modeStr)
	}

	vendorStr := joinNonEmpty(" ", inf.Manufacturer, inf.Product)
	if inf.Manufacturer != "" && inf.Product != "" && strings.Contains(strings.ToLower(inf.Product), strings.ToLower(inf.Manufacturer)) {
		vendorStr = inf.Product
	}
	vendorView := muted.Render("n/a")
	if vendorStr != "" {
		vendorView = txt.Render(v.Marquee.Truncate(vendorStr, valW))
	}

	driverView := muted.Render("n/a")
	if inf.Driver != "" && inf.Bus != "" {
		driverView = txt.Render(v.Marquee.Truncate(inf.Driver+" ("+inf.Bus+")", valW))
	} else if inf.Driver != "" {
		driverView = txt.Render(v.Marquee.Truncate(inf.Driver, valW))
	} else if inf.Bus != "" {
		driverView = txt.Render(v.Marquee.Truncate(inf.Bus, valW))
	}

	macView := muted.Render("n/a")
	if inf.MAC != "" {
		macView = txt.Render(v.Marquee.Truncate(inf.MAC, valW))
	}

	rows := []string{
		PaneRowStyled("State", stateView, labelW, w, pal),
		PaneRowStyled("Mode", modeStyled, labelW, w, pal),
		PaneRowStyled("Vendor", vendorView, labelW, w, pal),
		PaneRowStyled("Driver", driverView, labelW, w, pal),
		PaneRowStyled("MAC", macView, labelW, w, pal),
	}

	if inf.Phy != "" || inf.Bands != "" {
		phyStr := joinNonEmpty(" · ", inf.Phy, inf.Bands)
		rows = append(rows, PaneRowStyled("Phy", txt.Render(v.Marquee.Truncate(phyStr, valW)), labelW, w, pal))
	}
	if inf.SSID != "" {
		rows = append(rows, PaneRowStyled("SSID", ok.Render(v.Marquee.Truncate(inf.SSID, valW)), labelW, w, pal))
	}
	if inf.Channel != "" {
		rows = append(rows, PaneRowStyled("Chan", txt.Render(v.Marquee.Truncate(inf.Channel, valW)), labelW, w, pal))
	}
	if inf.TxPower != "" {
		rows = append(rows, PaneRowStyled("TxPwr", txt.Render(v.Marquee.Truncate(inf.TxPower, valW)), labelW, w, pal))
	}
	if len(inf.Addrs) > 0 {
		rows = append(rows, PaneRowStyled("IP", txt.Render(v.Marquee.Truncate(strings.Join(inf.Addrs, ", "), valW)), labelW, w, pal))
	}
	if inf.VendorID != "" || inf.ProductID != "" {
		hwID := strings.Trim(inf.VendorID+":"+inf.ProductID, ":")
		rows = append(rows, PaneRowStyled("HW ID", muted.Render(v.Marquee.Truncate(hwID, valW)), labelW, w, pal))
	}
	if inf.MTU > 0 {
		rows = append(rows, PaneRowStyled("MTU", muted.Render(strconv.Itoa(inf.MTU)), labelW, w, pal))
	}

	return rows
}

func (v WifiView) RenderLines(w, h int, pal theme.Palette, focused bool) []string {
	muted := styleMuted(pal)

	if len(v.Interfaces) == 0 {
		badge := RenderBadge(BadgeIdle, pal)
		msg := "No WiFi interfaces found"
		if v.Scanning {
			badge = RenderBadge(BadgeRun, pal)
			msg = "Scanning WiFi interfaces…"
		}
		out := []string{
			PaneHeader("WiFi Radios", badge, w, pal),
			" " + muted.Render(msg),
		}
		if !v.Scanning {
			out = append(out, " "+muted.Render("r: rescan"))
		}
		return SplitLinesPadded(out, w, h)
	}

	selIdx := clampIndex(v.Selected, len(v.Interfaces))
	names := make([]string, len(v.Interfaces))
	for i, inf := range v.Interfaces {
		names[i] = inf.Name
	}

	header := renderSelectorBar(names, selIdx, w, pal, focused, v.ASCII)
	if h <= 1 {
		return SplitLinesPadded([]string{header}, w, h)
	}

	rows := v.BuildRows(w, pal, v.Interfaces[selIdx])
	detailH := h - 1
	maxS := max(0, len(rows)-detailH)
	sc := min(v.Scroll, maxS)
	end := min(len(rows), sc+detailH)
	visible := append([]string(nil), rows[sc:end]...)

	if focused && len(visible) > 0 && maxS > 0 {
		indicator := muted.Render(fmt.Sprintf(" %d-%d/%d", sc+1, end, len(rows)))
		if lipgloss.Width(visible[len(visible)-1])+lipgloss.Width(indicator) <= w {
			visible[len(visible)-1] += indicator
		}
	}

	lines := make([]string, 0, h)
	lines = append(lines, header)
	lines = append(lines, visible...)
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func renderSelectorBar(names []string, selected, w int, pal theme.Palette, focused, ascii bool) string {
	accent := styleAccent(pal)
	muted := styleMuted(pal)
	sel := styleSelected(pal)

	badge := fmt.Sprintf("%d/%d", selected+1, len(names))
	badgeStr := muted.Render(badge)
	badgeW := lipgloss.Width(badgeStr)

	avail := w - badgeW - 1
	if avail < 8 {
		avail = w
		badgeStr = ""
	}

	renderPill := func(i int) string {
		if i == selected {
			if focused {
				return sel.Render(" " + names[i] + " ")
			}
			return accent.Render("[" + names[i] + "]")
		}
		return muted.Render(names[i])
	}

	// Ensure selected pill is visible within avail width
	start := 0
	for start < selected {
		width := 0
		for i := start; i <= selected; i++ {
			if i > start {
				width++
			}
			width += lipgloss.Width(renderPill(i))
		}
		if width <= avail {
			break
		}
		start++
	}

	morePrev := "‹"
	if ascii {
		morePrev = "<"
	}
	var parts []string
	used := 0
	if start > 0 {
		parts = append(parts, muted.Render(morePrev))
		used += 2
	}
	for i := start; i < len(names); i++ {
		p := renderPill(i)
		pw := lipgloss.Width(p)
		sep := 0
		if len(parts) > 0 {
			sep = 1
		}
		if used+sep+pw > avail && i > selected {
			break
		}
		parts = append(parts, p)
		used += sep + pw
	}

	left := strings.Join(parts, " ")
	if badgeStr == "" {
		return FitLine(left, w)
	}
	return FitLine(left, w-badgeW-1) + " " + badgeStr
}

func clampIndex(idx, n int) int {
	if n <= 0 {
		return 0
	}
	if idx < 0 {
		return 0
	}
	if idx >= n {
		return n - 1
	}
	return idx
}

func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}
