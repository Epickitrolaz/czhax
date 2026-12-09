package ui

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/subghz"
	"github.com/czhax/czhax/internal/theme"
)

const g24SpecMaxZoom = 4 // 1x..16x zoom across 126 channels

type g24EditKind int

const (
	g24EditNone g24EditKind = iota
	g24EditMouseCh
	g24EditMousePrefix
	g24EditJamCh
	g24EditJamStart
	g24EditJamEnd
	g24EditJamStep
	g24EditJamHop
	g24EditJamCal
	g24EditJamList
	g24EditJamListAdd
	g24EditJamListItem
	g24EditJamPresetSave
	g24EditJamPresetSaveAs
	g24EditJamPresetRename
)

// G24View implements the 3-tab 2.4 GHz workbench mirroring SubGHz:
//
//	Spec (Bars/Waterfall + Zoom) -> Mouse (MouseJack form + find/capture/replay) ->
//	Jam (mode/range/ch/hop/power/rate).
type G24View struct {
	ASCII   bool
	Marquee Marquee

	BusFactory func() subghz.Bus
	LogDir     string

	Probing  bool
	ProbeOK  bool
	ProbeErr string

	Cfg subghz.NRF24Config

	// Shared manual prompt (used by Mouse Channel/Prefix and Jam Channel)
	EditKind    g24EditKind
	PromptInput string
	PromptErr   string

	// Spec tab (RPD spectrum / waterfall entry tab)
	Scanning            bool
	ScanAuto            bool
	ScanPreset          int
	ScanCycle           int
	ScanContrast        int
	ScanHits            []int
	ScanWaterfall       [][]float64
	ScanView            subSpecView
	ScanFull            bool
	ScanZoom            int
	ScanCursor          int
	ScanCursorCh        int
	ScanCursorSet       bool
	ScanPendingFocusCh  int
	ScanPendingFocusSet bool
	ScanStartCh         int
	ScanEndCh           int
	ScanLastCols        int
	ScanSeq             int
	ScanCancel          context.CancelFunc
	ScanCh              chan g24ScanUpdate
	ScanErr             string

	// MouseJack tab
	MouseCursor     int
	MouseAuto       bool
	MouseAutoSeq    int
	MouseAutoCxl    context.CancelFunc
	MouseAutoCh     chan subghz.MouseAutoUpdate
	MouseAutoCycle  int
	MouseAutoCurCh  int
	MouseAutoPrefix uint16
	MouseFind       bool
	MouseShowHits   bool
	MouseShowPkts   bool
	MouseSeq        int
	MouseCxl        context.CancelFunc
	MouseCh         chan g24FindUpdate
	MouseScanAddr   uint16
	MouseHits       []subghz.PrefixHit
	MouseHitSel     int
	MouseCapturing  bool
	SniffSeq        int
	SniffCxl        context.CancelFunc
	SniffCh         chan g24SniffUpdate
	SniffPrefix     uint16
	MousePkts       []subghz.SniffPacket
	MouseSel        int
	MouseErr        string
	MouseMsg        string
	MouseConfirm    bool

	// Jam tab (fully customizable TX modes: range/start/end/step/list/hop/order/cal/power)
	JamCursor          int
	JamPreset          int
	JamPresetStore     subghz.JamPresetStore
	JamPresetPath      string
	JamShowPresets     bool
	JamPresetsCursor   int
	JamShowPresetMenu  bool
	JamPresetMenuIdx   int
	JamPresetMenuCur   int
	JamPresetDeleteIdx int
	JamMode            int // subghz.JamCarrier, JamFlood, JamSweep, JamList or JamWide
	JamSpotCh          int
	JamStartCh         int
	JamEndCh           int
	JamStep            int
	JamOrder           int
	JamCalCh           int // -1 = auto midpoint, 0..125 = explicit VCO calibration anchor
	JamListChans       []int
	JamShowList        bool
	JamListCursor      int
	JamHopIdx          int
	JamHopCustomUS     int // <0 = use NRF24JamHopOptionsUS[JamHopIdx], >=0 = custom us
	JamPowerIdx        int // 0 = -18 dBm (PA_MIN)
	JamActive      bool
	JamSeq         int
	JamCxl         context.CancelFunc
	JamCh          chan g24JamUpdate
	JamSent        int
	JamPassLen     int
	JamCurCh       int
	JamStart       time.Time
	JamErr         string
	JamConfirm     bool

	// Terminal pixel capabilities injected by AppModel for Sixel/TrueColor waterfall.
	Caps      TermCaps
	SixelRow1 int
	SixelCol1 int
}

type g24ScanUpdate struct {
	hits    []int
	startCh int
	endCh   int
	cycle   int
}

