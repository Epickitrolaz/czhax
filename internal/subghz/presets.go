package subghz

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// SubFreqPreset is one Flipper-style Sub-GHz frequency entry.
type SubFreqPreset struct {
	Name   string
	MHz    float64
	Preset string
	Mod    CC1101Modulation
}

// SubFreqPresets is the Flipper Zero Sub-GHz frequency list, plus the ISM
// channels used by garage doors, weather stations and TPMS sensors.
var SubFreqPresets = []SubFreqPreset{
	{"300.00", 300.00, SubPresetOOK650, CCModOOK},
	{"303.87", 303.87, SubPresetOOK650, CCModOOK},
	{"304.25", 304.25, SubPresetOOK650, CCModOOK},
	{"307.00", 307.00, SubPresetOOK650, CCModOOK},
	{"310.00", 310.00, SubPresetOOK650, CCModOOK},
	{"312.10", 312.10, SubPresetOOK650, CCModOOK},
	{"313.00", 313.00, SubPresetOOK650, CCModOOK},
	{"315.00", 315.00, SubPresetOOK650, CCModOOK},
	{"318.00", 318.00, SubPresetOOK650, CCModOOK},
	{"330.00", 330.00, SubPresetOOK650, CCModOOK},
	{"345.00", 345.00, SubPresetOOK650, CCModOOK},
	{"350.00", 350.00, SubPresetOOK650, CCModOOK},
	{"390.00", 390.00, SubPresetOOK650, CCModOOK},
	{"418.00", 418.00, SubPresetOOK650, CCModOOK},
	{"430.00", 430.00, SubPresetOOK650, CCModOOK},
	{"431.00", 431.00, SubPresetOOK650, CCModOOK},
	{"433.07", 433.07, SubPresetOOK650, CCModOOK},
	{"433.42", 433.42, SubPresetOOK650, CCModOOK},
	{"433.92", 433.92, SubPresetOOK650, CCModOOK},
	{"434.42", 434.42, SubPresetOOK650, CCModOOK},
	{"434.77", 434.77, SubPresetOOK650, CCModOOK},
	{"438.90", 438.90, SubPresetOOK650, CCModOOK},
	{"440.00", 440.00, SubPresetOOK650, CCModOOK},
	{"450.00", 450.00, SubPresetOOK650, CCModOOK},
	{"464.00", 464.00, SubPresetOOK650, CCModOOK},
	{"467.75", 467.75, SubPresetOOK650, CCModOOK},
	{"868.35", 868.35, SubPresetOOK650, CCModOOK},
	{"868.95", 868.95, SubPresetOOK650, CCModOOK},
	{"915.00", 915.00, SubPresetOOK650, CCModOOK},
	{"925.00", 925.00, SubPresetOOK650, CCModOOK},
}

// PresetByIndex returns a preset clamped to the list.
func PresetByIndex(i int) SubFreqPreset {
	if i < 0 {
		i = 0
	}
	if i >= len(SubFreqPresets) {
		i = len(SubFreqPresets) - 1
	}
	return SubFreqPresets[i]
}

// NearestPresetIndex finds the closest entry for a frequency.
func NearestPresetIndex(mhz float64) int {
	best, bestDiff := 0, 1e9
	for i, p := range SubFreqPresets {
		d := p.MHz - mhz
		if d < 0 {
			d = -d
		}
		if d < bestDiff {
			best, bestDiff = i, d
		}
	}
	return best
}

// NRF24BandPreset is a named slice of the 2.4 GHz channel plan.
type NRF24BandPreset struct {
	Name    string
	StartCh int
	EndCh   int
	Note    string
}

// NRF24BandPresets covers the common 2.4 GHz users. nRF24 channel n is
// 2400+n MHz; WiFi 1..14 is 2412..2484 MHz, BLE is 2402..2480 MHz.
var NRF24BandPresets = []NRF24BandPreset{
	{"Full", 0, 125, "2400-2525 MHz"},
	{"WiFi", 12, 84, "2412-2484 MHz"},
	{"WiFi 1-11", 12, 72, "2412-2462 MHz"},
	{"BLE", 2, 80, "2402-2480 MHz"},
	{"Zigbee", 5, 80, "2405-2480 MHz"},
	{"HID", 2, 83, "mice/keyboards"},
	{"ISM", 0, 83, "2400-2483 MHz"},
}

