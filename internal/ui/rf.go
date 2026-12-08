package ui

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/subghz"
	"github.com/czhax/czhax/internal/theme"
)

type nrfMode int

const (
	nrfModeMenu nrfMode = iota
	nrfModeProbe
	nrfModeScan
	nrfModeRX
	nrfModeTX
	nrfModeSettings
)

type ccMode int

const (
	ccModeMenu ccMode = iota
	ccModeProbe
	ccModeRSSI
	ccModeSweep
	ccModeTX
	ccModeSettings
)

var nrfMenuItems = []struct {
	Name string
	Desc string
}{
	{Name: "Probe", Desc: "Identify chip & read registers"},
	{Name: "2.4G Scan", Desc: "RPD activity sweep (0..125)"},
	{Name: "Packet RX", Desc: "Listen on ch / rate / pipe"},
	{Name: "Packet TX", Desc: "Send frame (antennas required)"},
	{Name: "Settings", Desc: "Channel, rate, power, addr"},
}

var ccMenuItems = []struct {
	Name string
	Desc string
}{
	{Name: "Probe", Desc: "PART/VER, FREQ, MARCSTATE"},
	{Name: "RSSI Meter", Desc: "Live sub-GHz signal meter"},
	{Name: "Freq Sweep", Desc: "Sub-GHz band activity scan"},
	{Name: "Packet TX", Desc: "Send frame (antenna required)"},
	{Name: "Settings", Desc: "Freq, mod, TX power, payload"},
}

// RFView renders the RF -> nRF24 and RF -> CC1101 tabs.
type RFView struct {
	Tab     RFTab
	ASCII   bool
	Marquee Marquee

	BusFactory func() subghz.Bus

	Probing  bool
	ProbeErr string
	ProbeOK  bool
	Report   subghz.ProbeReport

	// nRF24 state
	NRFMode        nrfMode
	NRFMenuIdx     int
	NRFCfg         subghz.NRF24Config
	NRFSetIdx      int
	NRFEditField   int // 0=none, 1=addr, 2=payload
	NRFEditBuf     string
	NRFScanning    bool
	NRFScanFull    bool // false=0..83 ISM, true=0..125
	NRFScanHits    []int
	NRFScanCursor  int
	NRFRXActive    bool
	NRFRXSeq       int
	NRFRXCancel    context.CancelFunc
	NRFRXCh        chan nrfRXUpdate
	NRFRPD         int
	NRFPkts        []subghz.NRF24Packet
	NRFRXScroll    int
	NRFRXErr       string
	NRFTXBusy      bool
	NRFTXConfirm   bool
	NRFTXWarnAcked bool
	NRFTXRes       *subghz.NRF24TXResult
	NRFTXErr       string

	// CC1101 state
	CCMode        ccMode
	CCMenuIdx     int
	CCCfg         subghz.CC1101Config
	CCSetIdx      int
	CCEditPayload bool
	CCEditBuf     string
	CCRSSIActive  bool
	CCRSSISeq     int
	CCRSSICancel  context.CancelFunc
	CCRSSICh      chan ccRSSIUpdate
	CCRSSIAvg     float64
	CCRSSIPeak    float64
	CCRSSIMarc    byte
	CCRSSIErr     string
	CCBandIdx     int
	CCSweeping    bool
	CCSweepPts    []subghz.CC1101SweepPoint
	CCSweepCursor int
	CCSweepErr    string
	CCTXBusy      bool
	CCTXConfirm   bool
	CCTXWarnAcked bool
	CCTXRes       *subghz.CC1101TXResult
	CCTXErr       string
}

type nrfRXUpdate struct {
	pkts []subghz.NRF24Packet
	rpd  int
	err  error
}

type ccRSSIUpdate struct {
	avg  float64
	peak float64
	marc byte
	err  error
}

// NewRFView creates an RFView with safe RX-first defaults.
func NewRFView() RFView {
	return RFView{
		BusFactory: func() subghz.Bus { return subghz.NewLinuxBus() },
		NRFCfg:     subghz.DefaultNRF24Config(),
		CCCfg:      subghz.DefaultCC1101Config(),
	}
}

func (v *RFView) newBus() subghz.Bus {
	if v.BusFactory != nil {
		return v.BusFactory()
	}
	return subghz.NewLinuxBus()
}

