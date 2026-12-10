package ui

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/sdr"
	"github.com/czhax/czhax/internal/theme"
)

// SDRTab selects the active horizontal subtab inside ViewSDR.
type SDRTab int

const (
	SDRTabRadio SDRTab = iota
	SDRTabSpec
	SDRTabISM
	SDRTabServer
	SDRTabDecode
)

type sdrRadioMode int

const (
	sdrRadioSetup sdrRadioMode = iota
	sdrRadioRunning
	sdrRadioPresets
	sdrRadioEditFreq
	sdrRadioSaveName
)

type sdrRadioField int

const (
	sdrFieldFreq sdrRadioField = iota
	sdrFieldStep
	sdrFieldMod
	sdrFieldBW
	sdrFieldGain
	sdrFieldSquelch
	sdrFieldPreset
	sdrFieldDevice
	sdrFieldStart
	sdrFieldSave
)

type sdrRunField int

const (
	sdrRunFreq sdrRunField = iota
	sdrRunStep
	sdrRunBW
	sdrRunGain
	sdrRunSquelch
	sdrRunRecord
	sdrRunStop
)

// sdrSpecView selects how a sweep is displayed (bargraph, ranked list, or waterfall).
type sdrSpecView int

const (
	sdrSpecViewChart sdrSpecView = iota
	sdrSpecViewList
	sdrSpecViewWaterfall
	sdrSpecViewCount
)

func (v sdrSpecView) String() string {
	switch v {
	case sdrSpecViewList:
		return "Top 50"
	case sdrSpecViewWaterfall:
		return "Waterfall"
	default:
		return "Bars"
	}
}

type sdrSpecField int

const (
	sdrSpecFStart sdrSpecField = iota
	sdrSpecFEnd
	sdrSpecFZoom
	sdrSpecFContrast
	sdrSpecFPreset
	sdrSpecFView
	sdrSpecFGain
	sdrSpecFAction
)

// SDRSpecMaxZoom caps the spectrum zoom (2^8 = 256x on the configured span).
const SDRSpecMaxZoom = 8

// sdrContrastNames maps the contrast level to its label. This is the autoscale
// stretch that lifts the strongest carriers to the top of the plot and pushes
// the noise floor down.
var sdrContrastNames = []string{"Off", "Low", "Med", "High", "Max"}

type sdrSpecEdit int

const (
	sdrSpecEditNone sdrSpecEdit = iota
	sdrSpecEditStart
	sdrSpecEditEnd
)

type sdrISMMode int

const (
	sdrISMSetup sdrISMMode = iota
	sdrISMList
	sdrISMDetail
)

type sdrISMField int

const (
	sdrISMBand sdrISMField = iota
	sdrISMGain
	sdrISMLog
	sdrISMStart
	sdrISMViewPkts
)

type sdrSrvField int

const (
	sdrSrvBind sdrSrvField = iota
	sdrSrvPort
	sdrSrvFreq
	sdrSrvRate
	sdrSrvGain
	sdrSrvAction
)

type sdrSrvEdit int

const (
	sdrSrvEditNone sdrSrvEdit = iota
	sdrSrvEditPort
	sdrSrvEditFreq
)

// SDRServerBinds lists the rtl_tcp listen addresses.
var SDRServerBinds = []string{"0.0.0.0", "127.0.0.1"}

// SDRView implements the Radio, Spec (FFT/sweep), 433, and Srv (rtl_tcp) tabs.
type SDRView struct {
	Tab           SDRTab
	WorkDir       string
	CaptureDir    string
	BookmarksPath string
	ASCII         bool

	Probe     sdr.ProbeStatus
	Probing   bool
	DeviceIdx int
	Note      string
	NoteIsErr bool
	Marquee   Marquee

	// Radio tuner state
	RadioMode      sdrRadioMode
	RadioFreqHz    int64
	RadioStepIdx   int
	RadioMod       sdr.DemodMode
	RadioBwHz      int
	RadioGainIdx   int
	RadioSquelch   int
	PresetIdx      int
	Presets        []sdr.Preset
	Bookmarks      []sdr.Preset
	RadioCursor    int
	RunCursor      int
	PresetCursor   int
	BookmarkDelete bool
	Input          string
	Edit           TextEdit
	InputErr       string

	RadioActive  bool
	RadioSeq     int
	RadioCancel  context.CancelFunc
	RadioCtrl    *sdr.RadioController
	RadioUpdate  chan sdr.RadioUpdate
	RadioLevel   float64
	RadioDBFS    float64
	RadioRecPath string
	RadioStarted time.Time
	RadioElapsed time.Duration
	RadioErr     string

	// Spectrum / custom sweep state
	SpecStartHz  int64
	SpecEndHz    int64
	SpecZoom     int
	SpecContrast int
	// SpecPendingFocusHz keeps the zoom anchor across a re-capture.
	SpecPendingFocusHz int64
	// SpecCursorHz is the chart cursor frequency. Keeping it in the model (not
	// as an index into a frame) is what makes the selector move on every key
	// press instead of only when a new sweep frame arrives.
	SpecCursorHz  int64
	SpecPresetIdx int
	SpecView      sdrSpecView
	SpecCursor    int
	SpecEdit      sdrSpecEdit
	SpecActive    bool
	SpecSeq       int
	SpecCancel    context.CancelFunc
	SpecFrameCh   chan sdr.SpectrumFrame
	SpecFrame     sdr.SpectrumFrame
	SpecHasFrame  bool
	SpecListCur   int
	SpecStarted   time.Time
	SpecElapsed   time.Duration
	SpecErr       string
	SpecLastWidth int
	SpecWaterfall [][]float64
	SpecFull      bool

	// Terminal pixel capabilities injected by AppModel for Sixel/TrueColor waterfall.
	Caps      TermCaps
	SixelRow1 int
	SixelCol1 int

	// 433 / ISM decoder state
	ISMMode         sdrISMMode
	ISMFreqIdx      int
	ISMGainIdx      int
	ISMLog          bool
	ISMCursor       int
	ISMPackets      []sdr.ISMPacket
	ISMPktCursor    int
	ISMDetailScroll int
	ISMActive       bool
	ISMSeq          int
	ISMCancel       context.CancelFunc
	ISMPktCh        chan sdr.ISMPacket
	ISMStarted      time.Time
	ISMElapsed      time.Duration
	ISMErr          string

	// rtl_tcp server state
	SrvBindIdx  int
	SrvPort     int
	SrvFreqHz   int64
	SrvRateIdx  int
	SrvGainIdx  int
	SrvCursor   int
	SrvEdit     sdrSrvEdit
	SrvActive   bool
	SrvSeq      int
	SrvCancel   context.CancelFunc
	SrvLines    []string
	SrvLineCh   chan string
	SrvStarted  time.Time
	SrvElapsed  time.Duration
	SrvErr      string
	SrvClients  int
	SrvLastLine string

	// Decoder tab state (ADS-B / AIS / APRS)
	DecMode     sdr.DecodeMode
	DecGainIdx  int
	DecCursor   int
	DecActive   bool
	DecSeq      int
	DecCancel   context.CancelFunc
	DecCh       chan sdr.DecodeEvent
	DecEvents   []sdr.DecodeEvent
	DecCursorEv int
	DecDetail   bool
	DecMap      bool
	DecMenu     bool
	DecErr      string
	DecStatus   string
	DecStarted  time.Time
	DecElapsed  time.Duration
	DecCount    int
}

func NewSDRView(workDir, captureDir, bookmarksPath string) SDRView {
	if bookmarksPath == "" {
		bookmarksPath = sdr.DefaultBookmarksPath()
	}
	bms, _ := sdr.LoadBookmarks(bookmarksPath)
	v := SDRView{
		WorkDir:       workDir,
		CaptureDir:    captureDir,
		BookmarksPath: bookmarksPath,
		RadioFreqHz:   98_500_000,
		RadioStepIdx:  4, // 100 kHz
		RadioMod:      sdr.ModeWBFM,
		RadioBwHz:     sdr.DefaultBandwidth(sdr.ModeWBFM),
		RadioGainIdx:  0, // Auto
		SpecStartHz:   87_500_000,
		SpecEndHz:     108_000_000,
		SpecLastWidth: 34,
		Bookmarks:     bms,
		ISMLog:        true,
		SrvPort:       1234,
		SrvFreqHz:     100_000_000,
		SrvRateIdx:    1, // 2.048M
		SrvGainIdx:    0, // Auto
		DecGainIdx:    0, // Auto
	}
	v.rebuildPresets()
	return v
}

func (v *SDRView) rebuildPresets() {
	out := make([]sdr.Preset, 0, len(v.Bookmarks)+len(sdr.DefaultPresets))
	out = append(out, v.Bookmarks...)
	out = append(out, sdr.DefaultPresets...)
	v.Presets = out
	v.PresetIdx = clampIndex(v.PresetIdx, len(v.Presets))
}

func (v SDRView) EffectiveDevice() int {
	if len(v.Probe.Devices) == 0 {
		return 0
	}
	idx := clampIndex(v.DeviceIdx, len(v.Probe.Devices))
	return v.Probe.Devices[idx].Index
}

func (v SDRView) CurrentStepHz() int64 {
	return sdr.FreqSteps[clampIndex(v.RadioStepIdx, len(sdr.FreqSteps))]
}

func (v SDRView) CurrentGainDB() int {
	return sdr.GainOptions[clampIndex(v.RadioGainIdx, len(sdr.GainOptions))]
}

func (v SDRView) CurrentISMFreqHz() int64 {
	return sdr.ISMFreqs[clampIndex(v.ISMFreqIdx, len(sdr.ISMFreqs))]
}

func (v SDRView) CurrentISMGainDB() int {
	return sdr.GainOptions[clampIndex(v.ISMGainIdx, len(sdr.GainOptions))]
}

// SpecPresetCount is "Custom" plus every band preset.
func (v SDRView) SpecPresetCount() int { return len(sdr.BandPresets) + 1 }

func (v SDRView) SpecPresetName() string {
	if v.SpecPresetIdx <= 0 {
		return "Custom"
	}
	idx := clampIndex(v.SpecPresetIdx-1, len(sdr.BandPresets))
	return sdr.BandPresets[idx].Name
}

