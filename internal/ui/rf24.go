package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/subghz"
	"github.com/czhax/czhax/internal/theme"
)

// G24View is the Bruce-inspired 2.4 GHz workbench: RPD spectrum, carrier/flood
// jam, promiscuous sniffer, and a MouseJack-style address finder + HID replay.
type G24View struct {
	ASCII   bool
	Marquee Marquee

	BusFactory func() subghz.Bus
	LogDir     string

	Probing  bool
	ProbeOK  bool
	ProbeErr string

	Cfg subghz.NRF24Config

	// Scan
	Scanning   bool
	ScanAuto   bool
	ScanFull   bool
	ScanHits   []int
	ScanCursor int

	// Jam
	JamMode    int // 0 carrier, 1 flood
	JamActive  bool
	JamSeq     int
	JamCxl     context.CancelFunc
	JamCh      chan g24JamUpdate
	JamSent    int
	JamStart   time.Time
	JamErr     string
	JamConfirm bool

	// Sniff
	SniffActive bool
	SniffSeq    int
	SniffCxl    context.CancelFunc
	SniffCh     chan g24SniffUpdate
	SniffPrefix uint16
	SniffPkts   []subghz.SniffPacket
	SniffRPD    int
	SniffErr    string
	SniffLog    string
	SniffSaved  int

	// MouseJack
	MouseFind      bool
	MouseSeq       int
	MouseCxl       context.CancelFunc
	MouseCh        chan g24FindUpdate
	MouseScanAddr  uint16
	MouseHits      []subghz.PrefixHit
	MouseSel       int
	MouseCapturing bool
	MousePkts      []subghz.SniffPacket
	MouseErr       string
	MouseMsg       string
	MouseConfirm   bool
}

type g24JamUpdate struct {
	sent int
	err  error
}

type g24SniffUpdate struct {
	pkts []subghz.SniffPacket
	rpd  int
	err  error
}

type g24FindUpdate struct {
	addr uint16
	hits []subghz.PrefixHit
	done bool
	err  error
}

// NewG24View creates a 2.4 GHz view with PA_MIN and channel 75 defaults.
func NewG24View(logDir string) G24View {
	return G24View{
		BusFactory:  func() subghz.Bus { return subghz.NewLinuxBus() },
		LogDir:      logDir,
		Cfg:         subghz.DefaultNRF24Config(),
		SniffPrefix: 0x00AA,
		MouseSel:    -1,
	}
}

func (v *G24View) newBus() subghz.Bus {
	if v.BusFactory != nil {
		return v.BusFactory()
	}
	return subghz.NewLinuxBus()
}

func (v *G24View) AnyActive() bool {
	return v.Scanning || v.JamActive || v.SniffActive || v.MouseFind || v.MouseCapturing
}

func (v *G24View) StopAll() {
	if v.JamCxl != nil {
		v.JamCxl()
		v.JamCxl = nil
	}
	v.JamActive = false
	if v.SniffCxl != nil {
		v.SniffCxl()
		v.SniffCxl = nil
	}
	v.SniffActive = false
	v.MouseCapturing = false
	if v.MouseCxl != nil {
		v.MouseCxl()
		v.MouseCxl = nil
	}
	v.MouseFind = false
}

func (v *G24View) HandleEsc() bool {
	if v.JamConfirm {
		v.JamConfirm = false
		return true
	}
	if v.MouseConfirm {
		v.MouseConfirm = false
		return true
	}
	if v.AnyActive() {
		v.StopAll()
		return true
	}
	return false
}

func (v G24View) RenderLines(w, h int, pal theme.Palette, tab G24Tab, focused bool) []string {
	switch tab {
	case G24TabJam:
		return v.renderJam(w, h, pal, focused)
	case G24TabSniff:
		return v.renderSniff(w, h, pal, focused)
	case G24TabMouse:
		return v.renderMouse(w, h, pal, focused)
	default:
		return v.renderScan(w, h, pal, focused)
	}
}

func (v G24View) badge(running bool, pal theme.Palette) string {
	if running {
		return lipgloss.NewStyle().Bold(true).Foreground(pal.Warning).Render("RUN")
	}
	if v.ProbeOK {
		return lipgloss.NewStyle().Bold(true).Foreground(pal.Success).Render("RDY")
	}
	if v.ProbeErr != "" {
		return lipgloss.NewStyle().Bold(true).Foreground(pal.Danger).Render("ERR")
	}
	return lipgloss.NewStyle().Foreground(pal.Muted).Render("IDLE")
}