// NRF24BandPresetByIndex returns a preset clamped to the list.
func NRF24BandPresetByIndex(i int) NRF24BandPreset {
	if i < 0 {
		i = 0
	}
	if i >= len(NRF24BandPresets) {
		i = len(NRF24BandPresets) - 1
	}
	return NRF24BandPresets[i]
}

// nRF24 jam modes.
const (
	JamCarrier = iota // constant carrier on one channel
	JamFlood          // no-ACK packet flood, hopping a range
	JamSweep          // carrier hopping across a range
	JamList           // carrier hopping an explicit channel list
	JamWide           // 2 Mbps continuous GFSK wideband noise (REUSE_TX_PL), 2 MHz step

	JamModeCount = 5
)

func JamModeName(mode int) string {
	switch mode {
	case JamFlood:
		return "Packet flood"
	case JamSweep:
		return "Carrier sweep"
	case JamList:
		return "Custom ch"
	case JamWide:
		return "Wideband 2M"
	default:
		return "Carrier (CW)"
	}
}

// nRF24 sweep traversal orders.
const (
	JamOrderUp = iota
	JamOrderPingPong
	JamOrderRandom

	JamOrderCount

	// JamCalAuto selects midpoint VCO coarse calibration automatically.
	JamCalAuto = -1
)

func JamOrderName(order int) string {
	switch order {
	case JamOrderPingPong:
		return "PingPong"
	case JamOrderRandom:
		return "Random"
	default:
		return "Up"
	}
}

// NRF24JamChannelList is the default 5-channel hop sequence (1, 6, 11, 16, ...)
// used by the Custom ch preset to span the 2.4 GHz band cleanly in 5 MHz steps.
var NRF24JamChannelList = []int{
	1, 6, 11, 16, 21, 26, 31, 36, 41, 46,
	51, 56, 61, 66, 71, 76, 81, 86, 91, 96,
	101, 106, 111, 116, 121,
}

// NRF24BLEAdvChannelList holds the three BLE advertising channels (37, 38, 39).
var NRF24BLEAdvChannelList = []int{2, 26, 80}

// NRF24WiFiPeaksChannelList holds non-overlapping WiFi channels 1, 6, 11.
var NRF24WiFiPeaksChannelList = []int{12, 37, 62}

// NRF24JamChannelListBounds returns the lowest and highest channel in
// NRF24JamChannelList.
func NRF24JamChannelListBounds() (int, int) {
	return ChannelSliceBounds(NRF24JamChannelList)
}

// ChannelSliceBounds returns the minimum and maximum clamped channel in list.
func ChannelSliceBounds(list []int) (int, int) {
	if len(list) == 0 {
		return 0, 0
	}
	lo, hi := clampNRFCh(list[0]), clampNRFCh(list[0])
	for _, ch := range list[1:] {
		c := clampNRFCh(ch)
		if c < lo {
			lo = c
		}
		if c > hi {
			hi = c
		}
	}
	return lo, hi
}

// NRF24JamChannels returns the ordered channel sequence a jam mode walks:
// the fixed NRF24JamChannelList for JamList, every 2nd channel for JamWide
// (~2 MHz occupied bandwidth at 2 Mbps), otherwise the inclusive startCh..endCh range.
func NRF24JamChannels(mode, startCh, endCh int) []int {
	step := 1
	if mode == JamWide {
		step = 2
	}
	return BuildNRF24JamSequence(mode, startCh, endCh, step, JamOrderUp, nil)
}

// BuildNRF24JamSequence constructs the ordered channel list for a 2.4 GHz jam
// run with custom start/end, hop step size, traversal order, and optional
// explicit channel list (for JamList).
func BuildNRF24JamSequence(mode, startCh, endCh, step, order int, customList []int) []int {
	var out []int
	if mode == JamList {
		src := customList
		if len(src) == 0 {
			src = NRF24JamChannelList
		}
		out = make([]int, len(src))
		for i, ch := range src {
			out[i] = clampNRFCh(ch)
		}
	} else {
		if endCh < startCh {
			startCh, endCh = endCh, startCh
		}
		startCh = clampNRFCh(startCh)
		endCh = clampNRFCh(endCh)
		if step < 1 {
			step = 1
		}
		if step > 64 {
			step = 64
		}
		out = make([]int, 0, (endCh-startCh)/step+1)
		for ch := startCh; ch <= endCh; ch += step {
			out = append(out, ch)
		}
	}
	if len(out) <= 1 {
		return out
	}
	switch order {
	case JamOrderPingPong:
		if len(out) > 2 {
			tri := make([]int, 0, len(out)*2-2)
			tri = append(tri, out...)
			for i := len(out) - 2; i >= 1; i-- {
				tri = append(tri, out[i])
			}
			return tri
		}
	case JamOrderRandom:
		// Deterministic xorshift32 Fisher-Yates shuffle so spread is repeatable.
		s := uint32(0x9E3779B9)
		for i := len(out) - 1; i > 0; i-- {
			s ^= s << 13
			s ^= s >> 17
			s ^= s << 5
			j := int(s % uint32(i+1))
			out[i], out[j] = out[j], out[i]
		}
	}
	return out
}