func (v SDRView) ExplicitPreset() bool { return v.SpecPresetIdx > 0 }

func (v SDRView) IsTextInput() bool {
	if v.Tab == SDRTabRadio {
		return v.RadioMode == sdrRadioEditFreq || v.RadioMode == sdrRadioSaveName
	}
	if v.Tab == SDRTabSpec {
		return v.SpecEdit != sdrSpecEditNone
	}
	if v.Tab == SDRTabServer {
		return v.SrvEdit != sdrSrvEditNone
	}
	return false
}

func (v SDRView) AnyActive() bool {
	return v.RadioActive || v.SpecActive || v.ISMActive || v.SrvActive || v.DecActive
}

func (v *SDRView) StopRadio() {
	if v.RadioCancel != nil {
		v.RadioCancel()
		v.RadioCancel = nil
	}
	if v.RadioCtrl != nil {
		v.RadioCtrl.StopRecording()
	}
}

func (v *SDRView) StopSpec() {
	if v.SpecCancel != nil {
		v.SpecCancel()
		v.SpecCancel = nil
	}
}

func (v *SDRView) StopISM() {
	if v.ISMCancel != nil {
		v.ISMCancel()
		v.ISMCancel = nil
	}
}

func (v *SDRView) StopServer() {
	if v.SrvCancel != nil {
		v.SrvCancel()
		v.SrvCancel = nil
	}
}

func (v *SDRView) StopDecode() {
	if v.DecCancel != nil {
		v.DecCancel()
		v.DecCancel = nil
	}
}

func (v *SDRView) StopAll() {
	v.StopRadio()
	v.StopSpec()
	v.StopISM()
	v.StopServer()
	v.StopDecode()
}

func (v *SDRView) SetProbeResult(st sdr.ProbeStatus) {
	v.Probe = st
	v.Probing = false
	if len(st.Devices) > 0 {
		v.DeviceIdx = clampIndex(v.DeviceIdx, len(st.Devices))
	} else {
		v.DeviceIdx = 0
	}
}

func (v *SDRView) HandleEsc() bool {
	if v.BookmarkDelete {
		v.BookmarkDelete = false
		return true
	}
	switch v.Tab {
	case SDRTabRadio:
		switch v.RadioMode {
		case sdrRadioEditFreq, sdrRadioSaveName:
			if v.RadioActive {
				v.RadioMode = sdrRadioRunning
			} else {
				v.RadioMode = sdrRadioSetup
			}
			v.Input = ""
			v.InputErr = ""
			return true
		case sdrRadioPresets:
			if v.RadioActive {
				v.RadioMode = sdrRadioRunning
			} else {
				v.RadioMode = sdrRadioSetup
			}
			return true
		case sdrRadioRunning:
			v.StopRadio()
			return true
		}
	case SDRTabSpec:
		if v.SpecEdit != sdrSpecEditNone {
			v.SpecEdit = sdrSpecEditNone
			v.Input = ""
			v.InputErr = ""
			return true
		}
		if v.SpecFull {
			v.SpecFull = false
			return true
		}
		if v.SpecActive {
			v.StopSpec()
			return true
		}
		if v.SpecHasFrame {
			// Leave the results view back to the sweep configuration.
			v.SpecHasFrame = false
			v.SpecFrame = sdr.SpectrumFrame{}
			v.SpecWaterfall = nil
			return true
		}
	case SDRTabISM:
		switch v.ISMMode {
		case sdrISMDetail:
			v.ISMMode = sdrISMList
			return true
		case sdrISMList:
			if v.ISMActive {
				v.StopISM()
				return true
			}
			v.ISMMode = sdrISMSetup
			return true
		}
	case SDRTabServer:
		if v.SrvEdit != sdrSrvEditNone {
			v.SrvEdit = sdrSrvEditNone
			v.Input = ""
			v.InputErr = ""
			return true
		}
		if v.SrvActive {
			v.StopServer()
			return true
		}
	case SDRTabDecode:
		if v.DecDetail {
			v.DecDetail = false
			return true
		}
		if v.DecActive {
			v.StopDecode()
			return true
		}
		if v.DecMenu {
			// Second Esc leaves the decoder for the tab bar.
			v.DecMenu = false
			return false
		}
		if v.DecMap && len(v.DecEvents) == 0 {
			// Empty map opened from the setup form: close it back to the menu.
			v.DecMap = false
			return true
		}
		if len(v.DecEvents) > 0 {
			// Return to the decoder menu so another mode can be picked
			// without leaving the SDR view. The last log is kept until the
			// next run starts.
			v.DecMenu = true
			return true
		}
	}
	return false
}

// --- Radio Tab state transitions ---

func (v SDRView) radioFields() []sdrRadioField {
	out := []sdrRadioField{
		sdrFieldFreq,
		sdrFieldStep,
		sdrFieldMod,
		sdrFieldBW,
		sdrFieldGain,
		sdrFieldSquelch,
		sdrFieldPreset,
	}
	if len(v.Probe.Devices) > 1 {
		out = append(out, sdrFieldDevice)
	}
	out = append(out, sdrFieldStart, sdrFieldSave)
	return out
}

func (v SDRView) runFields() []sdrRunField {
	return []sdrRunField{sdrRunFreq, sdrRunStep, sdrRunBW, sdrRunGain, sdrRunSquelch, sdrRunRecord, sdrRunStop}
}

func (v *SDRView) MoveRadioCursor(delta int) {
	if v.RadioMode == sdrRadioRunning {
		f := v.runFields()
		v.RunCursor = (v.RunCursor + delta + len(f)) % len(f)
		return
	}
	if v.RadioMode == sdrRadioPresets {
		if len(v.Presets) > 0 {
			v.PresetCursor = (v.PresetCursor + delta + len(v.Presets)) % len(v.Presets)
		}
		return
	}
	f := v.radioFields()
	v.RadioCursor = (v.RadioCursor + delta + len(f)) % len(f)
}

// AdjustRadio modifies the selected enum/numeric field and reports whether a live retune is needed.
func (v *SDRView) AdjustRadio(delta int) (retune bool) {
	if v.RadioMode == sdrRadioRunning {
		f := v.runFields()
		switch f[clampIndex(v.RunCursor, len(f))] {
		case sdrRunFreq:
			v.RadioFreqHz = sdr.ClampFreq(v.RadioFreqHz + int64(delta)*v.CurrentStepHz())
			return true
		case sdrRunStep:
			v.RadioStepIdx = (v.RadioStepIdx + delta + len(sdr.FreqSteps)) % len(sdr.FreqSteps)
		case sdrRunBW:
			v.setBandwidth(sdr.CycleBandwidth(v.RadioMod, v.RadioBwHz, delta))
			return true
		case sdrRunGain:
			v.RadioGainIdx = (v.RadioGainIdx + delta + len(sdr.GainOptions)) % len(sdr.GainOptions)
			return true
		case sdrRunSquelch:
			v.RadioSquelch = clampInt(v.RadioSquelch+delta*5, 0, 100)
			return true
		case sdrRunRecord:
			v.ToggleRecord()
		}
		return false
	}

	f := v.radioFields()
	switch f[clampIndex(v.RadioCursor, len(f))] {
	case sdrFieldFreq:
		v.RadioFreqHz = sdr.ClampFreq(v.RadioFreqHz + int64(delta)*v.CurrentStepHz())
	case sdrFieldStep:
		v.RadioStepIdx = (v.RadioStepIdx + delta + len(sdr.FreqSteps)) % len(sdr.FreqSteps)
	case sdrFieldMod:
		v.RadioMod = sdr.CycleDemodMode(v.RadioMod, delta)
		v.RadioBwHz = sdr.NormalizeBandwidth(v.RadioMod, v.RadioBwHz)
	case sdrFieldBW:
		v.setBandwidth(sdr.CycleBandwidth(v.RadioMod, v.RadioBwHz, delta))
	case sdrFieldGain:
		v.RadioGainIdx = (v.RadioGainIdx + delta + len(sdr.GainOptions)) % len(sdr.GainOptions)
	case sdrFieldSquelch:
		v.RadioSquelch = clampInt(v.RadioSquelch+delta*5, 0, 100)
	case sdrFieldPreset:
		if len(v.Presets) > 0 {
			v.PresetIdx = (v.PresetIdx + delta + len(v.Presets)) % len(v.Presets)
			v.applyPreset(v.Presets[v.PresetIdx])
		}
	case sdrFieldDevice:
		if len(v.Probe.Devices) > 0 {
			v.DeviceIdx = (v.DeviceIdx + delta + len(v.Probe.Devices)) % len(v.Probe.Devices)
		}
	}
	return false
}

// setBandwidth records a bandwidth and keeps it valid for the current mode.
func (v *SDRView) setBandwidth(hz int) {
	v.RadioBwHz = sdr.NormalizeBandwidth(v.RadioMod, hz)
}

func (v *SDRView) applyPreset(p sdr.Preset) {
	v.RadioFreqHz = sdr.ClampFreq(p.FreqHz)
	v.RadioMod = p.Mode
	if p.BandwidthHz > 0 {
		v.RadioBwHz = sdr.NormalizeBandwidth(p.Mode, p.BandwidthHz)
	} else {
		v.RadioBwHz = sdr.DefaultBandwidth(p.Mode)
	}
	if p.GainDB != 0 || p.User {
		for i, g := range sdr.GainOptions {
			if g == p.GainDB {
				v.RadioGainIdx = i
				break
			}
		}
	}
}

func (v *SDRView) BeginEditFreq() {
	v.Input = fmt.Sprintf("%.3f", float64(v.RadioFreqHz)/1e6)
	v.Edit.End(v.Input)
	v.InputErr = ""
	v.RadioMode = sdrRadioEditFreq
}

// ApplyFrequencyInput parses the current Input as a frequency in MHz.
func (v *SDRView) ApplyFrequencyInput() (hz int64, ok bool) {
	hz, err := sdr.ParseFreqMHz(v.Input)
	if err != nil {
		v.InputErr = err.Error()
		return 0, false
	}
	return hz, true
}