func (v G24View) renderScan(w, h int, pal theme.Palette, focused bool) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	ok := lipgloss.NewStyle().Foreground(pal.Success)
	warn := lipgloss.NewStyle().Bold(true).Foreground(pal.Warning)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)

	span := "ISM 0-83"
	if v.ScanFull {
		span = "ALL 0-125"
	}
	lines := []string{subHeader("2.4G Spectrum "+span, v.badge(v.Scanning, pal), w, pal)}
	if v.Scanning {
		lines = append(lines, warn.Render("Sweeping RPD across channels..."))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if v.ProbeErr != "" && len(v.ScanHits) == 0 {
		lines = append(lines, errSt.Render(Truncate(v.ProbeErr, w)))
		lines = append(lines, mut.Render("r: probe  Space: scan"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if len(v.ScanHits) == 0 {
		lines = append(lines, mut.Render("Space: sweep "+span))
		lines = append(lines, mut.Render("a: auto repeat  b: band"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	peakCh, peakVal := 0, -1
	for ch, pct := range v.ScanHits {
		if pct > peakVal {
			peakVal = pct
			peakCh = ch
		}
	}
	cur := clampInt(v.ScanCursor, 0, len(v.ScanHits)-1)
	bars := renderSparkline(v.ScanHits, max(12, w-2), cur, v.ASCII, pal)
	lines = append(lines,
		lbl.Render("Peak ")+ok.Render(fmt.Sprintf("ch%d %dM %d%%", peakCh, 2400+peakCh, peakVal)),
		bars,
		lbl.Render("Curs ")+txt.Render(fmt.Sprintf("ch%d %dMHz %d%%", cur, 2400+cur, v.ScanHits[cur])),
		mut.Render("←→ cur  b band  a auto  Space scan"),
	)
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v G24View) renderJam(w, h int, pal theme.Palette, focused bool) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	warn := lipgloss.NewStyle().Bold(true).Foreground(pal.Warning)
	ok := lipgloss.NewStyle().Foreground(pal.Success)
	sel := lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.SelectBg)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)

	mode := "Carrier (CW)"
	if v.JamMode == 1 {
		mode = "Packet flood"
	}
	if v.JamConfirm {
		lines := []string{
			subHeader("2.4G Jam", warn.Render("CONFIRM"), w, pal),
			warn.Render(Truncate("! Transmit at -18 dBm (PA_MIN)", w)),
			txt.Render(fmt.Sprintf("ch%d (%d MHz)  %s", v.Cfg.Channel, 2400+v.Cfg.Channel, mode)),
			mut.Render("Only interfere with networks you own"),
			sel.Render(FitLine(" [y/Enter] Start   [n/Esc] Cancel", w)),
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	lines := []string{subHeader("2.4G Jam", v.badge(v.JamActive, pal), w, pal)}
	if v.JamActive {
		lines = append(lines,
			warn.Render(Truncate("Jamming "+mode, w)),
			lbl.Render("Channel ")+txt.Render(fmt.Sprintf("%d (%d MHz)", v.Cfg.Channel, 2400+v.Cfg.Channel)),
			lbl.Render("Frames  ")+txt.Render(fmt.Sprintf("%d", v.JamSent)),
			lbl.Render("Elapsed ")+txt.Render(time.Since(v.JamStart).Round(time.Second).String()),
			mut.Render("Esc to stop"),
		)
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if v.JamErr != "" {
		lines = append(lines, errSt.Render(Truncate(v.JamErr, w)))
	}
	lines = append(lines,
		lbl.Render("Mode    ")+txt.Render(mode),
		lbl.Render("Channel ")+txt.Render(fmt.Sprintf("%d (%d MHz)", v.Cfg.Channel, 2400+v.Cfg.Channel)),
		lbl.Render("Power   ")+ok.Render("-18 dBm (PA_MIN)"),
	)
	if focused {
		lines = append(lines, sel.Render(FitLine(" [Enter] Start  ←→ ch  m mode", w)))
	} else {
		lines = append(lines, mut.Render("Enter start  m mode  ←→ ch"))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v G24View) renderSniff(w, h int, pal theme.Palette, focused bool) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)

	lines := []string{subHeader(fmt.Sprintf("Sniff ch%d pref %04X", v.Cfg.Channel, v.SniffPrefix), v.badge(v.SniffActive, pal), w, pal)}
	if v.SniffErr != "" {
		lines = append(lines, errSt.Render(Truncate(v.SniffErr, w)))
	}
	state := "Stopped"
	if v.SniffActive {
		state = "Capturing"
	}
	lines = append(lines, lbl.Render("State ")+txt.Render(fmt.Sprintf("%s  pkts %d  saved %d", state, len(v.SniffPkts), v.SniffSaved)))
	if v.SniffLog != "" {
		lines = append(lines, mut.Render(Truncate("log "+filepath.Base(v.SniffLog), w)))
	}
	avail := h - len(lines) - 1
	if avail > 0 {
		if len(v.SniffPkts) == 0 {
			lines = append(lines, mut.Render("Space to start promiscuous RX"))
		} else {
			start := max(0, len(v.SniffPkts)-avail)
			for _, p := range v.SniffPkts[start:] {
				hx := strings.ToUpper(hexString(p.Payload))
				lines = append(lines, txt.Render(Truncate(fmt.Sprintf("%s %s", p.Time.Format("15:04:05"), hx), w)))
			}
		}
	}
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines, mut.Render("Space run/stop  ←→ ch  c clear"))
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v G24View) renderMouse(w, h int, pal theme.Palette, focused bool) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	warn := lipgloss.NewStyle().Bold(true).Foreground(pal.Warning)
	ok := lipgloss.NewStyle().Foreground(pal.Success)
	sel := lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.SelectBg)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)

	if v.MouseConfirm {
		lines := []string{
			subHeader("MouseJack Replay", warn.Render("CONFIRM"), w, pal),
			warn.Render(Truncate("! Inject HID frame at -18 dBm", w)),
			mut.Render(Truncate("Only test devices you own", w)),
			sel.Render(FitLine(" [y/Enter] Send   [n/Esc] Cancel", w)),
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	lines := []string{subHeader(fmt.Sprintf("MouseJack ch%d pref %04X", v.Cfg.Channel, v.SniffPrefix), v.badge(v.MouseFind || v.MouseCapturing, pal), w, pal)}
	if v.MouseErr != "" {
		lines = append(lines, errSt.Render(Truncate(v.MouseErr, w)))
	}
	if v.MouseFind {
		lines = append(lines,
			warn.Render(fmt.Sprintf("Finding addresses... %04X", v.MouseScanAddr)),
			lbl.Render("Hits    ")+txt.Render(fmt.Sprintf("%d", len(v.MouseHits))),
			mut.Render("Esc to stop the sweep"),
		)
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if v.MouseCapturing {
		lines = append(lines, warn.Render("Capturing HID packets..."), mut.Render("Esc to stop"))
	}
	lines = append(lines, lbl.Render("Prefix  ")+txt.Render(fmt.Sprintf("%04X", v.SniffPrefix))+mut.Render("  ←→ byte"))
	if len(v.MouseHits) > 0 {
		lines = append(lines, lbl.Render("Found   ")+txt.Render(fmt.Sprintf("%d prefixes", len(v.MouseHits))))
	}
	if v.MouseCapturing || len(v.MousePkts) > 0 {
		if len(v.MousePkts) == 0 {
			lines = append(lines, mut.Render("Waiting for HID frames..."))
		} else {
			idx := clampInt(v.MouseSel, 0, len(v.MousePkts)-1)
			avail := h - len(lines)
			start, end := ScrollWindow(len(v.MousePkts), idx, max(1, avail))
			for i := start; i < end; i++ {
				pp := v.MousePkts[i]
				row := fmt.Sprintf(" %s %s", pp.Time.Format("15:04:05"), decodeHID(pp.Payload))
				if i == idx && focused {
					lines = append(lines, sel.Render(FitLine(row, w)))
				} else {
					lines = append(lines, txt.Render(FitLine(row, w)))
				}
			}
			lines = append(lines, mut.Render("Enter replay at PA_MIN  ↑↓ sel"))
		}
	} else if v.MouseMsg != "" {
		lines = append(lines, ok.Render(Truncate(v.MouseMsg, w)))
	} else {
		lines = append(lines, mut.Render("f find  c capture  Enter replay"))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func hexString(b []byte) string {
	const digits = "0123456789ABCDEF"
	var sb strings.Builder
	for _, v := range b {
		sb.WriteByte(digits[v>>4])
		sb.WriteByte(digits[v&0x0F])
	}
	return sb.String()
}

// decodeHID renders the bytes following the 3 captured address bytes as a
// MouseJack HID report when the shape matches a mouse or keyboard report.
func decodeHID(payload []byte) string {
	if len(payload) < 4 {
		return hexString(payload)
	}
	data := payload[3:]
	if len(data) >= 7 && data[0] <= 0x07 {
		btn := data[0]
		dx := int(int8(data[1]))
		dy := int(int8(data[2]))
		wheel := int(int8(data[3]))
		return fmt.Sprintf("HID b%02X x%+d y%+d w%+d", btn, dx, dy, wheel)
	}
	if len(data) >= 8 && (data[0] == 0 || data[0] == 1) {
		return fmt.Sprintf("KEY mod%02X %02X %02X %02X", data[0], data[2], data[3], data[4])
	}
	return hexString(data)
}