func (v *RFView) AnyActive() bool {
	return v.Probing || v.NRFScanning || v.NRFRXActive || v.NRFTXBusy ||
		v.CCRSSIActive || v.CCSweeping || v.CCTXBusy
}

func (v *RFView) StopAll() {
	if v.NRFRXCancel != nil {
		v.NRFRXCancel()
		v.NRFRXCancel = nil
	}
	v.NRFRXActive = false
	if v.CCRSSICancel != nil {
		v.CCRSSICancel()
		v.CCRSSICancel = nil
	}
	v.CCRSSIActive = false
}

func (v *RFView) IsTextInput() bool {
	return (v.Tab == RFTabNRF24 && v.NRFMode == nrfModeSettings && v.NRFEditField != 0) ||
		(v.Tab == RFTabCC1101 && v.CCMode == ccModeSettings && v.CCEditPayload)
}

func (v *RFView) HandleEsc() bool {
	if v.Tab == RFTabNRF24 {
		if v.NRFEditField != 0 {
			v.NRFEditField = 0
			v.NRFEditBuf = ""
			return true
		}
		if v.NRFTXConfirm {
			v.NRFTXConfirm = false
			return true
		}
		if v.NRFRXActive {
			v.StopAll()
			return true
		}
		if v.NRFMode != nrfModeMenu {
			v.NRFMode = nrfModeMenu
			return true
		}
		return false
	}
	if v.CCEditPayload {
		v.CCEditPayload = false
		v.CCEditBuf = ""
		return true
	}
	if v.CCTXConfirm {
		v.CCTXConfirm = false
		return true
	}
	if v.CCRSSIActive {
		v.StopAll()
		return true
	}
	if v.CCMode != ccModeMenu {
		v.CCMode = ccModeMenu
		return true
	}
	return false
}

func (v RFView) RenderLines(w, h int, pal theme.Palette, focused bool) []string {
	if v.Tab == RFTabCC1101 {
		return v.renderCC1101(w, h, pal, focused)
	}
	return v.renderNRF24(w, h, pal, focused)
}

func (v RFView) statusBadge(ready bool, active bool, pal theme.Palette) string {
	okSt := lipgloss.NewStyle().Bold(true).Foreground(pal.Success)
	warnSt := lipgloss.NewStyle().Bold(true).Foreground(pal.Warning)
	mutSt := lipgloss.NewStyle().Foreground(pal.Muted)
	errSt := lipgloss.NewStyle().Bold(true).Foreground(pal.Danger)

	if v.Probing || active {
		return warnSt.Render("RUN")
	}
	if ready {
		return okSt.Render("RDY")
	}
	if v.ProbeErr != "" {
		return errSt.Render("ERR")
	}
	return mutSt.Render("IDLE")
}

func (v RFView) renderHeader(title, badge string, w int, pal theme.Palette) string {
	hdrSt := lipgloss.NewStyle().Bold(true).Foreground(pal.Accent)
	left := hdrSt.Render(title)
	right := badge
	gap := max(1, w-lipgloss.Width(left)-lipgloss.Width(right))
	return left + strings.Repeat(" ", gap) + right
}