func (v *SDRView) CommitEditFreq() (ok bool, wasRunning bool) {
	hz, ok := v.ApplyFrequencyInput()
	if !ok {
		return false, false
	}
	v.RadioFreqHz = hz
	v.Input = ""
	v.InputErr = ""
	if v.RadioActive {
		v.RadioMode = sdrRadioRunning
		return true, true
	}
	v.RadioMode = sdrRadioSetup
	return true, false
}

func (v *SDRView) BeginSaveBookmark() {
	v.Input = strings.TrimSpace(sdr.FormatFreqShort(v.RadioFreqHz) + " " + v.RadioMod.String())
	v.Edit.End(v.Input)
	v.InputErr = ""
	v.RadioMode = sdrRadioSaveName
}

func (v *SDRView) CommitSaveBookmark() error {
	name := strings.TrimSpace(v.Input)
	if name == "" {
		v.InputErr = "enter a name"
		return fmt.Errorf("empty bookmark name")
	}
	bm := sdr.Preset{
		Name:        name,
		FreqHz:      v.RadioFreqHz,
		Mode:        v.RadioMod,
		BandwidthHz: v.RadioBwHz,
		GainDB:      v.CurrentGainDB(),
		User:        true,
	}
	v.Bookmarks = append([]sdr.Preset{bm}, v.Bookmarks...)
	v.rebuildPresets()
	v.PresetIdx = 0
	v.Input = ""
	v.InputErr = ""
	v.RadioMode = sdrRadioSetup
	if err := sdr.SaveBookmarks(v.BookmarksPath, v.Bookmarks); err != nil {
		v.Note = err.Error()
		v.NoteIsErr = true
		return err
	}
	v.Note = "Saved " + name
	v.NoteIsErr = false
	return nil
}

// PendingBookmark returns the selected user bookmark that a delete would
// remove.
func (v SDRView) PendingBookmark() (string, bool) {
	if v.RadioMode != sdrRadioPresets || len(v.Presets) == 0 {
		return "", false
	}
	idx := clampIndex(v.PresetCursor, len(v.Presets))
	if !v.Presets[idx].User || idx >= len(v.Bookmarks) {
		return "", false
	}
	return v.Bookmarks[idx].Name, true
}

func (v *SDRView) DeleteSelectedBookmark() bool {
	if v.RadioMode != sdrRadioPresets || len(v.Presets) == 0 {
		return false
	}
	idx := clampIndex(v.PresetCursor, len(v.Presets))
	if !v.Presets[idx].User || idx >= len(v.Bookmarks) {
		return false
	}
	name := v.Bookmarks[idx].Name
	v.Bookmarks = append(v.Bookmarks[:idx], v.Bookmarks[idx+1:]...)
	v.rebuildPresets()
	v.PresetCursor = clampIndex(idx, max(1, len(v.Presets)))
	_ = sdr.SaveBookmarks(v.BookmarksPath, v.Bookmarks)
	v.Note = "Deleted " + name
	v.NoteIsErr = false
	return true
}

func (v *SDRView) SelectPresetFromList() {
	if len(v.Presets) == 0 {
		v.RadioMode = sdrRadioSetup
		return
	}
	idx := clampIndex(v.PresetCursor, len(v.Presets))
	v.PresetIdx = idx
	v.applyPreset(v.Presets[idx])
	v.RadioMode = sdrRadioSetup
}

// StartRecordingNamed starts a WAV capture with a user-chosen file name.
func (v *SDRView) StartRecordingNamed(name string) (string, error) {
	if v.RadioCtrl == nil {
		return "", fmt.Errorf("radio not running")
	}
	if v.RadioCtrl.RecordingPath() != "" {
		return v.RadioCtrl.RecordingPath(), nil
	}
	path, err := v.RadioCtrl.StartRecordingNamed(v.CaptureDir, name)
	if err != nil {
		v.RadioErr = err.Error()
		return "", err
	}
	v.RadioRecPath = path
	return path, nil
}

func (v *SDRView) ToggleRecord() (string, error) {
	if v.RadioCtrl == nil {
		return "", fmt.Errorf("radio not running")
	}
	if v.RadioCtrl.RecordingPath() != "" {
		path := v.RadioCtrl.StopRecording()
		v.RadioRecPath = ""
		return path, nil
	}
	path, err := v.RadioCtrl.StartRecording(v.CaptureDir, v.RadioFreqHz, v.RadioMod)
	if err != nil {
		v.RadioErr = err.Error()
		return "", err
	}
	v.RadioRecPath = path
	return path, nil
}

func (v *SDRView) StartRadio() (context.Context, int, sdr.RadioConfig, *sdr.RadioController, chan sdr.RadioUpdate) {
	v.StopAll()
	ctx, cancel := context.WithCancel(context.Background())
	v.RadioSeq++
	v.RadioActive = true
	v.RadioCancel = cancel
	cfg := sdr.RadioConfig{
		DeviceIndex: v.EffectiveDevice(),
		FreqHz:      v.RadioFreqHz,
		Mode:        v.RadioMod,
		BandwidthHz: v.RadioBwHz,
		GainDB:      v.CurrentGainDB(),
		Squelch:     v.RadioSquelch,
		CaptureDir:  v.CaptureDir,
	}
	_, _, rate := sdr.BuildRTLFMArgs(cfg)
	ctrl := sdr.NewRadioController(rate)
	v.RadioCtrl = ctrl
	v.RadioUpdate = make(chan sdr.RadioUpdate, 16)
	v.RadioLevel = 0
	v.RadioDBFS = -60
	v.RadioRecPath = ""
	v.RadioErr = ""
	v.RadioStarted = time.Now()
	v.RadioElapsed = 0
	v.RadioMode = sdrRadioRunning
	return ctx, v.RadioSeq, cfg, ctrl, v.RadioUpdate
}

func (v *SDRView) ApplyRadioUpdate(seq int, u sdr.RadioUpdate) {
	if seq != v.RadioSeq {
		return
	}
	v.RadioLevel = u.Level
	v.RadioDBFS = u.DBFS
	v.RadioRecPath = u.RecPath
}

func (v *SDRView) FinishRadio(seq int, err error) {
	if seq != v.RadioSeq {
		return
	}
	v.RadioActive = false
	v.RadioCancel = nil
	if v.RadioCtrl != nil {
		v.RadioCtrl.StopRecording()
		v.RadioCtrl = nil
	}
	v.RadioRecPath = ""
	v.RadioMode = sdrRadioSetup
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "canceled") {
		v.RadioErr = err.Error()
	}
}

// --- Spec Tab state transitions ---

func (v SDRView) specFields() []sdrSpecField {
	return []sdrSpecField{
		sdrSpecFStart, sdrSpecFEnd, sdrSpecFZoom, sdrSpecFContrast,
		sdrSpecFPreset, sdrSpecFView, sdrSpecFGain, sdrSpecFAction,
	}
}

// SpecSpanHz is the span the user configured (before zoom).
func (v SDRView) SpecSpanHz() int64 {
	if v.SpecEndHz <= v.SpecStartHz {
		return 0
	}
	return v.SpecEndHz - v.SpecStartHz
}

// ZoomedSpanHz is the span actually captured and displayed at the current zoom.
func (v SDRView) ZoomedSpanHz() int64 {
	return sdr.ZoomSpan(v.SpecSpanHz(), v.SpecZoom)
}

// SpecZoomLabel renders the zoom factor ("1x" at full span).
func (v SDRView) SpecZoomLabel() string {
	return fmt.Sprintf("%dx", 1<<uint(clampInt(v.SpecZoom, 0, SDRSpecMaxZoom)))
}

// specFocusHz is the frequency the view is centered on when zooming.
func (v SDRView) specFocusHz() int64 {
	if v.SpecPendingFocusHz > 0 {
		return v.SpecPendingFocusHz
	}
	if v.SpecView == sdrSpecViewList && len(v.SpecFrame.TopSignals) > 0 {
		return v.SpecFrame.TopSignals[clampIndex(v.SpecListCur, len(v.SpecFrame.TopSignals))].FreqHz
	}
	if v.SpecCursorHz > 0 {
		return v.SpecCursorHz
	}
	return (v.SpecStartHz + v.SpecEndHz) / 2
}

// EffectiveSweepRange returns the start/end that the sweep actually covers,
// narrowed around the cursor for the current zoom and kept inside the
// user-configured range.
func (v SDRView) EffectiveSweepRange() (int64, int64) {
	span := v.SpecSpanHz()
	if span <= 0 {
		return v.SpecStartHz, v.SpecEndHz
	}
	eff := sdr.ZoomSpan(span, v.SpecZoom)
	if eff >= span {
		return v.SpecStartHz, v.SpecEndHz
	}
	lo := v.specFocusHz() - eff/2
	if lo < v.SpecStartHz {
		lo = v.SpecStartHz
	}
	if lo+eff > v.SpecEndHz {
		lo = v.SpecEndHz - eff
	}
	return lo, lo + eff
}

// EffectiveSpanLabel is a compact "start-end" label for headers.
func (v SDRView) EffectiveSpanLabel() string {
	lo, hi := v.EffectiveSweepRange()
	return sdr.FormatFreqShort(lo) + "-" + sdr.FormatFreqShort(hi)
}

// SetZoom applies a zoom delta and reports whether the sweep must restart.
func (v *SDRView) SetZoom(delta int) (restart bool) {
	next := clampInt(v.SpecZoom+delta, 0, SDRSpecMaxZoom)
	if next == v.SpecZoom {
		return false
	}
	// Keep zooming around whatever the cursor points at, even after the
	// current frame is dropped for the re-capture.
	v.SpecPendingFocusHz = v.specFocusHz()
	v.SpecZoom = next
	if v.SpecActive {
		return true
	}
	if v.SpecHasFrame {
		v.SpecHasFrame = false
		v.SpecFrame = sdr.SpectrumFrame{}
		return true
	}
	return false
}

func (v *SDRView) CycleContrast(delta int) {
	n := len(sdrContrastNames)
	v.SpecContrast = (v.SpecContrast + delta + n) % n
}

