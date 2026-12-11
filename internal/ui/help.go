package ui

import (
	"fmt"

	"github.com/czhax/czhax/internal/theme"
)

type HelpView struct {
	Scroll  int
	Marquee Marquee
}

func (v *HelpView) Move(delta int) {
	v.Scroll += delta
	if v.Scroll < 0 {
		v.Scroll = 0
	}
}

func (v HelpView) RenderLines(w, h int, pal theme.Palette) []string {
	type helpItem struct {
		key  string
		desc string
	}
	items := []helpItem{
		{"↑↓ / W,S", "Sidebar views / scroll list"},
		{"←→ / A,D", "Top tabs / adjust value"},
		{"Enter", "Enter tab / primary action"},
		{"Esc", "Back / stop / return to tabs"},
		{"Space", "Start or pause scan/listen"},
		{"r", "Refresh / probe / rescan"},
		{"?", "Toggle this key reference"},
		{"q / ^C", "Stop run, or quit CZHax"},
		{"WiFi Scan", "s/r:scan o:color Ent:act"},
		{"WiFi Evil", "clone AP, NAT, portal, DNS"},
		{"Local", "Scan:nmap  DHCP:m  Tap:bridge"},
		{"BT Scan", "s/r:scan m:mode Ent:act"},
		{"BT Emu", "HID/speaker/custom emulation"},
		{"IR", "Remote / Learn / Browse (m,u,/)"},
		{"SubGHz", "Spec(Ent:cap) Read(m:raw) Play(d) Jam"},
		{"2.4GHz", "Spec(Ent:sel) Mouse(f,c) Jam(m,p)"},
		{"SDR", "Radio:p  Spec:m,f,z/x,c  433/Srv"},
		{"NFC", "Read(e:save) Saved(v:cmp,c:clone) Tools"},
		{"Files", "Ent:open n:file m:dir a:rec x:del"},
		{"Sys Config", "Viewport, borders, WASD/hjkl, band"},
	}

	if h <= 1 {
		return v.Marquee.SplitLinesPadded([]string{
			PaneHeader("Key Reference", RenderInfoBadge("?", pal), w, pal),
		}, w, h)
	}

	bodyH := h - 1
	maxScroll := max(0, len(items)-bodyH)
	scroll := min(v.Scroll, maxScroll)
	end := min(len(items), scroll+bodyH)

	badge := fmt.Sprintf("%d-%d/%d", scroll+1, end, len(items))
	lines := []string{
		PaneHeader("Key Reference", RenderInfoBadge(badge, pal), w, pal),
	}
	const labelW = 10
	for _, it := range items[scroll:end] {
		lines = append(lines, PaneRow(it.key, v.Marquee.Truncate(it.desc, max(6, w-labelW-2)), labelW, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}
