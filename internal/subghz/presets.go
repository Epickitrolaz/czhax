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