func (v SDRView) ContrastName() string {
	return sdrContrastNames[clampIndex(v.SpecContrast, len(sdrContrastNames))]
}

func (v *SDRView) MoveSpecCursor(delta int) {
	if v.SpecActive {
		return
	}
	f := v.specFields()
	v.SpecCursor = (v.SpecCursor + delta + len(f)) % len(f)
}

// AdjustSpec modifies the highlighted sweep setting and reports whether the
// running sweep must restart to apply it.
func (v *SDRView) AdjustSpec(delta int) (restart bool) {
	if v.SpecActive {
		return false
	}
	f := v.specFields()
	switch f[clampIndex(v.SpecCursor, len(f))] {
	case sdrSpecFStart, sdrSpecFEnd:
		v.nudgeSweepEdge(f[clampIndex(v.SpecCursor, len(f))], delta)
	case sdrSpecFZoom:
		return v.SetZoom(delta)
	case sdrSpecFContrast:
		v.CycleContrast(delta)
	case sdrSpecFPreset:
		v.cycleSpecPreset(delta)
	case sdrSpecFView:
		v.SpecView = sdrSpecView((int(v.SpecView) + delta + int(sdrSpecViewCount)) % int(sdrSpecViewCount))
	case sdrSpecFGain:
		v.RadioGainIdx = (v.RadioGainIdx + delta + len(sdr.GainOptions)) % len(sdr.GainOptions)
	}
	return false
}

func (v *SDRView) nudgeSweepEdge(edge sdrSpecField, delta int) {
	step := int64(1_000_000)
	if v.CurrentStepHz() < 1_000_000 {
		step = v.CurrentStepHz()
	}
	if edge == sdrSpecFStart {
		v.SpecStartHz = sdr.ClampFreq(v.SpecStartHz + int64(delta)*step)
		if v.SpecStartHz >= v.SpecEndHz {
			v.SpecEndHz = sdr.ClampFreq(v.SpecStartHz + step)
		}
	} else {
		v.SpecEndHz = sdr.ClampFreq(v.SpecEndHz + int64(delta)*step)
		if v.SpecEndHz <= v.SpecStartHz {
			v.SpecStartHz = sdr.ClampFreq(v.SpecEndHz - step)
		}
	}
	v.markCustomSweep()
}

// markCustomSweep clears the band preset when the user hand-edits an edge.
func (v *SDRView) markCustomSweep() {
	if !v.sweepMatchesPreset() {
		v.SpecPresetIdx = 0
	}
}

func (v *SDRView) sweepMatchesPreset() bool {
	if v.SpecPresetIdx <= 0 {
		return false
	}
	b := sdr.BandPresets[clampIndex(v.SpecPresetIdx-1, len(sdr.BandPresets))]
	return v.SpecStartHz == int64(b.StartMHz*1e6) && v.SpecEndHz == int64(b.EndMHz*1e6)
}

func (v *SDRView) cycleSpecPreset(delta int) {
	n := v.SpecPresetCount()
	v.SpecPresetIdx = (v.SpecPresetIdx + delta + n) % n
	if v.SpecPresetIdx == 0 {
		return
	}
	b := sdr.BandPresets[clampIndex(v.SpecPresetIdx-1, len(sdr.BandPresets))]
	v.SpecStartHz = sdr.ClampFreq(int64(b.StartMHz * 1e6))
	v.SpecEndHz = sdr.ClampFreq(int64(b.EndMHz * 1e6))
}

func (v *SDRView) BeginEditSweep(which sdrSpecEdit) {
	v.SpecEdit = which
	v.InputErr = ""
	hz := v.SpecStartHz
	if which == sdrSpecEditEnd {
		hz = v.SpecEndHz
	}
	v.Input = fmt.Sprintf("%.3f", float64(hz)/1e6)
	v.Edit.End(v.Input)
}

func (v *SDRView) CommitEditSweep() bool {
	hz, ok := v.ApplyFrequencyInput()
	if !ok {
		return false
	}
	if v.SpecEdit == sdrSpecEditStart {
		if hz >= v.SpecEndHz {
			v.InputErr = "start must be below end"
			return false
		}
		v.SpecStartHz = hz
	} else {
		if hz <= v.SpecStartHz {
			v.InputErr = "end must be above start"
			return false
		}
		v.SpecEndHz = hz
	}
	v.markCustomSweep()
	v.SpecEdit = sdrSpecEditNone
	v.Input = ""
	v.InputErr = ""
	return true
}

// ToggleSpecView switches between bargraph and ranked signal list while running.
func (v *SDRView) ToggleSpecView() {
	v.SpecView = sdrSpecView((int(v.SpecView) + 1) % int(sdrSpecViewCount))
}

// ToggleSpecFullscreen toggles full-screen mode for the spectrum/waterfall view.
func (v *SDRView) ToggleSpecFullscreen() bool {
	if !v.SpecActive && !v.SpecHasFrame {
		v.SpecFull = false
		return false
	}
	v.SpecFull = !v.SpecFull
	return v.SpecFull
}

// pushWaterfallRow prepends a copy of bins (capped to 320 bins) into the waterfall
// history ring so newest sweep data appears at the top and scrolls downward.
func (v *SDRView) pushWaterfallRow(bins []float64) {
	if len(bins) == 0 {
		return
	}
	const maxHistory = 160
	row := resampleBins(bins, min(len(bins), 320))
	cp := make([]float64, len(row))
	copy(cp, row)
	v.SpecWaterfall = append([][]float64{cp}, v.SpecWaterfall...)
	if len(v.SpecWaterfall) > maxHistory {
		v.SpecWaterfall = v.SpecWaterfall[:maxHistory]
	}
}

// cursorPixel maps the model cursor frequency onto a horizontal pixel column [0, pxW-1].
func (v SDRView) cursorPixel(pxW int) int {
	if pxW <= 1 {
		return 0
	}
	lo, hi := v.sweepWindow()
	if hi <= lo {
		return 0
	}
	col := int(math.Round(float64(v.SpecCursorHz-lo) / float64(hi-lo) * float64(pxW-1)))
	return clampIndex(col, pxW)
}

// specBinWidthHz is the frequency covered by one chart column on the active pane.
func (v SDRView) specBinWidthHz() int64 {
	lo, hi := v.sweepWindow()
	span := hi - lo
	if span <= 0 {
		span = v.ZoomedSpanHz()
	}
	if span <= 0 {
		span = v.SpecSpanHz()
	}
	cols := v.SpecLastWidth
	if cols <= 0 {
		cols = 34
	}
	if len(v.SpecFrame.Bins) > 0 && len(v.SpecFrame.Bins) < cols {
		cols = len(v.SpecFrame.Bins)
	}
	if cols <= 1 {
		cols = 1
	} else {
		cols-- // match cursorColumn/cursorPixel denominator (cols - 1) so 1 step = >= 1 column
	}
	step := (span + int64(cols) - 1) / int64(cols)
	if step < 1 {
		step = 1
	}
	return step
}

// MoveSpecMarker moves the selection one step. The chart cursor is a frequency
// in the model, so it moves immediately on every key press - it never waits
// for the next sweep frame.
func (v *SDRView) MoveSpecMarker(delta int) {
	if v.SpecView == sdrSpecViewList {
		n := len(v.SpecFrame.TopSignals)
		if n > 0 {
			v.SpecListCur = (v.SpecListCur + delta + n) % n
		}
		return
	}
	v.moveCursorHz(int64(delta) * v.specBinWidthHz())
}

// JumpSpecMarker jumps the chart cursor for faster navigation on small keypads.
func (v *SDRView) JumpSpecMarker(delta int) {
	if v.SpecView == sdrSpecViewList {
		v.MoveSpecMarker(delta)
		return
	}
	v.moveCursorHz(int64(delta) * 5 * v.specBinWidthHz())
}

func (v *SDRView) moveCursorHz(delta int64) {
	lo, hi := v.sweepWindow()
	if hi <= lo {
		return
	}
	cur := v.SpecCursorHz
	if cur <= 0 || cur < lo || cur > hi {
		cur = (lo + hi) / 2
	}
	cur += delta
	if cur < lo {
		cur = lo
	}
	if cur > hi {
		cur = hi
	}
	v.SpecCursorHz = cur
}

// sweepWindow is the frequency window currently on screen.
func (v SDRView) sweepWindow() (int64, int64) {
	if v.SpecHasFrame && v.SpecFrame.EndHz > v.SpecFrame.StartHz {
		return v.SpecFrame.StartHz, v.SpecFrame.EndHz
	}
	return v.EffectiveSweepRange()
}

func (v *SDRView) StartSweep(width int) (context.Context, int, sdr.SweepConfig, chan sdr.SpectrumFrame) {
	v.StopAll()
	if width <= 0 {
		width = 34
	}
	v.SpecLastWidth = width
	ctx, cancel := context.WithCancel(context.Background())
	v.SpecSeq++
	v.SpecActive = true
	v.SpecCancel = cancel
	v.SpecErr = ""
	v.SpecStarted = time.Now()
	v.SpecElapsed = 0
	v.SpecFrameCh = make(chan sdr.SpectrumFrame, 4)
	lo, hi := v.EffectiveSweepRange()
	// Drop the old frame so the bar chart starts clean in the new window, but
	// keep the cursor frequency (clamped into the window) so it stays where the
	// user left it.
	v.SpecFrame = sdr.SpectrumFrame{}
	v.SpecWaterfall = nil
	v.SpecHasFrame = false
	if v.SpecCursorHz < lo || v.SpecCursorHz > hi {
		v.SpecCursorHz = (lo + hi) / 2
	}
	cfg := sdr.SweepConfig{
		DeviceIndex: v.EffectiveDevice(),
		StartHz:     lo,
		EndHz:       hi,
		GainDB:      v.CurrentGainDB(),
		OutBins:     width,
		Interval:    sdr.SweepRefresh,
	}
	return ctx, v.SpecSeq, cfg, v.SpecFrameCh
}