func parseOneNRF24Chan(tok string) (int, error) {
	v, err := strconv.Atoi(strings.TrimSpace(tok))
	if err != nil {
		return 0, fmt.Errorf("invalid channel %q", tok)
	}
	if v >= 2400 && v <= 2525 {
		return v - 2400, nil
	}
	if v >= 0 && v <= 125 {
		return v, nil
	}
	return 0, fmt.Errorf("channel %q out of 0-125 / 2400-2525", tok)
}

// ParseChannelListExpr parses comma/space-separated channels and inclusive
// ranges (e.g. "0-5,8,10,50,60,70,80,90" or "2402,2426,2480") into channel
// indices (0..125).
func ParseChannelListExpr(raw string) ([]int, error) {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == ';'
	})
	if len(fields) == 0 {
		return nil, fmt.Errorf("enter channels (e.g. 0-5,8,50)")
	}
	const maxChans = 256
	var out []int
	for _, f := range fields {
		if idx := strings.IndexByte(f, '-'); idx >= 0 {
			step := 1
			hiPart := f[idx+1:]
			if slash := strings.IndexByte(hiPart, '/'); slash >= 0 {
				s, err := strconv.Atoi(strings.TrimSpace(hiPart[slash+1:]))
				if err != nil || s < 1 || s > 125 {
					return nil, fmt.Errorf("invalid range step %q", hiPart[slash+1:])
				}
				step = s
				hiPart = hiPart[:slash]
			}
			lo, err := parseOneNRF24Chan(f[:idx])
			if err != nil {
				return nil, err
			}
			hi, err := parseOneNRF24Chan(hiPart)
			if err != nil {
				return nil, err
			}
			if lo <= hi {
				for ch := lo; ch <= hi; ch += step {
					out = append(out, ch)
					if len(out) > maxChans {
						return nil, fmt.Errorf("too many channels (max %d)", maxChans)
					}
				}
			} else {
				for ch := lo; ch >= hi; ch -= step {
					out = append(out, ch)
					if len(out) > maxChans {
						return nil, fmt.Errorf("too many channels (max %d)", maxChans)
					}
				}
			}
			continue
		}
		ch, err := parseOneNRF24Chan(f)
		if err != nil {
			return nil, err
		}
		out = append(out, ch)
		if len(out) > maxChans {
			return nil, fmt.Errorf("too many channels (max %d)", maxChans)
		}
	}
	return out, nil
}

// FormatChannelListSummary formats a channel list compactly for a single form row.
func FormatChannelListSummary(chans []int) string {
	if len(chans) == 0 {
		return "0 ch"
	}
	if len(chans) == 1 {
		return fmt.Sprintf("1ch %d (%dM)", chans[0], 2400+chans[0])
	}
	if len(chans) <= 4 {
		parts := make([]string, len(chans))
		for i, c := range chans {
			parts[i] = strconv.Itoa(c)
		}
		return fmt.Sprintf("%dch %s", len(chans), strings.Join(parts, ","))
	}
	return fmt.Sprintf("%dch %d,%d..%d", len(chans), chans[0], chans[1], chans[len(chans)-1])
}

// NRF24JamHopOptionsUS lists selectable 2.4 GHz hop dwell intervals in
// microseconds (0 = max speed).
var NRF24JamHopOptionsUS = []int{
	0,
	50,     // 0.05 ms
	100,    // 0.1 ms
	250,    // 0.25 ms
	500,    // 0.5 ms
	1000,   // 1 ms
	2000,   // 2 ms
	5000,   // 5 ms
	10000,  // 10 ms
	25000,  // 25 ms
	50000,  // 50 ms
	100000, // 100 ms
	250000, // 250 ms
	500000, // 500 ms
}

// NRF24JamDefaultHopIdx selects 25 ms in NRF24JamHopOptionsUS.
const NRF24JamDefaultHopIdx = 9

