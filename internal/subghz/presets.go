package subghz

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
)

func JamModeName(mode int) string {
	switch mode {
	case JamFlood:
		return "Packet flood"
	case JamSweep:
		return "Carrier sweep"
	default:
		return "Carrier (CW)"
	}
}

// NRF24JamPreset is a named jamming target and its default mode.
type NRF24JamPreset struct {
	Name    string
	StartCh int
	EndCh   int
	Mode    int
	Note    string
}

// NRF24JamPresets are the targets exposed in the 2.4GHz jam tab.
var NRF24JamPresets = []NRF24JamPreset{
	{"HID", 2, 83, JamFlood, "mice/keyboards (nRF24)"},
	{"WiFi", 12, 84, JamSweep, "WiFi ch 1-14"},
	{"WiFi 1-11", 12, 72, JamSweep, "non-overlapping peaks"},
	{"Bluetooth", 2, 80, JamSweep, "BT/BLE 2402-2480"},
	{"BLE adv", 2, 80, JamSweep, "advertising channels"},
	{"Zigbee", 5, 80, JamSweep, "Zigbee 2405-2480"},
	{"Full", 0, 125, JamSweep, "whole 2.4 GHz band"},
	{"Custom", 75, 75, JamCarrier, "single channel"},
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

// CC1101SweepPresets covers the whole CC1101 range and the common ISM bands.
var CC1101SweepPresets = []CC1101SweepPreset{
	{"Full", 300.0, 928.0, 2.0},
	{"315", 300.0, 350.0, 0.10},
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