func (v *SDRView) ApplySpecFrame(seq int, frame sdr.SpectrumFrame) {
	if seq != v.SpecSeq {
		return
	}
	first := !v.SpecHasFrame
	v.SpecFrame = frame
	v.SpecHasFrame = true
	v.SpecPendingFocusHz = 0
	v.pushWaterfallRow(frame.Bins)
	if first {
		// Snap the cursor to the strongest carrier on the first frame only;
		// afterwards the user owns it.
		if frame.PeakHz > 0 {
			v.SpecCursorHz = frame.PeakHz
		} else {
			v.SpecCursorHz = frame.CenterHz
		}
		v.SpecListCur = 0
	}
	if v.SpecCursorHz <= 0 {
		v.SpecCursorHz = frame.CenterHz
	}
	if frame.EndHz > frame.StartHz {
		if v.SpecCursorHz < frame.StartHz {
			v.SpecCursorHz = frame.StartHz
		}
		if v.SpecCursorHz > frame.EndHz {
			v.SpecCursorHz = frame.EndHz
		}
	}
	v.SpecListCur = clampIndex(v.SpecListCur, max(1, len(frame.TopSignals)))
}

func (v *SDRView) FinishSpec(seq int, frame sdr.SpectrumFrame, hasFrame bool, err error) {
	if seq != v.SpecSeq {
		return
	}
	v.SpecActive = false
	v.SpecCancel = nil
	if hasFrame {
		v.ApplySpecFrame(seq, frame)
	}
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "canceled") {
		v.SpecErr = err.Error()
	}
}

// MarkerFreqHz returns the frequency under the cursor and the mode to tune with.
func (v *SDRView) MarkerFreqHz() (int64, sdr.DemodMode) {
	mode := v.RadioMod
	if v.ExplicitPreset() {
		mode = sdr.BandPresets[clampIndex(v.SpecPresetIdx-1, len(sdr.BandPresets))].DefaultMode
	}
	if v.SpecView == sdrSpecViewList && len(v.SpecFrame.TopSignals) > 0 {
		p := v.SpecFrame.TopSignals[clampIndex(v.SpecListCur, len(v.SpecFrame.TopSignals))]
		return p.FreqHz, mode
	}
	if v.SpecCursorHz > 0 {
		return sdr.ClampFreq(v.SpecCursorHz), mode
	}
	lo, hi := v.EffectiveSweepRange()
	return (lo + hi) / 2, mode
}

// --- 433 / ISM Tab state transitions ---

func (v SDRView) ismFields() []sdrISMField {
	out := []sdrISMField{sdrISMBand, sdrISMGain, sdrISMLog, sdrISMStart}
	if len(v.ISMPackets) > 0 {
		out = append(out, sdrISMViewPkts)
	}
	return out
}

func (v *SDRView) MoveISMCursor(delta int) {
	switch v.ISMMode {
	case sdrISMSetup:
		f := v.ismFields()
		v.ISMCursor = (v.ISMCursor + delta + len(f)) % len(f)
	case sdrISMList:
		if len(v.ISMPackets) > 0 {
			v.ISMPktCursor = (v.ISMPktCursor + delta + len(v.ISMPackets)) % len(v.ISMPackets)
		}
	case sdrISMDetail:
		v.ISMDetailScroll = max(0, v.ISMDetailScroll+delta)
	}
}

func (v *SDRView) AdjustISM(delta int) {
	if v.ISMMode != sdrISMSetup {
		return
	}
	f := v.ismFields()
	switch f[clampIndex(v.ISMCursor, len(f))] {
	case sdrISMBand:
		v.ISMFreqIdx = (v.ISMFreqIdx + delta + len(sdr.ISMFreqs)) % len(sdr.ISMFreqs)
	case sdrISMGain:
		v.ISMGainIdx = (v.ISMGainIdx + delta + len(sdr.GainOptions)) % len(sdr.GainOptions)
	case sdrISMLog:
		v.ISMLog = !v.ISMLog
	}
}

func (v *SDRView) StartISM() (context.Context, int, sdr.ISMConfig, chan sdr.ISMPacket) {
	v.StopAll()
	ctx, cancel := context.WithCancel(context.Background())
	v.ISMSeq++
	v.ISMActive = true
	v.ISMCancel = cancel
	v.ISMErr = ""
	v.ISMPktCh = make(chan sdr.ISMPacket, 32)
	v.ISMStarted = time.Now()
	v.ISMElapsed = 0
	v.ISMPktCursor = 0
	v.ISMMode = sdrISMList
	cfg := sdr.ISMConfig{
		DeviceIndex: v.EffectiveDevice(),
		FreqHz:      v.CurrentISMFreqHz(),
		GainDB:      v.CurrentISMGainDB(),
		LogToFile:   v.ISMLog,
		CaptureDir:  v.CaptureDir,
	}
	return ctx, v.ISMSeq, cfg, v.ISMPktCh
}

func (v *SDRView) AppendISMPacket(seq int, pkt sdr.ISMPacket) {
	if seq != v.ISMSeq {
		return
	}
	v.ISMPackets = append([]sdr.ISMPacket{pkt}, v.ISMPackets...)
	if len(v.ISMPackets) > 100 {
		v.ISMPackets = v.ISMPackets[:100]
	}
}

func (v *SDRView) FinishISM(seq int, err error) {
	if seq != v.ISMSeq {
		return
	}
	v.ISMActive = false
	v.ISMCancel = nil
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "canceled") {
		v.ISMErr = err.Error()
		if len(v.ISMPackets) == 0 {
			v.ISMMode = sdrISMSetup
		}
	}
}

// --- rtl_tcp server Tab state transitions ---

func (v SDRView) SrvRate() int64 {
	return sdr.ServerRates[clampIndex(v.SrvRateIdx, len(sdr.ServerRates))]
}

func (v SDRView) SrvBind() string {
	return SDRServerBinds[clampIndex(v.SrvBindIdx, len(SDRServerBinds))]
}

func (v SDRView) SrvGainDB() int {
	return sdr.GainOptions[clampIndex(v.SrvGainIdx, len(sdr.GainOptions))]
}

func (v SDRView) srvFields() []sdrSrvField {
	return []sdrSrvField{sdrSrvBind, sdrSrvPort, sdrSrvFreq, sdrSrvRate, sdrSrvGain, sdrSrvAction}
}

func (v *SDRView) MoveSrvCursor(delta int) {
	if v.SrvActive {
		return
	}
	f := v.srvFields()
	v.SrvCursor = (v.SrvCursor + delta + len(f)) % len(f)
}

func (v *SDRView) AdjustSrv(delta int) {
	if v.SrvActive {
		return
	}
	f := v.srvFields()
	switch f[clampIndex(v.SrvCursor, len(f))] {
	case sdrSrvBind:
		v.SrvBindIdx = (v.SrvBindIdx + delta + len(SDRServerBinds)) % len(SDRServerBinds)
	case sdrSrvPort:
		v.SrvPort = clampInt(v.SrvPort+delta, 1024, 65535)
	case sdrSrvFreq:
		v.SrvFreqHz = sdr.ClampFreq(v.SrvFreqHz + int64(delta)*1_000_000)
	case sdrSrvRate:
		v.SrvRateIdx = (v.SrvRateIdx + delta + len(sdr.ServerRates)) % len(sdr.ServerRates)
	case sdrSrvGain:
		v.SrvGainIdx = (v.SrvGainIdx + delta + len(sdr.GainOptions)) % len(sdr.GainOptions)
	}
}

func (v *SDRView) BeginEditSrv(which sdrSrvEdit) {
	v.SrvEdit = which
	v.InputErr = ""
	if which == sdrSrvEditPort {
		v.Input = fmt.Sprintf("%d", v.SrvPort)
	} else {
		v.Input = fmt.Sprintf("%.3f", float64(v.SrvFreqHz)/1e6)
	}
	v.Edit.End(v.Input)
}

func (v *SDRView) CommitEditSrv() bool {
	if v.SrvEdit == sdrSrvEditPort {
		port := 0
		if _, err := fmt.Sscanf(strings.TrimSpace(v.Input), "%d", &port); err != nil || port < 1024 || port > 65535 {
			v.InputErr = "port: 1024-65535"
			return false
		}
		v.SrvPort = port
	} else {
		hz, ok := v.ApplyFrequencyInput()
		if !ok {
			return false
		}
		v.SrvFreqHz = hz
	}
	v.SrvEdit = sdrSrvEditNone
	v.Input = ""
	v.InputErr = ""
	return true
}

func (v *SDRView) StartServer() (context.Context, int, sdr.ServerConfig, chan string) {
	v.StopAll()
	ctx, cancel := context.WithCancel(context.Background())
	v.SrvSeq++
	v.SrvActive = true
	v.SrvCancel = cancel
	v.SrvErr = ""
	v.SrvLines = nil
	v.SrvClients = 0
	v.SrvStarted = time.Now()
	v.SrvElapsed = 0
	v.SrvLineCh = make(chan string, 64)
	cfg := sdr.ServerConfig{
		DeviceIndex: v.EffectiveDevice(),
		ListenAddr:  v.SrvBind(),
		Port:        v.SrvPort,
		FreqHz:      v.SrvFreqHz,
		SampleRate:  v.SrvRate(),
		GainDB:      v.SrvGainDB(),
	}
	return ctx, v.SrvSeq, cfg, v.SrvLineCh
}

func (v *SDRView) AppendSrvLine(seq int, line string) {
	if seq != v.SrvSeq {
		return
	}
	if line = sanitizeLogLine(line); line == "" {
		return
	}
	v.SrvLastLine = line
	if strings.Contains(strings.ToLower(line), "client") && strings.Contains(strings.ToLower(line), "connect") {
		v.SrvClients++
	}
	v.SrvLines = append(v.SrvLines, line)
	if len(v.SrvLines) > 120 {
		v.SrvLines = v.SrvLines[len(v.SrvLines)-120:]
	}
}

func (v *SDRView) FinishServer(seq int, err error) {
	if seq != v.SrvSeq {
		return
	}
	v.SrvActive = false
	v.SrvCancel = nil
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "canceled") {
		v.SrvErr = err.Error()
	}
}

// --- Rendering ---