// FormatHopUS formats a microsecond hop interval for UI display.
func FormatHopUS(us int) string {
	if us <= 0 {
		return "0 ms (max)"
	}
	ms := float64(us) / 1000.0
	if us%1000 == 0 {
		return fmt.Sprintf("%d ms", us/1000)
	}
	if us%100 == 0 {
		return fmt.Sprintf("%.1f ms", ms)
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", ms), "0"), ".") + " ms"
}

// ParseHopUSInput parses a hop duration string ("0", "0.1", "0.25ms", "150us",
// "10") into microseconds (0..5_000_000).
func ParseHopUSInput(raw string) (int, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, fmt.Errorf("enter ms (e.g. 0, 0.1, 5) or 150us")
	}
	isUS := false
	if strings.HasSuffix(s, "us") {
		isUS = true
		s = strings.TrimSpace(strings.TrimSuffix(s, "us"))
	} else if strings.HasSuffix(s, "ms") {
		s = strings.TrimSpace(strings.TrimSuffix(s, "ms"))
	}
	val, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0, fmt.Errorf("invalid hop duration %q", raw)
	}
	var us int
	if isUS {
		us = int(math.Round(val))
	} else {
		us = int(math.Round(val * 1000.0))
	}
	if us > 5_000_000 {
		return 0, fmt.Errorf("max hop is 5000 ms")
	}
	return us, nil
}

// NRF24JamPreset is a named jamming target and its default/saved settings.
type NRF24JamPreset struct {
	Name    string `json:"name"`
	StartCh int    `json:"start_ch"`
	EndCh   int    `json:"end_ch"`
	Step    int    `json:"step"`
	Mode    int    `json:"mode"`
	List    []int  `json:"list,omitempty"`
	SpotCh  int    `json:"spot_ch,omitempty"`
	Order   int    `json:"order,omitempty"`
	HopUS   int    `json:"hop_us,omitempty"`
	CalCh   int    `json:"cal_ch,omitempty"`
	Rate    int    `json:"rate,omitempty"`
	Power   int    `json:"power,omitempty"`
	HasOpts bool   `json:"has_opts,omitempty"`
	Note    string `json:"note,omitempty"`
	BuiltIn bool   `json:"-"`
}

func builtInJamPreset(name string, startCh, endCh, step, mode int, list []int, note string) NRF24JamPreset {
	return NRF24JamPreset{
		Name:    name,
		StartCh: startCh,
		EndCh:   endCh,
		Step:    step,
		Mode:    mode,
		List:    list,
		SpotCh:  startCh,
		CalCh:   JamCalAuto,
		HopUS:   -1,
		Note:    note,
		BuiltIn: true,
	}
}

// NRF24JamPresets are the built-in targets exposed in the 2.4GHz jam tab.
var NRF24JamPresets = []NRF24JamPreset{
	builtInJamPreset("HID", 2, 83, 1, JamFlood, nil, "mice/keyboards (nRF24)"),
	builtInJamPreset("WiFi", 12, 84, 1, JamSweep, nil, "WiFi ch 1-14"),
	builtInJamPreset("WiFi 1-11", 12, 72, 1, JamSweep, nil, "WiFi ch 1-11"),
	builtInJamPreset("WiFi 1/6/11", 12, 62, 25, JamList, NRF24WiFiPeaksChannelList, "channels 1, 6, 11"),
	builtInJamPreset("Bluetooth", 2, 80, 1, JamSweep, nil, "BT/BLE 2402-2480"),
	builtInJamPreset("BLE adv", 2, 80, 1, JamList, NRF24BLEAdvChannelList, "ch 37/38/39 (2/26/80)"),
	builtInJamPreset("Zigbee", 5, 80, 5, JamSweep, nil, "5 MHz ch 11-26"),
	builtInJamPreset("Full", 0, 125, 1, JamSweep, nil, "whole 2.4 GHz band"),
	builtInJamPreset("Custom ch", 1, 121, 5, JamList, NRF24JamChannelList, "5-ch hop (1,6,11..)"),
	builtInJamPreset("Custom", 75, 75, 1, JamCarrier, nil, "spot / user defined"),
}

// NRF24JamPresetByIndex returns a jam preset clamped to the list.
func NRF24JamPresetByIndex(i int) NRF24JamPreset {
	if i < 0 {
		i = 0
	}
	if i >= len(NRF24JamPresets) {
		i = len(NRF24JamPresets) - 1
	}
	return NRF24JamPresets[i]
}

// CC1101SweepPreset is a named sub-GHz sweep window.
type CC1101SweepPreset struct {
	Name     string
	StartMHz float64
	EndMHz   float64
	StepMHz  float64
}

