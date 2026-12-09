package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/bluetooth"
	"github.com/czhax/czhax/internal/theme"
)

type BluetoothView struct {
	Selected int
	Scroll   int
	Scanning bool
	ASCII    bool
	Adapters []bluetooth.Adapter
	Marquee  Marquee
}

func NewBluetoothView() BluetoothView {
	return BluetoothView{}
}

func (v *BluetoothView) SetAdapters(adapters []bluetooth.Adapter) {
	v.Adapters = adapters
	v.Scanning = false
	if len(v.Adapters) == 0 {
		v.Selected = 0
		v.Scroll = 0
		return
	}
	if v.Selected >= len(v.Adapters) {
		v.Selected = len(v.Adapters) - 1
	}
	if v.Selected < 0 {
		v.Selected = 0
	}
}

func (v *BluetoothView) MoveAdapter(delta int) {
	n := len(v.Adapters)
	if n <= 1 {
		return
	}
	v.Selected = (v.Selected + delta + n) % n
	v.Scroll = 0
}

func (v *BluetoothView) MoveScroll(delta int, w, h int, pal theme.Palette) {
	if len(v.Adapters) == 0 {
		v.Scroll = 0
		return
	}
	detailH := max(1, h-1)
	totalRows := len(v.BuildRows(w, pal, v.Adapters[v.Selected]))
	maxScroll := max(0, totalRows-detailH)
	v.Scroll += delta
	if v.Scroll < 0 {
		v.Scroll = 0
	}
	if v.Scroll > maxScroll {
		v.Scroll = maxScroll
	}
}

func (v BluetoothView) BuildRows(w int, pal theme.Palette, ad bluetooth.Adapter) []string {
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	danger := styleDangerBold(pal)
	muted := styleMuted(pal)
	txt := styleText(pal)

	const labelW = 6
	valW := max(6, w-labelW-2)

	stateView := muted.Render("unknown")
	switch {
	case ad.RFKill == "hard-blocked" || ad.RFKill == "soft-blocked":
		stateView = danger.Render("BLOCKED") + " " + muted.Render("("+v.Marquee.Truncate(ad.RFKill, max(4, valW-10))+")")
	case ad.StateKnown && (ad.Up || ad.Powered):
		stateView = ok.Render("UP") + " " + txt.Render("powered")
	case ad.StateKnown:
		stateView = danger.Render("DOWN") + " " + muted.Render("(off)")
	}

	vendorStr := joinNonEmpty(" ", ad.Manufacturer, ad.Product)
	if ad.Manufacturer != "" && ad.Product != "" && strings.Contains(strings.ToLower(ad.Product), strings.ToLower(ad.Manufacturer)) {
		vendorStr = ad.Product
	}
	vendorView := muted.Render("n/a")
	if vendorStr != "" {
		vendorView = txt.Render(v.Marquee.Truncate(vendorStr, valW))
	}

	driverView := muted.Render("n/a")
	if ad.Driver != "" && ad.Bus != "" {
		driverView = txt.Render(v.Marquee.Truncate(ad.Driver+" ("+ad.Bus+")", valW))
	} else if ad.Driver != "" {
		driverView = txt.Render(v.Marquee.Truncate(ad.Driver, valW))
	} else if ad.Bus != "" {
		driverView = txt.Render(v.Marquee.Truncate(ad.Bus, valW))
	}

	addrView := muted.Render("n/a")
	if ad.Address != "" {
		addrView = txt.Render(v.Marquee.Truncate(ad.Address, valW))
	}

	var rows []string
	rows = append(rows, PaneRowStyled("State", stateView, labelW, w, pal))
	if ad.Alias != "" {
		rows = append(rows, PaneRowStyled("Alias", txt.Render(v.Marquee.Truncate(ad.Alias, valW)), labelW, w, pal))
	}
	rows = append(rows,
		PaneRowStyled("Vendor", vendorView, labelW, w, pal),
		PaneRowStyled("Driver", driverView, labelW, w, pal),
		PaneRowStyled("Addr", addrView, labelW, w, pal),
	)

	if ad.Mode != "" || ad.HCIVersion != "" {
		hciPart := ""
		if ad.HCIVersion != "" {
			hciPart = "HCI " + ad.HCIVersion
		}
		modeStr := joinNonEmpty(" · ", ad.Mode, hciPart)
		rows = append(rows, PaneRowStyled("Mode", txt.Render(v.Marquee.Truncate(modeStr, valW)), labelW, w, pal))
	}

	if ad.FlagsKnown {
		var flags []string
		if ad.Discoverable {
			flags = append(flags, "discov")
		}
		if ad.Pairable {
			flags = append(flags, "pairable")
		}
		flagView := muted.Render("non-discov")
		if len(flags) > 0 {
			flagStyle := txt
			if ad.Discoverable {
				flagStyle = warn
			}
			flagView = flagStyle.Render(v.Marquee.Truncate(strings.Join(flags, " · "), valW))
		}
		rows = append(rows, PaneRowStyled("Flags", flagView, labelW, w, pal))
	}

	if ad.RFKill != "" {
		rfStyle := ok
		if ad.RFKill != "unblocked" {
			rfStyle = danger
		}
		rows = append(rows, PaneRowStyled("RFKill", rfStyle.Render(v.Marquee.Truncate(ad.RFKill, valW)), labelW, w, pal))
	}

	if ad.Type != "" {
		rows = append(rows, PaneRowStyled("Type", muted.Render(v.Marquee.Truncate(ad.Type, valW)), labelW, w, pal))
	}

	if ad.VendorID != "" || ad.ProductID != "" {
		hwID := strings.Trim(ad.VendorID+":"+ad.ProductID, ":")
		rows = append(rows, PaneRowStyled("HW ID", muted.Render(v.Marquee.Truncate(hwID, valW)), labelW, w, pal))
	}

	if ad.ScanMode != "" {
		rows = append(rows, PaneRowStyled("Scan", muted.Render(v.Marquee.Truncate(ad.ScanMode, valW)), labelW, w, pal))
	}

	return rows
}

func (v BluetoothView) RenderLines(w, h int, pal theme.Palette, focused bool) []string {
	muted := styleMuted(pal)

	if len(v.Adapters) == 0 {
		badge := RenderBadge(BadgeIdle, pal)
		msg := "No Bluetooth adapters found"
		if v.Scanning {
			badge = RenderBadge(BadgeRun, pal)
			msg = "Scanning Bluetooth adapters…"
		}
		out := []string{
			PaneHeader("BT Adapters", badge, w, pal),
			" " + muted.Render(msg),
		}
		if !v.Scanning {
			out = append(out, " "+muted.Render("r: rescan"))
		}
		return SplitLinesPadded(out, w, h)
	}

	selIdx := clampIndex(v.Selected, len(v.Adapters))
	names := make([]string, len(v.Adapters))
	for i, ad := range v.Adapters {
		names[i] = ad.Name
	}

	header := renderSelectorBar(names, selIdx, w, pal, focused, v.ASCII)
	if h <= 1 {
		return SplitLinesPadded([]string{header}, w, h)
	}

	rows := v.BuildRows(w, pal, v.Adapters[selIdx])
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