func (v SDRView) RenderLines(w, h int, pal theme.Palette, focused bool) []string {
	switch v.Tab {
	case SDRTabSpec:
		return v.renderSpec(w, h, pal, focused)
	case SDRTabISM:
		return v.renderISM(w, h, pal, focused)
	case SDRTabServer:
		return v.renderServer(w, h, pal, focused)
	case SDRTabDecode:
		return v.renderDecode(w, h, pal, focused)
	default:
		return v.renderRadio(w, h, pal, focused)
	}
}

func (v SDRView) dongleHeader(title string, w int, pal theme.Palette) string {
	if v.Probing && len(v.Probe.Devices) == 0 {
		return PaneHeaderMarquee("Probing RTL-SDR…", RenderBadge(BadgeRun, pal), w, pal, v.Marquee)
	}
	if len(v.Probe.Devices) == 0 {
		msg := "No RTL-SDR USB dongle"
		if v.Probe.Tools.RTLFM == "" && v.Probe.Tools.RTLSDR == "" {
			msg = "rtl-sdr not installed"
		}
		return PaneHeaderMarquee(msg, RenderBadge(BadgeErr, pal), w, pal, v.Marquee)
	}
	dev := v.Probe.Devices[clampIndex(v.DeviceIdx, len(v.Probe.Devices))]
	if dev.ClaimErr != "" && !dev.DVBDriver {
		return PaneHeaderMarquee(dev.ClaimErr, RenderBadge(BadgeErr, pal), w, pal, v.Marquee)
	}
	if dev.DVBDriver {
		// Informational only: every capture path detaches the module first, so
		// this is not an error state.
		return PaneHeaderMarquee(dev.Label()+" · DVB driver", RenderInfoBadge("DVB", pal), w, pal, v.Marquee)
	}
	if v.Probe.Tools.RTLFM == "" {
		return PaneHeaderMarquee(dev.Label()+" (no rtl_fm)", RenderBadge(BadgeIdle, pal), w, pal, v.Marquee)
	}
	return PaneHeaderMarquee(title+" · "+dev.Label(), RenderBadge(BadgeReady, pal), w, pal, v.Marquee)
}