// CC1101SweepPresets covers the three CC1101 VCO bands (300-348, 387-464,
// 779-928 MHz) and the common ISM bands.
var CC1101SweepPresets = []CC1101SweepPreset{
	{"Full", 300.0, 928.0, 2.0},
	{"315", 300.0, 348.0, 0.10},
	{"433", 425.0, 445.0, 0.10},
	{"868", 860.0, 880.0, 0.10},
	{"915", 902.0, 928.0, 0.10},
	{"300-348", 300.0, 348.0, 0.25},
	{"387-464", 387.0, 464.0, 0.25},
	{"779-928", 779.0, 928.0, 0.50},
}

// CC1101SweepPresetByIndex returns a sweep preset clamped to the list.
func CC1101SweepPresetByIndex(i int) CC1101SweepPreset {
	if i < 0 {
		i = 0
	}
	if i >= len(CC1101SweepPresets) {
		i = len(CC1101SweepPresets) - 1
	}
	return CC1101SweepPresets[i]
}

// SubGHzFrontend is the physical Hydra RF Sub-GHz SKU. The CC1101 can tune
// wider than this, but the matching network and antenna are band-specific.
type SubGHzFrontend struct {
	SKU        string
	Name       string
	MinMHz     float64
	MaxMHz     float64
	DefaultMHz float64
}

var SubGHzFrontends = []SubGHzFrontend{
	{SKU: "424", Name: "433 MHz", MinMHz: 387, MaxMHz: 464, DefaultMHz: 433.92},
	{SKU: "824", Name: "868 MHz", MinMHz: 860, MaxMHz: 880, DefaultMHz: 868.00},
	{SKU: "924", Name: "915 MHz", MinMHz: 902, MaxMHz: 928, DefaultMHz: 915.00},
}

// SubGHzFrontendBySKU returns the selected front-end, defaulting to 424.
func SubGHzFrontendBySKU(sku string) SubGHzFrontend {
	for _, f := range SubGHzFrontends {
		if f.SKU == sku {
			return f
		}
	}
	return SubGHzFrontends[0]
}

// SubGHzFrontendByIndex cycles through the SKU list.
func SubGHzFrontendByIndex(i int) SubGHzFrontend {
	if i < 0 {
		i = 0
	}
	return SubGHzFrontends[i%len(SubGHzFrontends)]
}

// FreqPresetsForFrontend limits the manual frequency list to the SKU band.
func FreqPresetsForFrontend(sku string) []SubFreqPreset {
	f := SubGHzFrontendBySKU(sku)
	var out []SubFreqPreset
	for _, p := range SubFreqPresets {
		if p.MHz >= f.MinMHz && p.MHz <= f.MaxMHz {
			out = append(out, p)
		}
	}
	// Ensure the SKU's nominal centre is present exactly (not just nearby).
	found := false
	for _, p := range out {
		if p.MHz == f.DefaultMHz {
			found = true
			break
		}
	}
	if !found {
		out = append(out, SubFreqPreset{fmt.Sprintf("%.2f", f.DefaultMHz), f.DefaultMHz, SubPresetOOK650, CCModOOK})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MHz < out[j].MHz })
	return out
}

// SweepPresetsForFrontend limits the spectrum presets to the SKU band. The
// first entry is always a full sweep of the usable band.
func SweepPresetsForFrontend(sku string) []CC1101SweepPreset {
	f := SubGHzFrontendBySKU(sku)
	switch f.SKU {
	case "824":
		return []CC1101SweepPreset{
			{"Full", 860, 880, 0.10},
			{"868 ISM", 863, 870, 0.05},
			{"868 centre", 867.5, 868.5, 0.02},
		}
	case "924":
		return []CC1101SweepPreset{
			{"Full", 902, 928, 0.10},
			{"915 ISM", 914, 916, 0.05},
			{"915 centre", 914.5, 915.5, 0.02},
		}
	default:
		return []CC1101SweepPreset{
			{"Full", 387, 464, 0.5},
			{"433 ISM", 425, 445, 0.10},
			{"433 centre", 433.5, 434.5, 0.02},
		}
	}
}

// NearestFreqPresetIndex finds the closest entry in a band-limited list.
func NearestFreqPresetIndex(presets []SubFreqPreset, mhz float64) int {
	best, bestDiff := 0, 1e9
	for i, p := range presets {
		d := p.MHz - mhz
		if d < 0 {
			d = -d
		}
		if d < bestDiff {
			best, bestDiff = i, d
		}
	}
	return best
}