func (v RFView) renderMenu(title string, badge string, items []struct{ Name, Desc string }, cursor int, w, h int, pal theme.Palette, focused bool) []string {
	selSt := lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.SelectBg)
	txtSt := lipgloss.NewStyle().Foreground(pal.Text)
	mutSt := lipgloss.NewStyle().Foreground(pal.Muted)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)

	lines := []string{v.renderHeader(title, badge, w, pal)}
	avail := h - 1
	if v.ProbeErr != "" && avail > 2 {
		avail--
	}
	start, end := ScrollWindow(len(items), cursor, avail)
	for i := start; i < end; i++ {
		it := items[i]
		nameW := min(11, max(8, w/3))
		descW := max(0, w-nameW-3)
		rowText := " " + FitLine(Truncate(it.Name, nameW), nameW)
		if descW > 4 {
			rowText += " " + Truncate(it.Desc, descW)
		}
		if i == cursor && focused {
			lines = append(lines, selSt.Render(FitLine(rowText, w)))
		} else if i == cursor {
			lines = append(lines, txtSt.Bold(true).Render(FitLine("▸"+rowText[1:], w)))
		} else {
			lines = append(lines, txtSt.Render(FitLine(Truncate(" "+it.Name, nameW+1), nameW+1))+mutSt.Render(" "+Truncate(it.Desc, descW)))
		}
	}
	if v.ProbeErr != "" && len(lines) < h {
		lines = append(lines, errSt.Render(Truncate(v.ProbeErr, w)))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v RFView) renderTXWarning(radioName, detail string, w, h int, pal theme.Palette) []string {
	warnSt := lipgloss.NewStyle().Bold(true).Foreground(pal.Warning)
	txtSt := lipgloss.NewStyle().Foreground(pal.Text)
	mutSt := lipgloss.NewStyle().Foreground(pal.Muted)
	selSt := lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.SelectBg)

	lines := []string{
		warnSt.Render(Truncate("! TX CONFIRM: "+radioName, w)),
		txtSt.Render(Truncate("1. Attach antenna first!", w)),
		txtSt.Render(Truncate("2. Move away from radios", w)),
		mutSt.Render(Truncate(detail, w)),
		"",
		selSt.Render(FitLine(" [y/Enter] TX   [n/Esc] Back", w)),
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

// ------------------------------------------------------------------ nRF24 --

func (v RFView) renderNRF24(w, h int, pal theme.Palette, focused bool) []string {
	badge := v.statusBadge(v.Report.NRF24.Present, v.NRFScanning || v.NRFRXActive || v.NRFTXBusy, pal)
	switch v.NRFMode {
	case nrfModeProbe:
		return v.renderNRFProbe(w, h, pal, badge)
	case nrfModeScan:
		return v.renderNRFScan(w, h, pal, badge)
	case nrfModeRX:
		return v.renderNRFRX(w, h, pal, badge)
	case nrfModeTX:
		return v.renderNRFTX(w, h, pal, badge, focused)
	case nrfModeSettings:
		return v.renderNRFSettings(w, h, pal, badge, focused)
	default:
		return v.renderMenu("nRF24L01+", badge, nrfMenuItems, v.NRFMenuIdx, w, h, pal, focused)
	}
}

func (v RFView) renderNRFProbe(w, h int, pal theme.Palette, badge string) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)

	lines := []string{v.renderHeader("nRF24 Probe", badge, w, pal)}
	if v.Probing {
		lines = append(lines, mut.Render("Probing SPI0 / GPIO22+23..."))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if v.ProbeErr != "" && !v.Report.NRF24.Present {
		lines = append(lines, errSt.Render(Truncate(v.ProbeErr, w)))
		lines = append(lines, mut.Render("Press r to retry probe"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	n := v.Report.NRF24
	if !n.Present {
		lines = append(lines, mut.Render("Not probed yet (press r)"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	addr := strings.ToUpper(hex.EncodeToString(n.AddrP0[:]))
	lines = append(lines,
		lbl.Render("AddrP0 ")+txt.Render(addr),
		lbl.Render("CFG/ST ")+txt.Render(fmt.Sprintf("0x%02X / 0x%02X", n.Config, n.Status)),
		lbl.Render("CH/SET ")+txt.Render(fmt.Sprintf("ch%d (%dM) 0x%02X", n.RFCh, 2400+int(n.RFCh), n.RFSetup)),
		lbl.Render("EN_AA  ")+txt.Render(fmt.Sprintf("0x%02X  FIFO 0x%02X", n.EnAA, n.FIFOStatus)),
		mut.Render("r:reprobe  Esc:menu"),
	)
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v RFView) renderNRFScan(w, h int, pal theme.Palette, badge string) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	okSt := lipgloss.NewStyle().Foreground(pal.Success)
	warnSt := lipgloss.NewStyle().Foreground(pal.Warning)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)

	spanLbl := "ISM 0-83"
	if v.NRFScanFull {
		spanLbl = "ALL 0-125"
	}
	lines := []string{v.renderHeader("2.4G Scan "+spanLbl, badge, w, pal)}
	if v.NRFScanning {
		lines = append(lines, warnSt.Render("Sweeping RPD across channels..."))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if v.ProbeErr != "" && len(v.NRFScanHits) == 0 {
		lines = append(lines, errSt.Render(Truncate(v.ProbeErr, w)))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if len(v.NRFScanHits) == 0 {
		lines = append(lines, mut.Render("Press Space to scan channels"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	peakCh, peakVal := 0, -1
	for ch, pct := range v.NRFScanHits {
		if pct > peakVal {
			peakVal = pct
			peakCh = ch
		}
	}
	cur := clampInt(v.NRFScanCursor, 0, len(v.NRFScanHits)-1)
	curVal := v.NRFScanHits[cur]

	// Downsample channels into w-2 plot columns.
	cols := max(12, w-2)
	bars := renderSparkline(v.NRFScanHits, cols, cur, v.ASCII, pal)
	lines = append(lines,
		lbl.Render("Peak ")+okSt.Render(fmt.Sprintf("ch%d %dM (%d%%)", peakCh, 2400+peakCh, peakVal)),
		bars,
		lbl.Render("Curs ")+txt.Render(fmt.Sprintf("ch%d %dMHz %d%%", cur, 2400+cur, curVal)),
		mut.Render("←→:cur b:band Space:scan"),
	)
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v RFView) renderNRFRX(w, h int, pal theme.Palette, badge string) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	okSt := lipgloss.NewStyle().Foreground(pal.Success)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)

	lines := []string{v.renderHeader("nRF24 RX", badge, w, pal)}
	rpdTxt := mut.Render("RPD:0")
	if v.NRFRPD > 0 {
		rpdTxt = okSt.Render("RPD:1")
	}
	lines = append(lines, lbl.Render(fmt.Sprintf("ch%d %s ", v.NRFCfg.Channel, v.NRFCfg.Rate))+rpdTxt+mut.Render(fmt.Sprintf(" pkts:%d", len(v.NRFPkts))))
	if v.NRFRXErr != "" {
		lines = append(lines, errSt.Render(Truncate(v.NRFRXErr, w)))
	}
	avail := h - len(lines) - 1
	if avail > 0 {
		if len(v.NRFPkts) == 0 {
			state := "Stopped (Space to start)"
			if v.NRFRXActive {
				state = "Listening on " + v.NRFCfg.AddrHex + "..."
			}
			lines = append(lines, mut.Render(Truncate(state, w)))
		} else {
			start, end := ScrollWindow(len(v.NRFPkts), v.NRFRXScroll, avail)
			for i := start; i < end; i++ {
				p := v.NRFPkts[i]
				hx := strings.ToUpper(hex.EncodeToString(p.Payload))
				lines = append(lines, txt.Render(Truncate(fmt.Sprintf("%s %s", p.Time.Format("15:04:05"), hx), w)))
			}
		}
	}
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines, mut.Render("Space:run/stop c:clear ←→:ch"))
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v RFView) renderNRFTX(w, h int, pal theme.Palette, badge string, focused bool) []string {
	if v.NRFTXConfirm {
		detail := fmt.Sprintf("ch%d (%dMHz) %s %s", v.NRFCfg.Channel, 2400+v.NRFCfg.Channel, v.NRFCfg.Rate, v.NRFCfg.Power)
		return v.renderTXWarning("nRF24L01+", detail, w, h, pal)
	}
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	okSt := lipgloss.NewStyle().Foreground(pal.Success)
	warnSt := lipgloss.NewStyle().Foreground(pal.Warning)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)
	selSt := lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.SelectBg)

	ack := "NoACK"
	if v.NRFCfg.AutoACK {
		ack = "AutoACK"
	}
	lines := []string{
		v.renderHeader("nRF24 TX", badge, w, pal),
		lbl.Render("Target ") + txt.Render(fmt.Sprintf("ch%d %s %s", v.NRFCfg.Channel, v.NRFCfg.Rate, v.NRFCfg.Power)),
		lbl.Render("Frame  ") + txt.Render(fmt.Sprintf("%s %s", ack, Truncate(v.NRFCfg.PayloadHex, max(8, w-15)))),
	}
	btn := " [ Send Test Frame ] "
	if v.NRFTXBusy {
		lines = append(lines, warnSt.Render("Transmitting..."))
	} else if focused {
		lines = append(lines, selSt.Render(FitLine(btn, w)))
	} else {
		lines = append(lines, txt.Render(btn))
	}
	if v.NRFTXErr != "" {
		lines = append(lines, errSt.Render(Truncate(v.NRFTXErr, w)))
	} else if v.NRFTXRes != nil {
		r := v.NRFTXRes
		resLine := fmt.Sprintf("FIFO %02X->%02X ST=%02X OBS=%02X", r.FIFOPre, r.FIFOPost, r.Status, r.ObserveTX)
		if r.TXDone {
			lines = append(lines, okSt.Render("TX_DS: "+Truncate(resLine, w-7)))
		} else if r.MaxRT {
			lines = append(lines, warnSt.Render("MAX_RT: "+Truncate(resLine, w-8)))
		} else {
			lines = append(lines, errSt.Render(Truncate(resLine, w)))
		}
	} else {
		lines = append(lines, mut.Render("Antenna required before TX"))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v RFView) renderNRFSettings(w, h int, pal theme.Palette, badge string, focused bool) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	selSt := lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.SelectBg)
	warnSt := lipgloss.NewStyle().Foreground(pal.Warning)

	ack := "NoACK"
	if v.NRFCfg.AutoACK {
		ack = "AutoACK"
	}
	rows := []struct{ K, V string }{
		{"Channel", fmt.Sprintf("%d (%d MHz)", v.NRFCfg.Channel, 2400+v.NRFCfg.Channel)},
		{"Rate", v.NRFCfg.Rate.String()},
		{"Power", v.NRFCfg.Power.String()},
		{"ACK", ack},
		{"Addr", v.NRFCfg.AddrHex},
		{"Payload", v.NRFCfg.PayloadHex},
	}

	lines := []string{v.renderHeader("nRF24 Settings", badge, w, pal)}
	avail := h - 1
	if v.NRFEditField != 0 {
		avail--
	}
	start, end := ScrollWindow(len(rows), v.NRFSetIdx, avail)
	for i := start; i < end; i++ {
		r := rows[i]
		val := r.V
		if v.NRFEditField == 1 && i == 4 || v.NRFEditField == 2 && i == 5 {
			val = v.NRFEditBuf + "_"
		}
		line := fmt.Sprintf(" %-8s %s", r.K, val)
		if i == v.NRFSetIdx && focused {
			lines = append(lines, selSt.Render(FitLine(line, w)))
		} else {
			lines = append(lines, lbl.Render(fmt.Sprintf(" %-8s ", r.K))+txt.Render(Truncate(val, max(4, w-10))))
		}
	}
	if v.NRFEditField != 0 {
		lines = append(lines, warnSt.Render("Hex input: Enter=save Esc=cancel"))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

// ----------------------------------------------------------------- CC1101 --

func (v RFView) renderCC1101(w, h int, pal theme.Palette, focused bool) []string {
	badge := v.statusBadge(v.Report.CC1101.Present, v.CCRSSIActive || v.CCSweeping || v.CCTXBusy, pal)
	switch v.CCMode {
	case ccModeProbe:
		return v.renderCCProbe(w, h, pal, badge)
	case ccModeRSSI:
		return v.renderCCRSSI(w, h, pal, badge)
	case ccModeSweep:
		return v.renderCCSweep(w, h, pal, badge)
	case ccModeTX:
		return v.renderCCTX(w, h, pal, badge, focused)
	case ccModeSettings:
		return v.renderCCSettings(w, h, pal, badge, focused)
	default:
		return v.renderMenu("CC1101 Sub-GHz", badge, ccMenuItems, v.CCMenuIdx, w, h, pal, focused)
	}
}

func (v RFView) renderCCProbe(w, h int, pal theme.Palette, badge string) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)

	lines := []string{v.renderHeader("CC1101 Probe", badge, w, pal)}
	if v.Probing {
		lines = append(lines, mut.Render("Probing SPI0 / GPIO14..."))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if v.ProbeErr != "" && !v.Report.CC1101.Present {
		lines = append(lines, errSt.Render(Truncate(v.ProbeErr, w)))
		lines = append(lines, mut.Render("Press r to retry probe"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	c := v.Report.CC1101
	if !c.Present {
		lines = append(lines, mut.Render("Not probed yet (press r)"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	lines = append(lines,
		lbl.Render("ID     ")+txt.Render(fmt.Sprintf("PART=0x%02X VER=0x%02X", c.PartNum, c.Version)),
		lbl.Render("State  ")+txt.Render(fmt.Sprintf("%s (0x%02X)", subghz.MARCStr(c.MARCState), c.MARCState)),
		lbl.Render("Freq   ")+txt.Render(fmt.Sprintf("%.2f MHz", c.FreqMHz)),
		lbl.Render("PKTCTL ")+txt.Render(fmt.Sprintf("1:0x%02X 0:0x%02X", c.PKTCTRL1, c.PKTCTRL0)),
		mut.Render("r:reprobe  Esc:menu"),
	)
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v RFView) renderCCRSSI(w, h int, pal theme.Palette, badge string) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	okSt := lipgloss.NewStyle().Foreground(pal.Success)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)

	lines := []string{v.renderHeader("CC1101 RSSI", badge, w, pal)}
	lines = append(lines, lbl.Render("Tuned ")+txt.Render(fmt.Sprintf("%.2f MHz %s", v.CCCfg.FreqMHz, v.CCCfg.Mod)))
	if v.CCRSSIErr != "" {
		lines = append(lines, errSt.Render(Truncate(v.CCRSSIErr, w)))
	}
	ratio := (v.CCRSSIAvg + 120.0) / 80.0
	barW := max(10, w-2)
	lines = append(lines,
		okSt.Render(MiniBar(ratio, barW, v.ASCII)),
		lbl.Render("RSSI  ")+txt.Render(fmt.Sprintf("%.1f dBm  Peak %.1f", v.CCRSSIAvg, v.CCRSSIPeak)),
	)
	if v.CCRSSIActive {
		lines = append(lines, mut.Render(fmt.Sprintf("State %s  ←→:freq Space:stop", subghz.MARCStr(v.CCRSSIMarc))))
	} else {
		lines = append(lines, mut.Render("Space:start  p:preset  ←→:±0.1M"))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v RFView) renderCCSweep(w, h int, pal theme.Palette, badge string) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	okSt := lipgloss.NewStyle().Foreground(pal.Success)
	warnSt := lipgloss.NewStyle().Foreground(pal.Warning)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)

	band := subghz.CC1101SweepBands[clampInt(v.CCBandIdx, 0, len(subghz.CC1101SweepBands)-1)]
	lines := []string{v.renderHeader("Sweep "+band.Name, badge, w, pal)}
	if v.CCSweeping {
		lines = append(lines, warnSt.Render("Sweeping "+band.Name+"..."))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if v.CCSweepErr != "" {
		lines = append(lines, errSt.Render(Truncate(v.CCSweepErr, w)))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if len(v.CCSweepPts) == 0 {
		lines = append(lines, mut.Render("Press Space to sweep "+band.Name))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	vals := make([]int, len(v.CCSweepPts))
	peakIdx := 0
	for i, pt := range v.CCSweepPts {
		pct := int((pt.RSSIdBm + 120.0) * 100.0 / 80.0)
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		vals[i] = pct
		if pt.RSSIdBm > v.CCSweepPts[peakIdx].RSSIdBm {
			peakIdx = i
		}
	}
	cur := clampInt(v.CCSweepCursor, 0, len(v.CCSweepPts)-1)
	cols := max(12, w-2)
	lines = append(lines,
		lbl.Render("Peak ")+okSt.Render(fmt.Sprintf("%.2fM %.1fdBm", v.CCSweepPts[peakIdx].FreqMHz, v.CCSweepPts[peakIdx].RSSIdBm)),
		renderSparkline(vals, cols, cur, v.ASCII, pal),
		lbl.Render("Curs ")+txt.Render(fmt.Sprintf("%.2fM %.1fdBm", v.CCSweepPts[cur].FreqMHz, v.CCSweepPts[cur].RSSIdBm)),
		mut.Render("←→:cur b:band Space:sweep"),
	)
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v RFView) renderCCTX(w, h int, pal theme.Palette, badge string, focused bool) []string {
	if v.CCTXConfirm {
		pwr := subghz.CC1101PowerPresets[clampInt(v.CCCfg.PowerIdx, 0, len(subghz.CC1101PowerPresets)-1)]
		detail := fmt.Sprintf("%.2f MHz %s %s", v.CCCfg.FreqMHz, v.CCCfg.Mod, pwr.Label)
		return v.renderTXWarning("CC1101", detail, w, h, pal)
	}
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	mut := lipgloss.NewStyle().Foreground(pal.Muted)
	okSt := lipgloss.NewStyle().Foreground(pal.Success)
	warnSt := lipgloss.NewStyle().Foreground(pal.Warning)
	errSt := lipgloss.NewStyle().Foreground(pal.Danger)
	selSt := lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.SelectBg)

	pwr := subghz.CC1101PowerPresets[clampInt(v.CCCfg.PowerIdx, 0, len(subghz.CC1101PowerPresets)-1)]
	lines := []string{
		v.renderHeader("CC1101 TX", badge, w, pal),
		lbl.Render("Target ") + txt.Render(fmt.Sprintf("%.2fM %s %s", v.CCCfg.FreqMHz, v.CCCfg.Mod, pwr.Label)),
		lbl.Render("Data   ") + txt.Render(Truncate(v.CCCfg.PayloadHex, max(8, w-8))),
	}
	btn := " [ Send Test Packet ] "
	if v.CCTXBusy {
		lines = append(lines, warnSt.Render("Transmitting..."))
	} else if focused {
		lines = append(lines, selSt.Render(FitLine(btn, w)))
	} else {
		lines = append(lines, txt.Render(btn))
	}
	if v.CCTXErr != "" {
		lines = append(lines, errSt.Render(Truncate(v.CCTXErr, w)))
	} else if v.CCTXRes != nil {
		r := v.CCTXRes
		msg := fmt.Sprintf("TXBYTES %d->%d %s", r.PreBytes, r.PostBytes, subghz.MARCStr(r.MARCState))
		if r.PostBytes == 0 {
			lines = append(lines, okSt.Render("OK: "+Truncate(msg, w-4)))
		} else {
			lines = append(lines, warnSt.Render(Truncate(msg, w)))
		}
	} else {
		lines = append(lines, mut.Render("Antenna required before TX"))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v RFView) renderCCSettings(w, h int, pal theme.Palette, badge string, focused bool) []string {
	lbl := lipgloss.NewStyle().Foreground(pal.Secondary)
	txt := lipgloss.NewStyle().Foreground(pal.Text)
	selSt := lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.SelectBg)
	warnSt := lipgloss.NewStyle().Foreground(pal.Warning)

	pwr := subghz.CC1101PowerPresets[clampInt(v.CCCfg.PowerIdx, 0, len(subghz.CC1101PowerPresets)-1)]
	rows := []struct{ K, V string }{
		{"Freq", fmt.Sprintf("%.2f MHz", v.CCCfg.FreqMHz)},
		{"Mod", v.CCCfg.Mod.String()},
		{"Power", pwr.Label},
		{"Payload", v.CCCfg.PayloadHex},
	}
	lines := []string{v.renderHeader("CC1101 Settings", badge, w, pal)}
	avail := h - 1
	if v.CCEditPayload {
		avail--
	}
	start, end := ScrollWindow(len(rows), v.CCSetIdx, avail)
	for i := start; i < end; i++ {
		r := rows[i]
		val := r.V
		if v.CCEditPayload && i == 3 {
			val = v.CCEditBuf + "_"
		}
		line := fmt.Sprintf(" %-8s %s", r.K, val)
		if i == v.CCSetIdx && focused {
			lines = append(lines, selSt.Render(FitLine(line, w)))
		} else {
			lines = append(lines, lbl.Render(fmt.Sprintf(" %-8s ", r.K))+txt.Render(Truncate(val, max(4, w-10))))
		}
	}
	if v.CCEditPayload {
		lines = append(lines, warnSt.Render("Hex input: Enter=save Esc=cancel"))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func renderSparkline(vals []int, cols int, curIdx int, ascii bool, pal theme.Palette) string {
	if len(vals) == 0 || cols <= 0 {
		return ""
	}
	blocks := []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	if ascii {
		blocks = []rune{'.', '_', '-', '=', '+', '*', '#', '@'}
	}
	curCol := curIdx * cols / len(vals)
	if curCol >= cols {
		curCol = cols - 1
	}
	curStyle := lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.Accent)
	barStyle := lipgloss.NewStyle().Foreground(pal.Success)
	var b strings.Builder
	for c := 0; c < cols; c++ {
		start := c * len(vals) / cols
		end := (c + 1) * len(vals) / cols
		if end <= start {
			end = start + 1
		}
		if end > len(vals) {
			end = len(vals)
		}
		mx := 0
		for i := start; i < end; i++ {
			if vals[i] > mx {
				mx = vals[i]
			}
		}
		idx := mx * (len(blocks) - 1) / 100
		if idx < 0 {
			idx = 0
		}
		if idx >= len(blocks) {
			idx = len(blocks) - 1
		}
		ch := string(blocks[idx])
		if c == curCol {
			b.WriteString(curStyle.Render(ch))
		} else {
			b.WriteString(barStyle.Render(ch))
		}
	}
	return b.String()
}