func (v SDRView) renderRadio(w, h int, pal theme.Palette, focused bool) []string {
	mut := styleMuted(pal)
	sec := styleSecondary(pal)
	txt := styleText(pal)
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	bad := styleDangerBold(pal)

	if v.BookmarkDelete {
		if name, yes := v.PendingBookmark(); yes {
			return RenderConfirm(ConfirmOpts{
				Title:   DrillTitle("Delete Bookmark", v.ASCII),
				Warning: "Remove bookmark " + name,
				Safety:  "This cannot be undone",
				Verb:    "Delete",
				Focused: focused,
				ASCII:   v.ASCII,
			}, w, h, pal, v.Marquee)
		}
		v.BookmarkDelete = false
	}

	if v.RadioMode == sdrRadioEditFreq || v.RadioMode == sdrRadioSaveName {
		title := DrillTitle("Tune Frequency (MHz)", v.ASCII)
		hint := "e.g. 98.5, 162.55, 433.92M"
		if v.RadioMode == sdrRadioSaveName {
			title = DrillTitle("Bookmark Name", v.ASCII)
			hint = sdr.FormatFreqMHz(v.RadioFreqHz) + " · " + v.RadioMod.String() + " " + sdr.FormatBandwidth(v.RadioBwHz)
		}
		return RenderPrompt(PromptOpts{
			Title:     title,
			Subtitle:  hint,
			Value:     v.Input,
			Cursor:    v.Edit.Cursor,
			CursorSet: true,
			Err:       v.InputErr,
			Focused:   focused,
		}, w, h, pal, v.Marquee)
	}

	if v.RadioMode == sdrRadioPresets {
		lines := []string{PaneHeaderMarquee(DrillTitle("Presets & Bookmarks", v.ASCII), RenderInfoBadge(fmt.Sprintf("%d", len(v.Presets)), pal), w, pal, v.Marquee)}
		body := max(1, h-1)
		start, end := ScrollWindow(len(v.Presets), v.PresetCursor, body)
		for i := start; i < end; i++ {
			p := v.Presets[i]
			tag := ""
			if p.User {
				tag = "* "
			}
			right := fmt.Sprintf("%.2fM %s", float64(p.FreqHz)/1e6, p.Mode.String())
			rSty := mut
			if p.User {
				rSty = warn
			}
			lines = append(lines, MenuRow(tag+p.Name, right, i == v.PresetCursor, focused, v.ASCII, rSty, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.RadioMode == sdrRadioRunning {
		flags := v.RadioMod.String() + " " + sdr.FormatBandwidth(v.RadioBwHz)
		if v.RadioSquelch > 0 {
			flags += fmt.Sprintf(" SQ%d", v.RadioSquelch)
		}
		if v.RadioRecPath != "" {
			flags += " REC"
		}
		head := fmt.Sprintf("%s %s %s", sdr.FormatFreqShort(v.RadioFreqHz), flags, formatClock(int(v.RadioElapsed.Seconds())))
		barW := max(6, w-12)
		lvlRow := fmt.Sprintf("Lvl %s %3.0fdB", MiniBar(v.RadioLevel, barW, v.ASCII), v.RadioDBFS)
		lines := []string{
			PaneHeaderMarquee(head, RenderBadge(BadgeRun, pal), w, pal, v.Marquee),
			sec.Render(v.Marquee.FitLine(lvlRow, w)),
		}
		fields := v.runFields()
		body := max(1, h-len(lines))
		start, end := ScrollWindow(len(fields), v.RunCursor, body)
		const labelW = 8
		for i := start; i < end; i++ {
			var lbl, val string
			style := txt
			switch fields[i] {
			case sdrRunFreq:
				lbl, val = "Freq", sdr.FormatFreqMHz(v.RadioFreqHz)
			case sdrRunStep:
				lbl, val = "Step", sdr.FormatStep(v.CurrentStepHz())
			case sdrRunBW:
				lbl, val = "BW", sdr.FormatBandwidth(v.RadioBwHz)
			case sdrRunGain:
				lbl, val = "Gain", sdr.FormatGain(v.CurrentGainDB())
			case sdrRunSquelch:
				lbl, val = "Squelch", fmt.Sprintf("%d", v.RadioSquelch)
			case sdrRunRecord:
				lbl = "Record"
				if v.RadioRecPath != "" {
					val, style = "[REC WAV]", bad
				} else {
					val = "[OFF]"
				}
			case sdrRunStop:
				lbl, val, style = "Action", "Stop radio", warn
			}
			lines = append(lines, FormRow(lbl, val, labelW, i == v.RunCursor, focused, v.ASCII, style, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	// Setup mode.
	lines := []string{v.dongleHeader("Radio", w, pal)}
	if v.RadioErr != "" {
		lines = append(lines, bad.Render(v.Marquee.FitLine(v.RadioErr, w)))
	} else if v.Note != "" {
		st := ok
		if v.NoteIsErr {
			st = bad
		}
		lines = append(lines, st.Render(v.Marquee.FitLine(v.Note, w)))
	}

	fields := v.radioFields()
	body := max(1, h-len(lines))
	start, end := ScrollWindow(len(fields), v.RadioCursor, body)
	const labelW = 8
	for i := start; i < end; i++ {
		var lbl, val string
		style := txt
		switch fields[i] {
		case sdrFieldFreq:
			lbl, val = "Freq", sdr.FormatFreqMHz(v.RadioFreqHz)
		case sdrFieldStep:
			lbl, val = "Step", sdr.FormatStep(v.CurrentStepHz())
		case sdrFieldMod:
			lbl, val = "Mode", v.RadioMod.String()
		case sdrFieldBW:
			lbl, val = "BW", sdr.FormatBandwidth(v.RadioBwHz)
		case sdrFieldGain:
			lbl, val = "Gain", sdr.FormatGain(v.CurrentGainDB())
		case sdrFieldSquelch:
			lbl, val = "Squelch", fmt.Sprintf("%d", v.RadioSquelch)
		case sdrFieldPreset:
			lbl = "Preset"
			if len(v.Presets) > 0 {
				val = v.Presets[clampIndex(v.PresetIdx, len(v.Presets))].Name
			} else {
				val = "none"
			}
		case sdrFieldDevice:
			lbl = "Dongle"
			if len(v.Probe.Devices) > 0 {
				d := v.Probe.Devices[clampIndex(v.DeviceIdx, len(v.Probe.Devices))]
				val = fmt.Sprintf("#%d %s", d.Index, d.Label())
			}
		case sdrFieldStart:
			lbl, val, style = "Action", "Start radio", ok
		case sdrFieldSave:
			lbl, val, style = "Bookmark", "Save current", sec
		}
		lines = append(lines, FormRow(lbl, val, labelW, i == v.RadioCursor, focused, v.ASCII, style, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v SDRView) renderSpec(w, h int, pal theme.Palette, focused bool) []string {
	hdr := styleAccent(pal)
	mut := styleMuted(pal)
	sec := styleSecondary(pal)
	txt := styleText(pal)
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	bad := styleDangerBold(pal)
	sel := styleSelected(pal)

	// Frequency input overlay (start/end editor).
	if v.SpecEdit != sdrSpecEditNone {
		which := "Start"
		if v.SpecEdit == sdrSpecEditEnd {
			which = "End"
		}
		return RenderPrompt(PromptOpts{
			Title:     DrillTitle("Sweep "+which+" (MHz)", v.ASCII),
			Subtitle:  "e.g. 87.5, 108, 433.92M",
			Value:     v.Input,
			Cursor:    v.Edit.Cursor,
			CursorSet: true,
			Err:       v.InputErr,
			Focused:   focused,
		}, w, h, pal, v.Marquee)
	}

	spanTxt := v.EffectiveSpanLabel()

	// Idle: sweep configuration.
	if !v.SpecActive && !v.SpecHasFrame {
		lines := []string{v.dongleHeader("Spectrum", w, pal)}
		if v.SpecErr != "" {
			lines = append(lines, bad.Render(v.Marquee.FitLine(v.SpecErr, w)))
		}
		fields := v.specFields()
		body := max(1, h-len(lines))
		start, end := ScrollWindow(len(fields), v.SpecCursor, body)
		const labelW = 8
		for i := start; i < end; i++ {
			var lbl, val string
			style := txt
			switch fields[i] {
			case sdrSpecFStart:
				lbl, val = "Start", sdr.FormatFreqMHz(v.SpecStartHz)
			case sdrSpecFEnd:
				lbl, val = "End", sdr.FormatFreqMHz(v.SpecEndHz)
			case sdrSpecFZoom:
				lbl = "Zoom"
				val = v.SpecZoomLabel() + " · " + sdr.FormatBandwidth(int(v.ZoomedSpanHz()))
			case sdrSpecFContrast:
				lbl, val = "Contrast", v.ContrastName()
			case sdrSpecFPreset:
				lbl, val = "Preset", v.SpecPresetName()
			case sdrSpecFView:
				lbl, val = "Show", v.SpecView.String()
			case sdrSpecFGain:
				lbl, val = "Gain", sdr.FormatGain(v.CurrentGainDB())
			case sdrSpecFAction:
				lbl, val, style = "Action", "Start sweep", ok
			}
			lines = append(lines, FormRow(lbl, val, labelW, i == v.SpecCursor, focused, v.ASCII, style, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if !v.SpecHasFrame {
		lines := []string{
			PaneHeaderMarquee("Sweeping "+spanTxt+" "+v.SpecZoomLabel(), RenderBadge(BadgeRun, pal), w, pal, v.Marquee),
			warn.Render(v.Marquee.FitLine("Capturing first sweep…", w)),
		}
		if v.SpecErr != "" {
			lines = append(lines[:1], bad.Render(v.Marquee.FitLine(v.SpecErr, w)))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	// Live: chart, ranked list, or waterfall.
	viewTag := "Bars"
	switch v.SpecView {
	case sdrSpecViewList:
		viewTag = "Top"
	case sdrSpecViewWaterfall:
		viewTag = "Wfall"
	}
	zoomTag := ""
	if v.SpecZoom > 0 {
		zoomTag = " " + v.SpecZoomLabel()
	}
	var headLine string
	if v.SpecFull && v.SpecView == sdrSpecViewWaterfall {
		mf, mdb := v.cursorReadout()
		dot := "■"
		if v.SpecActive {
			dot = "●"
		}
		head := fmt.Sprintf("%s %s%s %s %.0fdB f:pane Esc", dot, spanTxt, zoomTag, mf, mdb)
		headSty := hdr
		if v.SpecActive {
			headSty = ok
		}
		headLine = headSty.Render(v.Marquee.FitLine(head, w))
	} else {
		badge := RenderBadge(BadgeIdle, pal)
		if v.SpecActive {
			badge = RenderBadge(BadgeRun, pal)
		}
		title := fmt.Sprintf("%s%s %s %s", spanTxt, zoomTag, viewTag, formatClock(int(v.SpecElapsed.Seconds())))
		headLine = PaneHeaderMarquee(title, badge, w, pal, v.Marquee)
	}
	lines := []string{headLine}

	if v.SpecView == sdrSpecViewWaterfall {
		return v.renderWaterfall(lines[0], w, h, pal)
	}

	if v.SpecView == sdrSpecViewList {
		body := max(1, h-1)
		sigs := v.SpecFrame.TopSignals
		if len(sigs) == 0 {
			lines = append(lines, mut.Render(v.Marquee.FitLine("No signals above the floor", w)))
			lines = append(lines, mut.Render(v.Marquee.FitLine("Esc: stop", w)))
			return v.Marquee.SplitLinesPadded(lines, w, h)
		}
		start, end := ScrollWindow(len(sigs), v.SpecListCur, body)
		for i := start; i < end; i++ {
			s := sigs[i]
			label := fmt.Sprintf("%2d %.3f MHz", i+1, float64(s.FreqHz)/1e6)
			pow := fmt.Sprintf("%.0f dB", s.PowerDB)
			pSty := txt
			if i == 0 {
				pSty = warn
			}
			lines = append(lines, MenuRow(label, pow, i == v.SpecListCur, focused, v.ASCII, pSty, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	barH := max(2, h-3)
	bins := resampleBins(v.SpecFrame.Bins, w)
	marker := v.cursorColumn(w)
	peakCol := 0
	for i, b := range bins {
		if b > bins[peakCol] {
			peakCol = i
		}
	}
	blocks := []string{" ", "▁", "▂", "▃", "▄", "▅", "▆", "▇", "█"}
	if v.ASCII {
		blocks = []string{" ", ".", ".", ":", ":", "|", "|", "#", "#"}
	}

	loDB, hiDB, gamma := contrastWindow(bins, v.SpecContrast)
	levelFor := func(db float64) float64 {
		norm := (db - loDB) / (hiDB - loDB)
		if norm < 0 {
			norm = 0
		}
		if norm > 1 {
			norm = 1
		}
		if gamma != 1 {
			norm = math.Pow(norm, gamma)
		}
		return norm
	}

	// The cursor is a continuous vertical line, not just a recolored bar, so it
	// stays visible over the noise floor and moves on every key press instead of
	// only when a new frame arrives.
	curCh := "│"
	if v.ASCII {
		curCh = "|"
	}
	cursorStyle := styleAccent(pal)

	// Styling is applied to whole runs of identical cells instead of one
	// lipgloss.Render per cell: on the CM0 the per-cell path cost more than the
	// whole rest of the frame and made the spectrum feel frozen.
	rowStyles := [3]lipgloss.Style{ok, warn, cursorStyle}
	if focused {
		rowStyles[2] = sel
	}
	for row := barH - 1; row >= 0; row-- {
		var out strings.Builder
		var run strings.Builder
		curStyle := -1
		flush := func() {
			if run.Len() > 0 && curStyle >= 0 {
				out.WriteString(rowStyles[curStyle].Render(run.String()))
				run.Reset()
			}
		}
		for col := 0; col < w; col++ {
			level := int(levelFor(bins[col])*float64(barH*8) - float64(row*8) + 0.5)
			if level < 0 {
				level = 0
			}
			if level > 8 {
				level = 8
			}
			ch := blocks[level]
			style := 0
			switch {
			case col == marker:
				// Full-height cursor line: obvious on any terminal and in mono.
				ch = curCh
				style = 2
			case col == peakCol:
				style = 1
			}
			if style != curStyle {
				flush()
				curStyle = style
			}
			run.WriteString(ch)
		}
		flush()
		lines = append(lines, out.String())
	}

	markChar := "▲"
	if v.ASCII {
		markChar = "^"
	}
	lines = append(lines, FitLine(strings.Repeat(" ", marker)+hdr.Render(markChar), w))

	mf, mdb := v.cursorReadout()
	if v.SpecHasFrame && len(v.SpecFrame.TopSignals) > 0 {
		readout := fmt.Sprintf("%s %.0fdB · pk %d", mf, mdb, len(v.SpecFrame.TopSignals))
		if v.SpecErr != "" {
			lines = append(lines, bad.Render(v.Marquee.FitLine(v.SpecErr, w)))
		} else {
			lines = append(lines, sec.Render(v.Marquee.FitLine(readout, w)))
		}
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v SDRView) renderWaterfall(headLine string, w, h int, pal theme.Palette) []string {
	sec := styleSecondary(pal)
	bad := styleDangerBold(pal)

	lines := []string{headLine}
	sixel := v.Caps.Sixel && v.SixelRow1 > 0 && v.SixelCol1 > 0

	// Fullscreen keeps one header row for the frequency/level readout and gives
	// every remaining row to the pixel canvas. Pane mode keeps a readout row.
	canvasH := max(2, h-2)
	if v.SpecFull {
		canvasH = max(2, h-1)
	}
	if !sixel {
		// Cell-based fallbacks draw a separate cursor marker row.
		if v.SpecFull {
			canvasH = max(2, h-2)
		} else {
			canvasH = max(2, h-3)
		}
	}
	loDB, hiDB, gamma := contrastWindow(v.SpecFrame.Bins, v.SpecContrast)
	cellW := max(3, v.Caps.CellW)
	canvasRows, _ := renderWaterfallCanvas(waterfallCanvasOpts{
		Width:     w,
		CanvasH:   canvasH,
		Bins:      v.SpecFrame.Bins,
		History:   v.SpecWaterfall,
		DefaultDB: -70,
		LoDB:      loDB,
		HiDB:      hiDB,
		Gamma:     gamma,
		CursorCol: v.cursorColumn(w),
		CursorPx:  v.cursorPixel(w * cellW),
		Caps:      v.Caps,
		SixelRow1: v.SixelRow1 + 1,
		SixelCol1: v.SixelCol1,
		ASCII:     v.ASCII,
		Pal:       pal,
	})
	lines = append(lines, canvasRows...)

	if v.SpecFull {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}
	mf, mdb := v.cursorReadout()
	readout := fmt.Sprintf("%s %.0fdB · f:full", mf, mdb)
	if !sixel {
		readout = fmt.Sprintf("%s %.0fdB · pk %d", mf, mdb, len(v.SpecFrame.TopSignals))
	}
	if v.SpecErr != "" {
		lines = append(lines, bad.Render(v.Marquee.FitLine(v.SpecErr, w)))
	} else {
		lines = append(lines, sec.Render(v.Marquee.FitLine(readout, w)))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

// contrastWindow computes the dB window and gamma used to draw the spectrum.
//
// level 0 keeps the fixed -70..-5 dB reference; higher levels autoscale to the
// frame (25th percentile floor, strongest carrier on top) and apply a gamma so
// the strongest signals climb to the top while weak ones sink, which is what
// makes peaks stand out on a tiny screen.
func contrastWindow(bins []float64, level int) (lo, hi, gamma float64) {
	if level <= 0 || len(bins) == 0 {
		return -70, -5, 1
	}
	sorted := append([]float64(nil), bins...)
	sort.Float64s(sorted)
	floor := sorted[len(sorted)/4]
	peak := sorted[len(sorted)-1]
	lo = floor - 2
	hi = peak
	if hi-lo < 8 {
		lo = hi - 8
	}
	if lo < -90 {
		lo = -90
	}
	gammas := []float64{1.35, 1.8, 2.4, 3.2}
	g := gammas[clampIndex(level-1, len(gammas))]
	return lo, hi, g
}

// cursorColumn maps the model cursor frequency onto a chart column.
func (v SDRView) cursorColumn(w int) int {
	if w <= 0 {
		return 0
	}
	lo, hi := v.sweepWindow()
	if hi <= lo {
		return 0
	}
	col := int(math.Round(float64(v.SpecCursorHz-lo) / float64(hi-lo) * float64(w-1)))
	return clampIndex(col, w)
}

// cursorReadout describes the cursor position for the status row.
func (v SDRView) cursorReadout() (string, float64) {
	freq := v.SpecCursorHz
	if freq <= 0 {
		lo, hi := v.sweepWindow()
		freq = (lo + hi) / 2
	}
	db := v.SpecFrame.PeakDB
	if bins := resampleBins(v.SpecFrame.Bins, max(1, len(v.SpecFrame.Bins))); len(bins) > 0 {
		lo, hi := v.sweepWindow()
		if hi > lo {
			idx := int(float64(freq-lo) / float64(hi-lo) * float64(len(bins)))
			db = bins[clampIndex(idx, len(bins))]
		}
	}
	return sdr.FormatFreqMHz(freq), db
}

func resampleBins(bins []float64, w int) []float64 {
	return resampleBinsWithFloor(bins, w, -70)
}

func (v SDRView) renderISM(w, h int, pal theme.Palette, focused bool) []string {
	mut := styleMuted(pal)
	sec := styleSecondary(pal)
	txt := styleText(pal)
	ok := styleSuccessBold(pal)
	warn := styleWarningBold(pal)
	bad := styleDangerBold(pal)

	if v.ISMMode == sdrISMDetail && len(v.ISMPackets) > 0 {
		pkt := v.ISMPackets[clampIndex(v.ISMPktCursor, len(v.ISMPackets))]
		lines := []string{PaneHeaderMarquee(DrillTitle(pkt.Model+" · "+pkt.Time, v.ASCII), RenderInfoBadge("ISM", pal), w, pal, v.Marquee)}
		var rows []string
		for _, f := range pkt.Fields {
			rows = append(rows, PaneRow(f.Key, f.Value, 10, w, pal))
		}
		if len(rows) == 0 {
			rows = append(rows, mut.Render(pkt.RawJSON))
		}
		body := max(1, h-1)
		maxScroll := max(0, len(rows)-body)
		scr := min(v.ISMDetailScroll, maxScroll)
		end := min(len(rows), scr+body)
		for _, r := range rows[scr:end] {
			lines = append(lines, v.Marquee.FitLine(r, w))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	if v.ISMMode == sdrISMList {
		freq := sdr.FormatFreqShort(v.CurrentISMFreqHz())
		badge := RenderBadge(BadgeIdle, pal)
		head := fmt.Sprintf("%s · %d pkts", freq, len(v.ISMPackets))
		if v.ISMActive {
			badge = RenderBadge(BadgeRun, pal)
			head = fmt.Sprintf("%s · %d pkts · %s", freq, len(v.ISMPackets), formatClock(int(v.ISMElapsed.Seconds())))
		}
		lines := []string{PaneHeaderMarquee(head, badge, w, pal, v.Marquee)}
		if v.ISMErr != "" {
			lines = append(lines, bad.Render(v.Marquee.FitLine(v.ISMErr, w)))
		}
		if len(v.ISMPackets) == 0 {
			if v.ISMActive {
				lines = append(lines, mut.Render(v.Marquee.FitLine("Listening for ISM signals…", w)))
			} else {
				lines = append(lines, mut.Render(v.Marquee.FitLine("No packets decoded", w)))
			}
			return v.Marquee.SplitLinesPadded(lines, w, h)
		}
		body := max(1, h-len(lines))
		start, end := ScrollWindow(len(v.ISMPackets), v.ISMPktCursor, body)
		for i := start; i < end; i++ {
			p := v.ISMPackets[i]
			row := fmt.Sprintf("%s%s %s", SelectionMarker(i == v.ISMPktCursor, v.ASCII), p.Time, p.Model)
			if p.Summary != "" {
				row += " · " + p.Summary
			}
			lines = append(lines, SelectableRow(row, i == v.ISMPktCursor, focused, w, pal))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	// Setup mode.
	var headLine string
	switch {
	case v.Probe.Tools.RTL433 == "":
		headLine = PaneHeaderMarquee("rtl_433 missing (apt rtl-433)", RenderBadge(BadgeErr, pal), w, pal, v.Marquee)
	case len(v.Probe.Devices) == 0:
		headLine = PaneHeaderMarquee("No RTL-SDR USB dongle", RenderBadge(BadgeErr, pal), w, pal, v.Marquee)
	default:
		headLine = PaneHeaderMarquee("ISM 433/315/868/915", RenderBadge(BadgeReady, pal), w, pal, v.Marquee)
	}
	lines := []string{headLine}
	if v.ISMErr != "" {
		lines = append(lines, bad.Render(v.Marquee.FitLine(v.ISMErr, w)))
	}

	fields := v.ismFields()
	body := max(1, h-len(lines))
	start, end := ScrollWindow(len(fields), v.ISMCursor, body)
	const labelW = 8
	for i := start; i < end; i++ {
		var lbl, val string
		style := txt
		switch fields[i] {
		case sdrISMBand:
			lbl, val = "Band", sdr.FormatFreqMHz(v.CurrentISMFreqHz())
		case sdrISMGain:
			lbl, val = "Gain", sdr.FormatGain(v.CurrentISMGainDB())
		case sdrISMLog:
			lbl = "Log"
			if v.ISMLog {
				val, style = "[ON jsonl]", ok
			} else {
				val = "[OFF]"
			}
		case sdrISMStart:
			lbl, val, style = "Action", "Start decoder", ok
			if v.Probe.Tools.RTL433 == "" {
				style = warn
			}
		case sdrISMViewPkts:
			lbl, val, style = "Packets", fmt.Sprintf("View %d decoded", len(v.ISMPackets)), sec
		}
		lines = append(lines, FormRow(lbl, val, labelW, i == v.ISMCursor, focused, v.ASCII, style, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v SDRView) renderServer(w, h int, pal theme.Palette, focused bool) []string {
	mut := styleMuted(pal)
	sec := styleSecondary(pal)
	txt := styleText(pal)
	ok := styleSuccessBold(pal)
	bad := styleDangerBold(pal)

	if v.SrvEdit != sdrSrvEditNone {
		title, hint := "rtl_tcp Port", "1024-65535"
		if v.SrvEdit == sdrSrvEditFreq {
			title, hint = "rtl_tcp Frequency (MHz)", "e.g. 100, 433.92"
		}
		return RenderPrompt(PromptOpts{
			Title:     DrillTitle(title, v.ASCII),
			Subtitle:  hint,
			Value:     v.Input,
			Cursor:    v.Edit.Cursor,
			CursorSet: true,
			Err:       v.InputErr,
			Focused:   focused,
		}, w, h, pal, v.Marquee)
	}

	if v.SrvActive {
		head := fmt.Sprintf("rtl_tcp :%d · %s", v.SrvPort, formatClock(int(v.SrvElapsed.Seconds())))
		addr := fmt.Sprintf("rtl_tcp -a %s:%d %s", v.SrvBind(), v.SrvPort, sdr.FormatSampleRate(v.SrvRate()))
		lines := []string{
			PaneHeaderMarquee(head, RenderBadge(BadgeRun, pal), w, pal, v.Marquee),
			sec.Render(v.Marquee.FitLine("Connect to "+sdr.LocalIPHint()+":"+fmt.Sprintf("%d", v.SrvPort), w)),
			mut.Render(v.Marquee.FitLine(addr, w)),
		}
		if v.SrvErr != "" {
			lines = append(lines, bad.Render(v.Marquee.FitLine(v.SrvErr, w)))
		}
		body := max(1, h-len(lines))
		tail := v.SrvLines
		if len(tail) > body {
			tail = tail[len(tail)-body:]
		}
		for _, l := range tail {
			lines = append(lines, mut.Render(v.Marquee.FitLine(l, w)))
		}
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	var headLine string
	switch {
	case v.Probe.Tools.RTLTCP == "":
		headLine = PaneHeaderMarquee("rtl_tcp missing (apt rtl-sdr)", RenderBadge(BadgeErr, pal), w, pal, v.Marquee)
	case len(v.Probe.Devices) == 0:
		headLine = PaneHeaderMarquee("No RTL-SDR USB dongle", RenderBadge(BadgeErr, pal), w, pal, v.Marquee)
	default:
		headLine = PaneHeaderMarquee("rtl_tcp IQ Server", RenderBadge(BadgeReady, pal), w, pal, v.Marquee)
	}
	lines := []string{headLine}
	if v.SrvErr != "" {
		lines = append(lines, bad.Render(v.Marquee.FitLine(v.SrvErr, w)))
	}

	fields := v.srvFields()
	body := max(1, h-len(lines))
	start, end := ScrollWindow(len(fields), v.SrvCursor, body)
	const labelW = 8
	for i := start; i < end; i++ {
		var lbl, val string
		style := txt
		switch fields[i] {
		case sdrSrvBind:
			lbl, val = "Bind", v.SrvBind()
		case sdrSrvPort:
			lbl, val = "Port", fmt.Sprintf("%d", v.SrvPort)
		case sdrSrvFreq:
			lbl, val = "Freq", sdr.FormatFreqMHz(v.SrvFreqHz)
		case sdrSrvRate:
			lbl, val = "Rate", sdr.FormatSampleRate(v.SrvRate())
		case sdrSrvGain:
			lbl, val = "Gain", sdr.FormatGain(v.SrvGainDB())
		case sdrSrvAction:
			lbl, val, style = "Action", "Start server", ok
		}
		lines = append(lines, FormRow(lbl, val, labelW, i == v.SrvCursor, focused, v.ASCII, style, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}