type g24JamUpdate struct {
	sent    int
	curCh   int
	passLen int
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

// NewG24View creates a 2.4 GHz view with PA_MIN (-18 dBm) and channel 75 defaults.
func NewG24View(logDir string, configPath ...string) G24View {
	cfgPath := ""
	if len(configPath) > 0 {
		cfgPath = configPath[0]
	}
	presetPath := subghz.DefaultJamPresetStorePath(cfgPath)
	store, err := subghz.LoadJamPresetStore(presetPath)
	cfg := subghz.DefaultNRF24Config()
	p0 := store.ByIndex(0)
	v := G24View{
		BusFactory:         func() subghz.Bus { return subghz.NewLinuxBus() },
		LogDir:             logDir,
		Cfg:                cfg,
		SniffPrefix:        0x00AA,
		MouseSel:           -1,
		ScanPreset:         0,
		ScanAuto:           true,
		JamPreset:          0,
		JamPresetStore:     store,
		JamPresetPath:      presetPath,
		JamPresetDeleteIdx: -1,
		JamMode:            p0.Mode,
		JamSpotCh:          cfg.Channel,
		JamStartCh:         p0.StartCh,
		JamEndCh:           p0.EndCh,
		JamStep:            max(1, p0.Step),
		JamOrder:           subghz.JamOrderUp,
		JamCalCh:           -1,
		JamListChans:       append([]int(nil), subghz.NRF24JamChannelList...),
		JamHopIdx:          subghz.NRF24JamDefaultHopIdx, // 25 ms
		JamHopCustomUS:     -1,
		JamPowerIdx:        0, // PA_MIN (-18 dBm)
	}
	if err != nil {
		v.JamErr = "Presets: " + err.Error()
	}
	return v
}

func (v G24View) IsTextInput() bool { return v.EditKind != g24EditNone }

func (v *G24View) BeginEdit(kind g24EditKind) {
	v.EditKind = kind
	v.PromptErr = ""
	switch kind {
	case g24EditMouseCh:
		v.PromptInput = strconv.Itoa(clampInt(v.Cfg.Channel, 0, 125))
	case g24EditJamCh:
		v.PromptInput = strconv.Itoa(v.EffectiveJamCh())
	case g24EditJamStart:
		lo, _ := v.JamRange()
		v.PromptInput = strconv.Itoa(lo)
	case g24EditJamEnd:
		_, hi := v.JamRange()
		v.PromptInput = strconv.Itoa(hi)
	case g24EditJamStep:
		v.PromptInput = strconv.Itoa(v.EffectiveJamStep())
	case g24EditJamHop:
		us := v.JamHopUS()
		if us == 0 {
			v.PromptInput = "0"
		} else {
			v.PromptInput = strings.TrimSuffix(subghz.FormatHopUS(us), " ms")
		}
	case g24EditJamCal:
		if v.JamCalCh < 0 {
			v.PromptInput = "auto"
		} else {
			v.PromptInput = strconv.Itoa(clampInt(v.JamCalCh, 0, 125))
		}
	case g24EditJamList:
		parts := make([]string, len(v.JamListChans))
		for i, ch := range v.JamListChans {
			parts[i] = strconv.Itoa(clampInt(ch, 0, 125))
		}
		v.PromptInput = strings.Join(parts, ",")
	case g24EditJamListAdd:
		v.PromptInput = ""
	case g24EditJamListItem:
		idx := v.JamListCursor - 2
		if idx >= 0 && idx < len(v.JamListChans) {
			v.PromptInput = strconv.Itoa(clampInt(v.JamListChans[idx], 0, 125))
		} else {
			v.PromptInput = ""
		}
	case g24EditJamPresetSave:
		v.PromptInput = ""
	case g24EditJamPresetSaveAs:
		src := v.JamPresetStore.ByIndex(v.JamPresetMenuIdx)
		v.PromptInput = src.Name + " copy"
	case g24EditJamPresetRename:
		src := v.JamPresetStore.ByIndex(v.JamPresetMenuIdx)
		v.PromptInput = src.Name
	case g24EditMousePrefix:
		v.PromptInput = fmt.Sprintf("%04X", v.SniffPrefix)
	default:
		v.PromptInput = ""
	}
}

func (v *G24View) newBus() subghz.Bus {
	if v.BusFactory != nil {
		return v.BusFactory()
	}
	return subghz.NewLinuxBus()
}

func (v G24View) BaseScanRange() (int, int) {
	p := subghz.NRF24BandPresetByIndex(v.ScanPreset)
	return p.StartCh, p.EndCh
}

func (v G24View) ScanZoomLabel() string {
	return fmt.Sprintf("%dx", 1<<uint(clampInt(v.ScanZoom, 0, g24SpecMaxZoom)))
}

func (v G24View) scanFocusCh() int {
	lo, hi := v.BaseScanRange()
	if v.ScanPendingFocusSet && v.ScanPendingFocusCh >= lo && v.ScanPendingFocusCh <= hi {
		return v.ScanPendingFocusCh
	}
	if v.ScanCursorSet && v.ScanCursorCh >= lo && v.ScanCursorCh <= hi {
		return v.ScanCursorCh
	}
	if len(v.ScanHits) > 0 && v.ScanEndCh >= v.ScanStartCh {
		cur := clampInt(v.ScanCursor, 0, len(v.ScanHits)-1)
		return clampInt(v.ScanStartCh+cur, lo, hi)
	}
	return (lo + hi) / 2
}

// EffectiveScanRange returns the channel window narrowed around the cursor for
// the active zoom factor while staying inside the selected preset bounds.
func (v G24View) EffectiveScanRange() (int, int) {
	return v.effectiveScanRangeAt(v.ScanZoom)
}

func (v G24View) effectiveScanRangeAt(zoom int) (int, int) {
	lo, hi := v.BaseScanRange()
	z := clampInt(zoom, 0, g24SpecMaxZoom)
	if z <= 0 {
		return lo, hi
	}
	span := hi - lo + 1
	if span <= 5 {
		return lo, hi
	}
	eff := span >> uint(z)
	if eff < 5 {
		eff = min(span, 5)
	}
	if eff >= span {
		return lo, hi
	}
	focus := v.scanFocusCh()
	s := focus - eff/2
	if s < lo {
		s = lo
	}
	e := s + eff - 1
	if e > hi {
		e = hi
		s = max(lo, e-eff+1)
	}
	return s, e
}

// ScanRange returns the active effective scan range [startCh, endCh].
func (v G24View) ScanRange() (int, int) {
	return v.EffectiveScanRange()
}

// SelectedScanCh returns the channel under the spectrum/waterfall cursor.
func (v G24View) SelectedScanCh() int {
	lo, hi := v.EffectiveScanRange()
	return clampInt(v.scanFocusCh(), lo, hi)
}

// SetSpecZoom adjusts 2.4 GHz spectrum/waterfall zoom around the cursor and
// reports whether a sweep needs to re-run for the new channel window.
func (v *G24View) SetSpecZoom(delta int) bool {
	next := clampInt(v.ScanZoom+delta, 0, g24SpecMaxZoom)
	if next == v.ScanZoom {
		return false
	}
	if delta > 0 {
		curS, curE := v.effectiveScanRangeAt(v.ScanZoom)
		nxtS, nxtE := v.effectiveScanRangeAt(next)
		if (nxtE - nxtS) >= (curE - curS) {
			return false
		}
	}
	focus := v.scanFocusCh()
	v.ScanPendingFocusCh = focus
	v.ScanPendingFocusSet = true
	v.ScanCursorCh = focus
	v.ScanCursorSet = true
	v.ScanZoom = next
	v.ScanWaterfall = nil
	hadHits := len(v.ScanHits) > 0
	v.ScanHits = nil
	return v.Scanning || hadHits
}

// MoveSpecCursorCols shifts the spectrum/waterfall cursor by deltaCols columns.
func (v *G24View) MoveSpecCursorCols(deltaCols, paneCols int) {
	lo, hi := v.EffectiveScanRange()
	span := hi - lo
	if span <= 0 {
		v.ScanCursorCh = lo
		v.ScanCursor = 0
		return
	}
	cols := paneCols
	if cols <= 0 {
		cols = v.ScanLastCols
	}
	if cols < 8 {
		cols = 34
	}
	v.ScanLastCols = cols

	cur := v.scanFocusCh()
	if cur < lo || cur > hi {
		cur = (lo + hi) / 2
	}
	step := max(1, int(math.Round(float64(span)/float64(max(1, cols-1)))))
	cur = clampInt(cur+deltaCols*step, lo, hi)
	v.ScanCursorCh = cur
	v.ScanCursorSet = true
	if v.ScanPendingFocusSet {
		v.ScanPendingFocusCh = cur
	}
	if len(v.ScanHits) > 0 {
		v.ScanCursor = clampInt(cur-v.ScanStartCh, 0, len(v.ScanHits)-1)
	}
}

// CaptureSelectedCh locks Mouse & Jam spot channels from the spectrum cursor.
func (v *G24View) CaptureSelectedCh() int {
	ch := v.SelectedScanCh()
	v.Cfg.Channel = ch
	v.JamSpotCh = ch
	v.MouseCursor = 0
	v.ScanFull = false
	v.StopScan()
	return ch
}

// ToggleSpecView switches between bar graph and waterfall mode.
func (v *G24View) ToggleSpecView() {
	v.ScanView = subSpecView((int(v.ScanView) + 1) % int(subSpecViewCount))
	if v.ScanView != subSpecViewWaterfall {
		v.ScanFull = false
	}
}

// ToggleSpecFullscreen toggles fullscreen waterfall mode.
func (v *G24View) ToggleSpecFullscreen() bool {
	if !v.Scanning && len(v.ScanHits) == 0 {
		v.ScanFull = false
		return false
	}
	v.ScanFull = !v.ScanFull
	return v.ScanFull
}

func (v *G24View) pushScanWaterfallRow(hits []int) {
	if len(hits) == 0 {
		return
	}
	const maxHistory = 160
	raw := make([]float64, len(hits))
	for i, h := range hits {
		raw[i] = float64(h)
	}
	row := resampleBinsWithFloor(raw, min(len(raw), 320), 0)
	cp := make([]float64, len(row))
	copy(cp, row)
	v.ScanWaterfall = append([][]float64{cp}, v.ScanWaterfall...)
	if len(v.ScanWaterfall) > maxHistory {
		v.ScanWaterfall = v.ScanWaterfall[:maxHistory]
	}
}

func (v G24View) specCursorColumn(cols, startCh, endCh int) int {
	if cols <= 1 || endCh <= startCh {
		return 0
	}
	ch := v.scanFocusCh()
	col := int(math.Round(float64(ch-startCh) / float64(endCh-startCh) * float64(cols-1)))
	return clampIndex(col, cols)
}

func g24ContrastWindow(vals []float64, mode int) (lo, hi, gamma float64) {
	if mode == 0 || len(vals) == 0 {
		return 0, 100, 1.0
	}
	lo, hi = vals[0], vals[0]
	for _, x := range vals[1:] {
		if x < lo {
			lo = x
		}
		if x > hi {
			hi = x
		}
	}
	if hi-lo < 20 {
		hi = lo + 20
		if hi > 100 {
			hi = 100
			lo = max(0, hi-20)
		}
	}
	if mode == 2 {
		return lo, hi, 0.72
	}
	return lo, hi, 1.0
}

func (v G24View) AllJamPresets() []subghz.NRF24JamPreset {
	return v.JamPresetStore.All()
}

func (v G24View) CustomJamPresetIndex() int {
	n := v.JamPresetStore.BuiltInCount()
	if n <= 0 {
		return 0
	}
	return n - 1
}

func (v G24View) JamPresetDef() subghz.NRF24JamPreset {
	return v.JamPresetStore.ByIndex(v.JamPreset)
}

func (v *G24View) ApplyJamPreset(idx int) {
	all := v.AllJamPresets()
	n := len(all)
	if n == 0 {
		return
	}
	v.JamPreset = ((idx % n) + n) % n
	p := all[v.JamPreset]
	v.JamMode = p.Mode
	if p.Name != "Custom" {
		v.JamStartCh = p.StartCh
		v.JamEndCh = p.EndCh
		if p.SpotCh > 0 || p.Mode == subghz.JamCarrier {
			v.JamSpotCh = clampInt(p.SpotCh, 0, 125)
		} else {
			v.JamSpotCh = p.StartCh
		}
		if p.Step > 0 {
			v.JamStep = p.Step
		} else {
			v.JamStep = 1
		}
		if len(p.List) > 0 {
			v.JamListChans = append([]int(nil), p.List...)
		} else if p.Mode == subghz.JamList {
			v.JamListChans = append([]int(nil), subghz.NRF24JamChannelList...)
		}
	}
	if p.HasOpts {
		v.JamOrder = clampInt(p.Order, 0, subghz.JamOrderCount-1)
		v.JamCalCh = p.CalCh
		v.SetJamHopUS(p.HopUS)
		v.Cfg.Rate = subghz.NRF24Rate(clampInt(p.Rate, int(subghz.NRFRate1Mbps), int(subghz.NRFRate250kbps)))
		v.JamPowerIdx = clampInt(p.Power, int(subghz.NRFPowerMin), int(subghz.NRFPowerMax))
	}
}

func (v *G24View) SetJamHopUS(us int) {
	if us < 0 {
		us = 0
	}
	for i, opt := range subghz.NRF24JamHopOptionsUS {
		if opt == us {
			v.JamHopIdx = i
			v.JamHopCustomUS = -1
			return
		}
	}
	v.JamHopCustomUS = us
}

func (v G24View) SnapshotJamPreset(name, note string) subghz.NRF24JamPreset {
	startCh, endCh := clampInt(v.JamStartCh, 0, 125), clampInt(v.JamEndCh, 0, 125)
	if endCh < startCh {
		startCh, endCh = endCh, startCh
	}
	if v.JamMode == subghz.JamList {
		startCh, endCh = subghz.ChannelSliceBounds(v.EffectiveJamList())
	} else if v.JamMode == subghz.JamCarrier {
		ch := v.EffectiveJamCh()
		startCh, endCh = ch, ch
	}
	return subghz.NRF24JamPreset{
		Name:    name,
		StartCh: startCh,
		EndCh:   endCh,
		Step:    v.EffectiveJamStep(),
		Mode:    v.JamMode,
		List:    append([]int(nil), v.EffectiveJamList()...),
		SpotCh:  v.EffectiveJamCh(),
		Order:   v.JamOrder,
		HopUS:   v.JamHopUS(),
		CalCh:   v.JamCalCh,
		Rate:    int(v.Cfg.Rate),
		Power:   v.JamPowerIdx,
		HasOpts: true,
		Note:    note,
	}
}

func (v *G24View) SaveJamPresetStore() error {
	if err := subghz.SaveJamPresetStore(v.JamPresetPath, v.JamPresetStore); err != nil {
		v.JamErr = "Save presets: " + err.Error()
		return err
	}
	v.JamErr = ""
	return nil
}

func (v G24View) EffectiveJamCh() int {
	return clampInt(v.JamSpotCh, 0, 125)
}

func (v G24View) EffectiveJamStep() int {
	s := v.JamStep
	if s <= 0 {
		if v.JamMode == subghz.JamWide {
			return 2
		}
		return 1
	}
	return clampInt(s, 1, 64)
}

func (v G24View) JamRange() (int, int) {
	if v.JamMode == subghz.JamCarrier {
		ch := v.EffectiveJamCh()
		return ch, ch
	}
	if v.JamMode == subghz.JamList {
		return subghz.ChannelSliceBounds(v.EffectiveJamList())
	}
	lo := clampInt(v.JamStartCh, 0, 125)
	hi := clampInt(v.JamEndCh, 0, 125)
	if hi < lo {
		lo, hi = hi, lo
	}
	return lo, hi
}

func (v G24View) EffectiveJamList() []int {
	if len(v.JamListChans) == 0 {
		return subghz.NRF24JamChannelList
	}
	return v.JamListChans
}

func (v G24View) EffectiveJamCalCh() int {
	if v.JamCalCh >= 0 {
		return clampInt(v.JamCalCh, 0, 125)
	}
	lo, hi := v.JamRange()
	return (lo + hi) / 2
}

func (v G24View) JamSequence() []int {
	lo, hi := v.JamRange()
	return subghz.BuildNRF24JamSequence(v.JamMode, lo, hi, v.EffectiveJamStep(), v.JamOrder, v.EffectiveJamList())
}

func (v G24View) JamHopUS() int {
	if v.JamHopCustomUS >= 0 {
		return v.JamHopCustomUS
	}
	i := clampInt(v.JamHopIdx, 0, len(subghz.NRF24JamHopOptionsUS)-1)
	return subghz.NRF24JamHopOptionsUS[i]
}

func (v G24View) JamHopMS() int {
	return v.JamHopUS() / 1000
}

func (v G24View) JamPower() subghz.NRF24Power {
	return subghz.NRF24Power(clampInt(v.JamPowerIdx, int(subghz.NRFPowerMin), int(subghz.NRFPowerMax)))
}

// StopScan cancels the streaming RPD scan. The next start gets a fresh seq so
// late results from the old pass are ignored.
func (v *G24View) StopScan() {
	if v.ScanCancel != nil {
		v.ScanCancel()
		v.ScanCancel = nil
	}
	v.Scanning = false
	v.ScanCh = nil
	v.ScanSeq++
}

func (v *G24View) StopJam() {
	if v.JamCxl != nil {
		v.JamCxl()
		v.JamCxl = nil
	}
	v.JamActive = false
	v.JamCh = nil
	v.JamSeq++
}

func (v *G24View) AnyActive() bool {
	return v.Scanning || v.JamActive || v.MouseAuto || v.MouseFind || v.MouseCapturing
}

func (v *G24View) StopAll() {
	v.StopScan()
	v.StopJam()
	if v.MouseAutoCxl != nil {
		v.MouseAutoCxl()
		v.MouseAutoCxl = nil
	}
	v.MouseAuto = false
	v.MouseAutoCh = nil
	v.MouseAutoSeq++
	v.MouseCapturing = false
	if v.SniffCxl != nil {
		v.SniffCxl()
		v.SniffCxl = nil
	}
	v.SniffCh = nil
	v.SniffSeq++
	if v.MouseCxl != nil {
		v.MouseCxl()
		v.MouseCxl = nil
	}
	v.MouseFind = false
	v.MouseCh = nil
	v.MouseSeq++
}

func (v *G24View) HandleEsc() bool {
	if v.EditKind != g24EditNone {
		v.EditKind = g24EditNone
		v.PromptErr = ""
		return true
	}
	if v.JamConfirm {
		v.JamConfirm = false
		return true
	}
	if v.JamPresetDeleteIdx >= 0 {
		v.JamPresetDeleteIdx = -1
		return true
	}
	if v.JamShowPresetMenu {
		v.JamShowPresetMenu = false
		return true
	}
	if v.JamShowPresets {
		v.JamShowPresets = false
		return true
	}
	if v.JamShowList {
		v.JamShowList = false
		return true
	}
	if v.MouseConfirm {
		v.MouseConfirm = false
		return true
	}
	if v.JamActive {
		v.StopJam()
		return true
	}
	if v.MouseAuto || v.MouseFind || v.MouseCapturing {
		v.StopAll()
		return true
	}
	if v.ScanFull {
		v.ScanFull = false
		return true
	}
	if v.Scanning {
		v.StopScan()
		return true
	}
	if v.MouseShowPkts {
		v.MouseShowPkts = false
		return true
	}
	if v.MouseShowHits {
		v.MouseShowHits = false
		return true
	}
	return false
}

func (v G24View) RenderLines(w, h int, pal theme.Palette, tab G24Tab, focused bool) []string {
	if v.EditKind != g24EditNone {
		return v.renderPrompt(w, h, pal, focused)
	}
	switch tab {
	case G24TabMouse:
		return v.renderMouse(w, h, pal, focused)
	case G24TabJam:
		return v.renderJam(w, h, pal, focused)
	default:
		return v.renderSpec(w, h, pal, focused)
	}
}

func (v G24View) renderPrompt(w, h int, pal theme.Palette, focused bool) []string {
	title := "Manual Channel"
	subtitle := "Channel 0-125 or MHz 2400-2525"
	switch v.EditKind {
	case g24EditMousePrefix:
		title = "Address Prefix"
		subtitle = "4 hex digits (e.g. 00AA)"
	case g24EditJamStep:
		title = "Hop Step Size"
		subtitle = "Channels to skip (1-64)"
	case g24EditJamHop:
		title = "Hop Interval"
		subtitle = "ms (0, 0.1, 2.5) or us (150us)"
	case g24EditJamCal:
		title = "VCO Cal Anchor"
		subtitle = "Channel 0-125, MHz, or auto"
	case g24EditJamList:
		title = "Custom Channels"
		subtitle = "e.g. 1-121/5 or 2,26,80"
	case g24EditJamListAdd:
		title = "Add Channels"
		subtitle = "Single ch or range (e.g. 1-81/5)"
	case g24EditJamListItem:
		title = "Edit Channel"
		subtitle = "Channel 0-125 or MHz 2400-2525"
	case g24EditJamPresetSave:
		title = "Save Preset"
		subtitle = "Name (max 24 chars)"
	case g24EditJamPresetSaveAs:
		title = "Copy Preset"
		subtitle = "New preset name (max 24 chars)"
	case g24EditJamPresetRename:
		title = "Rename Preset"
		subtitle = "New name (max 24 chars)"
	}
	return RenderPrompt(PromptOpts{
		Title:    DrillTitle(title, v.ASCII),
		Subtitle: subtitle,
		Value:    v.PromptInput,
		Err:      v.PromptErr,
		Focused:  focused,
	}, w, h, pal, v.Marquee)
}

func (v G24View) badge(running bool, pal theme.Palette) string {
	if running {
		return RenderBadge(BadgeRun, pal)
	}
	if v.ProbeOK {
		return RenderBadge(BadgeReady, pal)
	}
	if v.ProbeErr != "" {
		return RenderBadge(BadgeErr, pal)
	}
	return RenderBadge(BadgeIdle, pal)
}

func (v G24View) renderSpec(w, h int, pal theme.Palette, focused bool) []string {
	lbl := styleSecondary(pal)
	txt := styleText(pal)
	mut := styleMuted(pal)
	ok := styleSuccess(pal)
	warn := styleWarningBold(pal)
	errSt := styleDanger(pal)

	preset := subghz.NRF24BandPresetByIndex(v.ScanPreset)
	start, end := v.EffectiveScanRange()
	zoomTag := ""
	if v.ScanZoom > 0 {
		zoomTag = " " + v.ScanZoomLabel()
	}
	title := fmt.Sprintf("2.4G %s%s", preset.Name, zoomTag)
	if v.Scanning && v.ScanCycle > 0 {
		title = fmt.Sprintf("2.4G %s%s c%d", preset.Name, zoomTag, v.ScanCycle)
	}
	selCh := v.SelectedScanCh()
	curPctStr := "--"
	curVal := 0
	if len(v.ScanHits) > 0 {
		cur := clampInt(v.ScanCursor, 0, len(v.ScanHits)-1)
		curVal = v.ScanHits[cur]
		curPctStr = fmt.Sprintf("%d%%", curVal)
	}

	var lines []string
	if v.ScanFull && v.ScanView == subSpecViewWaterfall && (len(v.ScanHits) > 0 || v.Scanning) {
		dot := "■"
		headStyle := styleAccent(pal)
		if v.Scanning {
			dot = "●"
			headStyle = ok
		}
		head := fmt.Sprintf("%s ch%d-%d%s ch%d (%dM) %s f:pane",
			dot, start, end, zoomTag, selCh, 2400+selCh, curPctStr)
		lines = []string{headStyle.Render(v.Marquee.FitLine(head, w))}
	} else {
		lines = []string{PaneHeaderMarquee(title, v.badge(v.Scanning, pal), w, pal, v.Marquee)}
		if v.ScanErr != "" {
			lines = append(lines, errSt.Render(Truncate(v.ScanErr, w)))
		} else if v.ProbeErr != "" && len(v.ScanHits) == 0 {
			lines = append(lines, errSt.Render(Truncate(v.ProbeErr, w)))
		}
	}

	if v.Scanning && len(v.ScanHits) == 0 {
		lines = append(lines,
			warn.Render(v.Marquee.FitLine(fmt.Sprintf("Sweeping %d-%d MHz%s… ch%d", 2400+start, 2400+end, zoomTag, selCh), w)),
			mut.Render(v.Marquee.FitLine("Ent:select  m:wfall  p:preset", w)),
		)
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	if len(v.ScanHits) == 0 {
		lines = append(lines,
			lbl.Render("Range ")+txt.Render(fmt.Sprintf("%d-%d MHz%s  ch%d", 2400+start, 2400+end, zoomTag, selCh)),
			mut.Render(v.Marquee.FitLine("Space: sweep  Ent: select @cur", w)),
			mut.Render(v.Marquee.FitLine("m: wfall  z/x: zoom  p: preset", w)),
			mut.Render(v.Marquee.FitLine("a: auto repeat  r: probe", w)),
		)
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	dispStart, dispEnd := start, end
	if v.ScanEndCh >= v.ScanStartCh && len(v.ScanHits) == v.ScanEndCh-v.ScanStartCh+1 {
		dispStart, dispEnd = v.ScanStartCh, v.ScanEndCh
	}
	raw := make([]float64, len(v.ScanHits))
	peakIdx, peakVal := 0, -1
	for i, pct := range v.ScanHits {
		raw[i] = float64(pct)
		if pct > peakVal {
			peakVal = pct
			peakIdx = i
		}
	}
	lo, hi, gamma := g24ContrastWindow(raw, v.ScanContrast)
	cur := clampInt(v.ScanCursor, 0, len(v.ScanHits)-1)
	peakCh := dispStart + peakIdx

	if v.ScanView == subSpecViewWaterfall {
		sixel := v.Caps.Sixel && v.SixelRow1 > 0 && v.SixelCol1 > 0
		headerRows := len(lines)
		footerRows := 1
		if v.ScanFull {
			footerRows = 0
		}
		if !sixel {
			footerRows++
		}
		canvasH := max(2, h-headerRows-footerRows)
		cellW := max(3, v.Caps.CellW)
		canvasRows, usedSixel := renderWaterfallCanvas(waterfallCanvasOpts{
			Width:     w,
			CanvasH:   canvasH,
			Bins:      raw,
			History:   v.ScanWaterfall,
			DefaultDB: 0,
			LoDB:      lo,
			HiDB:      hi,
			Gamma:     gamma,
			CursorCol: v.specCursorColumn(w, dispStart, dispEnd),
			CursorPx:  v.specCursorColumn(w*cellW, dispStart, dispEnd),
			Caps:      v.Caps,
			SixelRow1: v.SixelRow1 + headerRows,
			SixelCol1: v.SixelCol1,
			ASCII:     v.ASCII,
			Pal:       pal,
		})
		lines = append(lines, canvasRows...)
		if !v.ScanFull {
			modeHint := "Ent:sel f:full"
			if !usedSixel {
				modeHint = fmt.Sprintf("pk ch%d", peakCh)
			}
			readout := fmt.Sprintf("ch%d %dM %d%% %s · %s", selCh, 2400+selCh, curVal, v.ScanZoomLabel(), modeHint)
			lines = append(lines, lbl.Render(v.Marquee.FitLine(readout, w)))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	vals := make([]int, len(v.ScanHits))
	for i, pct := range v.ScanHits {
		vals[i] = dbmToPercent(float64(pct), lo, hi, gamma)
	}
	win := fmt.Sprintf("0..100%%")
	if v.ScanContrast > 0 {
		win = fmt.Sprintf("win %.0f/%.0f%%", lo, hi)
	}
	lines = append(lines, lbl.Render("Peak ")+ok.Render(v.Marquee.FitLine(fmt.Sprintf("ch%d %dM %d%% %s", peakCh, 2400+peakCh, peakVal, win), max(1, w-5))))
	rows := clampInt(h-len(lines)-2, 2, 8)
	bars := renderSpectrumBars(vals, max(8, w), rows, cur, v.ASCII, pal)
	lines = append(lines, bars...)
	hint := "a/d cur  Ent sel  m wfall  p pre"
	if !v.Scanning {
		hint = "a/d cur  Ent sel  Space sweep"
	}
	lines = append(lines,
		lbl.Render("Curs ")+txt.Render(v.Marquee.FitLine(fmt.Sprintf("ch%d %d MHz %d%% %s", selCh, 2400+selCh, curVal, v.ScanZoomLabel()), max(1, w-5))),
		mut.Render(v.Marquee.FitLine(hint, w)),
	)
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v G24View) renderMouse(w, h int, pal theme.Palette, focused bool) []string {
	txt := styleText(pal)
	mut := styleMuted(pal)
	warn := styleWarningBold(pal)
	ok := styleSuccess(pal)
	errSt := styleDanger(pal)

	if v.MouseConfirm {
		return RenderConfirm(ConfirmOpts{
			Title:   "MouseJack Replay",
			Warning: "Inject HID frame at -18 dBm",
			Detail:  fmt.Sprintf("ch%d (%dM) · prefix %04X", v.Cfg.Channel, 2400+v.Cfg.Channel, v.SniffPrefix),
			Safety:  "Only test devices you own",
			Verb:    "Send",
			Focused: focused,
			ASCII:   v.ASCII,
		}, w, h, pal, v.Marquee)
	}

	const labelW = 7
	if v.MouseAuto {
		curCh := v.MouseAutoCurCh
		if curCh < 2 || curCh > 125 {
			curCh = clampInt(v.Cfg.Channel, 0, 125)
		}
		lines := []string{
			PaneHeaderMarquee(fmt.Sprintf("Auto Scan ch%d c%d", curCh, max(1, v.MouseAutoCycle)), v.badge(true, pal), w, pal, v.Marquee),
			PaneRow("Scan", fmt.Sprintf("ch%d (%dM) · %04X %s", curCh, 2400+curCh, v.MouseAutoPrefix, v.Cfg.Rate), labelW, w, pal),
			PaneRow("Found", fmt.Sprintf("%d addr · %d pkts", len(v.MouseHits), len(v.MousePkts)), labelW, w, pal),
		}
		if v.MouseErr != "" {
			lines = append(lines, " "+errSt.Render(Truncate(v.MouseErr, max(4, w-1))))
		}
		if len(v.MousePkts) == 0 {
			lines = append(lines,
				" "+mut.Render("Sweeping ch2-83 HID band…"),
				SelectableRow(SelectionMarker(true, v.ASCII)+"[Esc] Stop auto scan", true, focused, w, pal),
			)
		} else {
			idx := clampInt(v.MouseSel, 0, len(v.MousePkts)-1)
			avail := max(1, h-len(lines))
			start, end := ScrollWindow(len(v.MousePkts), idx, avail)
			for i := start; i < end; i++ {
				pp := v.MousePkts[i]
				row := fmt.Sprintf("%sch%d %s", SelectionMarker(i == idx, v.ASCII), pp.Channel, decodeHID(pp.Payload))
				lines = append(lines, SelectableRow(row, i == idx, focused, w, pal))
			}
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.MouseFind {
		lines := []string{
			PaneHeaderMarquee(fmt.Sprintf("MouseJack ch%d %04X", v.Cfg.Channel, v.SniffPrefix), v.badge(true, pal), w, pal, v.Marquee),
			" " + warn.Render(fmt.Sprintf("Finding addresses… %04X", v.MouseScanAddr)),
			PaneRow("Channel", fmt.Sprintf("ch%d (%d MHz)", v.Cfg.Channel, 2400+v.Cfg.Channel), labelW, w, pal),
			PaneRow("Hits", fmt.Sprintf("%d prefixes", len(v.MouseHits)), labelW, w, pal),
			SelectableRow(SelectionMarker(true, v.ASCII)+"[Esc] Stop sweep", true, focused, w, pal),
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.MouseShowHits && len(v.MouseHits) > 0 {
		lines := []string{PaneHeaderMarquee(DrillTitle("Found Prefixes", v.ASCII), RenderInfoBadge(fmt.Sprintf("%d", len(v.MouseHits)), pal), w, pal, v.Marquee)}
		idx := clampInt(v.MouseHitSel, 0, len(v.MouseHits)-1)
		avail := max(1, h-1)
		start, end := ScrollWindow(len(v.MouseHits), idx, avail)
		for i := start; i < end; i++ {
			hit := v.MouseHits[i]
			pref := fmt.Sprintf("%02X%02X", hit.Prefix[0], hit.Prefix[1])
			hitCh := v.Cfg.Channel
			if hit.Channel > 0 {
				hitCh = hit.Channel
			}
			detail := fmt.Sprintf("ch%d · %s", hitCh, decodeHID(hit.Payload))
			lines = append(lines, MenuRow(pref, detail, i == idx, focused, v.ASCII, mut, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.MouseCapturing || v.MouseShowPkts {
		title := DrillTitle(fmt.Sprintf("HID Capture ch%d %04X", v.Cfg.Channel, v.SniffPrefix), v.ASCII)
		if v.MouseCapturing {
			title = fmt.Sprintf("HID Capture ch%d %04X", v.Cfg.Channel, v.SniffPrefix)
		}
		lines := []string{PaneHeaderMarquee(title, v.badge(v.MouseCapturing, pal), w, pal, v.Marquee)}
		if v.MouseErr != "" {
			lines = append(lines, " "+errSt.Render(Truncate(v.MouseErr, max(4, w-1))))
		} else if v.MouseMsg != "" {
			lines = append(lines, " "+ok.Render(Truncate(v.MouseMsg, max(4, w-1))))
		}
		if len(v.MousePkts) == 0 {
			lines = append(lines,
				" "+warn.Render("Listening for HID frames…"),
				PaneRow("Prefix", fmt.Sprintf("%04X · %s", v.SniffPrefix, v.Cfg.Rate), labelW, w, pal),
				SelectableRow(SelectionMarker(true, v.ASCII)+"[Esc] Stop capture", true, focused, w, pal),
			)
			return v.Marquee.SplitLinesPadded(lines, w, h)
		}
		idx := clampInt(v.MouseSel, 0, len(v.MousePkts)-1)
		avail := max(1, h-len(lines))
		start, end := ScrollWindow(len(v.MousePkts), idx, avail)
		for i := start; i < end; i++ {
			pp := v.MousePkts[i]
			row := fmt.Sprintf("%s%s %s", SelectionMarker(i == idx, v.ASCII), pp.Time.Format("15:04:05"), decodeHID(pp.Payload))
			lines = append(lines, SelectableRow(row, i == idx, focused, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	// Default idle form (matches SubGHz Read / Jam FormRow layout)
	lines := []string{PaneHeaderMarquee(fmt.Sprintf("MouseJack ch%d %04X", v.Cfg.Channel, v.SniffPrefix), v.badge(false, pal), w, pal, v.Marquee)}
	switch {
	case v.MouseErr != "":
		lines = append(lines, " "+errSt.Render(Truncate(v.MouseErr, max(4, w-1))))
	case v.MouseMsg != "":
		lines = append(lines, " "+ok.Render(Truncate(v.MouseMsg, max(4, w-1))))
	case v.ProbeErr != "":
		lines = append(lines, " "+errSt.Render(Truncate(v.ProbeErr, max(4, w-1))))
	}

	rows := []struct {
		lbl string
		val string
		sty lipgloss.Style
	}{
		{"Auto", "Auto scan [Ent]", ok},
		{"Find", "Find prefixes [Ent]", styleAccent(pal)},
		{"Capture", "Sniff HID [Ent]", styleAccent(pal)},
		{"Channel", fmt.Sprintf("ch%d (%dM) [Ent]", v.Cfg.Channel, 2400+v.Cfg.Channel), txt},
		{"Prefix", fmt.Sprintf("%04X [Ent]", v.SniffPrefix), txt},
		{"Rate", v.Cfg.Rate.String(), txt},
	}
	if len(v.MousePkts) > 0 {
		rows = append(rows, struct {
			lbl string
			val string
			sty lipgloss.Style
		}{"Replay", fmt.Sprintf("%d pkts [Ent]", len(v.MousePkts)), ok})
	} else if len(v.MouseHits) > 0 {
		rows = append(rows, struct {
			lbl string
			val string
			sty lipgloss.Style
		}{"Found", fmt.Sprintf("%d prefixes [Ent]", len(v.MouseHits)), ok})
	}

	avail := max(1, h-len(lines))
	cur := clampInt(v.MouseCursor, 0, len(rows)-1)
	start, end := ScrollWindow(len(rows), cur, avail)
	for i := start; i < end; i++ {
		r := rows[i]
		lines = append(lines, FormRow(r.lbl, r.val, labelW, i == cur, focused, v.ASCII, r.sty, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

type g24JamRowKind int

const (
	g24JamRowMode g24JamRowKind = iota
	g24JamRowRange
	g24JamRowFreq
	g24JamRowChans
	g24JamRowStart
	g24JamRowEnd
	g24JamRowStep
	g24JamRowHop
	g24JamRowOrder
	g24JamRowCal
	g24JamRowRate
	g24JamRowPower
	g24JamRowAction
)

func (v G24View) jamRowKinds() []g24JamRowKind {
	rows := []g24JamRowKind{g24JamRowMode, g24JamRowRange}
	switch v.JamMode {
	case subghz.JamCarrier:
		rows = append(rows, g24JamRowFreq)
	case subghz.JamList:
		rows = append(rows, g24JamRowChans, g24JamRowHop, g24JamRowOrder, g24JamRowCal)
	default:
		rows = append(rows, g24JamRowStart, g24JamRowEnd, g24JamRowStep, g24JamRowHop, g24JamRowOrder)
		if v.JamMode == subghz.JamSweep {
			rows = append(rows, g24JamRowCal)
		} else {
			rows = append(rows, g24JamRowRate)
		}
	}
	return append(rows, g24JamRowPower, g24JamRowAction)
}

func (v G24View) presetMenuActions(p subghz.NRF24JamPreset) []struct {
	id   string
	lbl  string
	desc string
} {
	if p.BuiltIn {
		return []struct {
			id   string
			lbl  string
			desc string
		}{
			{"load", "Load", "apply preset [Ent]"},
			{"copy", "Copy", "save copy as... [Ent]"},
		}
	}
	return []struct {
		id   string
		lbl  string
		desc string
	}{
		{"load", "Load", "apply preset [Ent]"},
		{"update", "Update", "overwrite w/ cur [Ent]"},
		{"rename", "Rename", "rename preset [Ent]"},
		{"copy", "Copy", "save copy as... [Ent]"},
		{"delete", "Delete", "remove preset [Ent]"},
	}
}

func (v G24View) renderJam(w, h int, pal theme.Palette, focused bool) []string {
	txt := styleText(pal)
	mut := styleMuted(pal)
	warn := styleWarningBold(pal)
	ok := styleSuccess(pal)
	errSt := styleDanger(pal)

	preset := v.JamPresetDef()
	start, end := v.JamRange()
	step := v.EffectiveJamStep()
	modeName := subghz.JamModeName(v.JamMode)
	pwr := v.JamPower()
	hopUS := v.JamHopUS()
	hopStr := subghz.FormatHopUS(hopUS)
	hopShort := hopStr
	if hopUS == 0 {
		hopShort = "0 ms"
	}
	listMode := v.JamMode == subghz.JamList
	listChans := v.EffectiveJamList()
	seqCount := max(1, len(v.JamSequence()))

	rangeDesc := fmt.Sprintf("ch%d-%d/%d (%d ch)", start, end, step, seqCount)
	if v.JamMode == subghz.JamCarrier || (start == end && !listMode) {
		rangeDesc = fmt.Sprintf("ch%d (%d MHz)", start, 2400+start)
	} else if listMode {
		rangeDesc = fmt.Sprintf("%d-ch list (%d-%dM)", len(listChans), 2400+start, 2400+end)
	}

	if v.JamPresetDeleteIdx >= 0 {
		target := v.JamPresetStore.ByIndex(v.JamPresetDeleteIdx)
		return RenderConfirm(ConfirmOpts{
			Title:   DrillTitle("Delete Preset", v.ASCII),
			Warning: "Delete saved preset " + target.Name,
			Verb:    "Delete",
			Focused: focused,
			ASCII:   v.ASCII,
		}, w, h, pal, v.Marquee)
	}

	if v.JamShowPresetMenu {
		target := v.JamPresetStore.ByIndex(v.JamPresetMenuIdx)
		tag := "built-in"
		if !target.BuiltIn {
			tag = "saved"
		}
		lines := []string{PaneHeaderMarquee(DrillTitle(target.Name, v.ASCII), RenderInfoBadge(tag, pal), w, pal, v.Marquee)}
		actions := v.presetMenuActions(target)
		cur := clampInt(v.JamPresetMenuCur, 0, len(actions)-1)
		avail := max(1, h-1)
		winStart, winEnd := ScrollWindow(len(actions), cur, avail)
		for i := winStart; i < winEnd; i++ {
			a := actions[i]
			sty := mut
			if a.id == "delete" {
				sty = errSt
			} else if a.id == "load" {
				sty = ok
			}
			lines = append(lines, MenuRow(a.lbl, a.desc, i == cur, focused, v.ASCII, sty, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.JamShowPresets {
		all := v.AllJamPresets()
		lines := []string{PaneHeaderMarquee(DrillTitle("Jam Presets", v.ASCII), RenderInfoBadge(fmt.Sprintf("%d", len(all)), pal), w, pal, v.Marquee)}
		total := 1 + len(all)
		cur := clampInt(v.JamPresetsCursor, 0, total-1)
		avail := max(1, h-1)
		winStart, winEnd := ScrollWindow(total, cur, avail)
		for i := winStart; i < winEnd; i++ {
			if i == 0 {
				lines = append(lines, MenuRow("+ Save new", "from current jam [Ent]", cur == 0, focused, v.ASCII, ok, w, pal))
				continue
			}
			idx := i - 1
			p := all[idx]
			lbl := p.Name
			desc := p.Note
			sty := mut
			if !p.BuiltIn {
				lbl = "* " + p.Name
				sty = styleAccent(pal)
				if desc == "" {
					if p.Mode == subghz.JamList && len(p.List) > 0 {
						desc = fmt.Sprintf("%s %dch", subghz.JamModeName(p.Mode), len(p.List))
					} else if p.Mode == subghz.JamCarrier {
						desc = fmt.Sprintf("CW ch%d", clampInt(p.SpotCh, 0, 125))
					} else {
						desc = fmt.Sprintf("ch%d-%d/%d", p.StartCh, p.EndCh, max(1, p.Step))
					}
				}
			}
			if idx == v.JamPreset {
				sty = ok
			}
			lines = append(lines, MenuRow(lbl, desc, i == cur, focused, v.ASCII, sty, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.JamShowList {
		lines := []string{PaneHeaderMarquee(DrillTitle("Jam Channels", v.ASCII), RenderInfoBadge(fmt.Sprintf("%d ch", len(listChans)), pal), w, pal, v.Marquee)}
		total := 2 + len(listChans)
		cur := clampInt(v.JamListCursor, 0, total-1)
		avail := max(1, h-1)
		winStart, winEnd := ScrollWindow(total, cur, avail)
		for i := winStart; i < winEnd; i++ {
			switch i {
			case 0:
				lines = append(lines, MenuRow("+ Set list", "e.g. 1-121/5,8 [Ent]", i == cur, focused, v.ASCII, mut, w, pal))
			case 1:
				lines = append(lines, MenuRow("+ Add ch", "append ch/MHz [Ent]", i == cur, focused, v.ASCII, mut, w, pal))
			default:
				idx := i - 2
				ch := clampInt(listChans[idx], 0, 125)
				lines = append(lines, FormRow(fmt.Sprintf("#%d", idx+1), fmt.Sprintf("ch%d (%d MHz)", ch, 2400+ch), 5, i == cur, focused, v.ASCII, txt, w, pal))
			}
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.JamConfirm {
		detail := fmt.Sprintf("%s · %s · hop %s", modeName, pwr.String(), hopShort)
		if v.JamMode != subghz.JamCarrier && seqCount > 1 {
			detail = fmt.Sprintf("%s · %s · %s", modeName, hopShort, subghz.JamOrderName(v.JamOrder))
		}
		return RenderConfirm(ConfirmOpts{
			Title:   "Start 2.4GHz Jam",
			Warning: "Transmit RF interference on " + rangeDesc,
			Detail:  detail,
			Safety:  "Antenna attached · Authorized testing only",
			Verb:    "Jam",
			Focused: focused,
			ASCII:   v.ASCII,
		}, w, h, pal, v.Marquee)
	}

	lines := []string{PaneHeaderMarquee("2.4G Jam", v.badge(v.JamActive, pal), w, pal, v.Marquee)}
	const labelW = 7
	if v.JamActive {
		elapsed := int(time.Since(v.JamStart).Seconds())
		curCh := v.JamCurCh
		if curCh < start || curCh > end {
			curCh = start
		}
		txStat := fmt.Sprintf("%d frames", v.JamSent)
		if v.JamMode != subghz.JamCarrier {
			txStat = fmt.Sprintf("%d hops", v.JamSent)
			if elapsed > 0 {
				rate := v.JamSent / elapsed
				passLen := max(1, v.JamPassLen)
				txStat = fmt.Sprintf("%d %d/s %dp/s", v.JamSent, rate, rate/passLen)
			}
		} else {
			txStat = "CW carrier on"
		}
		note := preset.Name
		if listMode {
			note = fmt.Sprintf("%d ch", len(listChans))
		} else if step > 1 {
			note = fmt.Sprintf("step %d", step)
		}
		lines = append(lines,
			warn.Render(fmt.Sprintf(" Jamming %s (%ds)", modeName, elapsed)),
			PaneRow("Freq", fmt.Sprintf("ch%d %d MHz (%s)", curCh, 2400+curCh, note), labelW, w, pal),
			PaneRowStyled("Config", warn.Render(fmt.Sprintf("%s · %s · %s", pwr.String(), hopShort, subghz.JamOrderName(v.JamOrder))), labelW, w, pal),
			PaneRow("TX", txStat, labelW, w, pal),
			SelectableRow(SelectionMarker(true, v.ASCII)+"[Esc] Stop jammer", true, focused, w, pal),
		)
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.JamErr != "" {
		lines = append(lines, " "+errSt.Render(Truncate(v.JamErr, max(4, w-1))))
	} else if v.ProbeErr != "" {
		lines = append(lines, " "+errSt.Render(Truncate(v.ProbeErr, max(4, w-1))))
	}

	pwrSty := ok
	if pwr >= subghz.NRFPowerHigh {
		pwrSty = warn
	}
	calStr := fmt.Sprintf("auto (ch%d) [Ent]", v.EffectiveJamCalCh())
	if v.JamCalCh >= 0 {
		calStr = fmt.Sprintf("ch%d (%dM) [Ent]", v.JamCalCh, 2400+v.JamCalCh)
	}
	rateStr := v.Cfg.Rate.String()
	if v.JamMode == subghz.JamWide {
		rateStr = "2M (wide)"
	}

	type jamRow struct {
		lbl string
		val string
		sty lipgloss.Style
	}
	kinds := v.jamRowKinds()
	rows := make([]jamRow, 0, len(kinds))
	for _, kind := range kinds {
		switch kind {
		case g24JamRowMode:
			rows = append(rows, jamRow{"Mode", modeName, txt})
		case g24JamRowRange:
			pLabel := preset.Name
			if !preset.BuiltIn {
				pLabel = "* " + preset.Name
			}
			rows = append(rows, jamRow{"Preset", pLabel + " [Ent]", txt})
		case g24JamRowFreq:
			rows = append(rows, jamRow{"Freq", fmt.Sprintf("ch%d %dM [Ent]", v.EffectiveJamCh(), 2400+v.EffectiveJamCh()), txt})
		case g24JamRowChans:
			rows = append(rows, jamRow{"Chans", subghz.FormatChannelListSummary(listChans) + " [Ent]", styleAccent(pal)})
		case g24JamRowStart:
			rows = append(rows, jamRow{"Start", fmt.Sprintf("ch%d %dM [Ent]", start, 2400+start), txt})
		case g24JamRowEnd:
			rows = append(rows, jamRow{"End", fmt.Sprintf("ch%d %dM [Ent]", end, 2400+end), txt})
		case g24JamRowStep:
			rows = append(rows, jamRow{"Step", fmt.Sprintf("%d ch (%dM) [Ent]", step, step), txt})
		case g24JamRowHop:
			rows = append(rows, jamRow{"Hop", hopStr + " [Ent]", txt})
		case g24JamRowOrder:
			rows = append(rows, jamRow{"Order", subghz.JamOrderName(v.JamOrder), txt})
		case g24JamRowCal:
			rows = append(rows, jamRow{"Cal", calStr, txt})
		case g24JamRowRate:
			rows = append(rows, jamRow{"Rate", rateStr, txt})
		case g24JamRowPower:
			rows = append(rows, jamRow{"Power", pwr.String(), pwrSty})
		case g24JamRowAction:
			rows = append(rows, jamRow{"Action", "Start jammer [Ent]", ok})
		}
	}

	avail := max(1, h-len(lines))
	cur := clampInt(v.JamCursor, 0, len(rows)-1)
	winStart, winEnd := ScrollWindow(len(rows), cur, avail)
	for i := winStart; i < winEnd; i++ {
		r := rows[i]
		lines = append(lines, FormRow(r.lbl, r.val, labelW, i == cur, focused, v.ASCII, r.sty, w, pal))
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
