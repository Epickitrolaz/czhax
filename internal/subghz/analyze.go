package subghz

import (
	"fmt"
	"math"
	"strings"

	"github.com/czhax/czhax/internal/subghz/rolling"
)

// SignalAnalysis classifies a captured or saved Sub-GHz waveform/key file and
// identifies rolling-code protocol families without attempting cryptographic
// decryption on encrypted hop frames.
type SignalAnalysis struct {
	Kind           string // Rolling, Fixed, Key, Raw, Short
	Algorithm      string // Human protocol/family name (e.g. "KeeLoq (HCS)")
	IsRolling      bool
	Encoding       string // PWM OOK, Manchester, Somfy RTS, FSK, etc.
	TEUS           int    // Estimated elementary pulse unit in microseconds
	BitCount       int    // Estimated symbol/bit count
	PreamblePulses int    // High-regularity preamble transitions counted
	Detail         string // Compact single-line summary
	DecodeNote     string // Detailed decode or rolling-code status note
}

var rollingProtocolNames = []string{
	"keeloq",
	"nice flor",
	"flors",
	"came atomo",
	"atomo",
	"somfy",
	"faac",
	"slh",
	"secplus",
	"security+",
	"chamberlain",
	"hormann",
	"bisecur",
	"starline",
	"sheriff",
	"alutech",
	"nero",
	"kia",
	"vag",
	"subaru",
}

// AnalyzeSubFile inspects either a parsed Flipper Key file or a RAW_Data
// timing trace and reports rolling-code / encoding identification.
func AnalyzeSubFile(f SubFile) SignalAnalysis {
	if !f.IsRaw() {
		proto := strings.TrimSpace(f.Protocol)
		if fr, ok := RollingFrame(f); ok {
			return analysisFromRolling(fr)
		}
		if proto == "" {
			proto = "Key"
		}
		lower := strings.ToLower(proto)
		rolling := false
		for _, kw := range rollingProtocolNames {
			if strings.Contains(lower, kw) {
				rolling = true
				break
			}
		}
		kind := "Fixed"
		note := "Key data ready"
		if len(f.Key) > 0 {
			note = fmt.Sprintf("Key %X (%d bits)", f.Key, f.Bit)
		}
		if rolling {
			kind = "Rolling"
			note = fmt.Sprintf("%s rolling algorithm; decode not yet supported", proto)
		}
		detail := fmt.Sprintf("%s · %db", proto, f.Bit)
		if f.TE > 0 {
			detail = fmt.Sprintf("%s · %db · TE %dus", proto, f.Bit, f.TE)
		}
		return SignalAnalysis{
			Kind:       kind,
			Algorithm:  proto,
			IsRolling:  rolling,
			Encoding:   "Key",
			TEUS:       f.TE,
			BitCount:   f.Bit,
			Detail:     detail,
			DecodeNote: note,
		}
	}
	return AnalyzeRaw(f.Raw, f.FrequencyMHz(), CCModOOK)
}

// AnalyzeRaw examines signed microsecond pulse timings to estimate modulation
// coding and detect common rolling-code signatures (preamble + frame timing).
func AnalyzeRaw(raw []int32, freqMHz float64, mod CC1101Modulation) SignalAnalysis {
	if fr, ok := rolling.Decode("", raw, freqMHz); ok {
		return analysisFromRolling(fr)
	}
	trimmed := TrimRaw(raw)
	if len(trimmed) < 8 {
		return SignalAnalysis{
			Kind:       "Short",
			Algorithm:  "Short burst",
			Encoding:   mod.String(),
			Detail:     fmt.Sprintf("%d pulses · too short", len(trimmed)),
			DecodeNote: "Need >= 8 pulses to classify",
		}
	}

	// Collect signal pulses (ignore inter-frame silence gaps > 6000 us).
	var highs, lows []int
	var gaps []int
	for _, v := range trimmed {
		if v > 0 {
			highs = append(highs, int(v))
		} else {
			d := -int(v)
			if d > 6000 {
				gaps = append(gaps, d)
			} else {
				lows = append(lows, d)
			}
		}
	}

	if mod != CCModOOK && mod != 0 {
		bits := max(8, len(trimmed)/2)
		rolling := bits >= 48
		algo := fmt.Sprintf("%s telemetry", mod)
		kind := "FSK"
		note := fmt.Sprintf("%s frame (~%d symbols)", mod, bits)
		if rolling {
			kind = "Rolling"
			if freqMHz >= 860 || freqMHz >= 433 && bits >= 56 {
				algo = "FSK Rolling (Hormann/TPMS/Auto)"
			} else {
				algo = "FSK Rolling / Encrypted"
			}
			note = algo + " detected; decoder pending"
		}
		return SignalAnalysis{
			Kind:       kind,
			Algorithm:  algo,
			IsRolling:  rolling,
			Encoding:   mod.String(),
			BitCount:   bits,
			Detail:     fmt.Sprintf("%s · ~%db", algo, bits),
			DecodeNote: note,
		}
	}

	// Count leading uniform preamble cycles (~200-800 us, high/low within 45%).
	preamble := countUniformPreamble(trimmed)
	longWake := findWakePulse(trimmed)
	te := estimateTE(trimmed)

	// Measure how many pulses fall near TE vs ~2*TE vs ~3*TE.
	symPairs := len(trimmed) / 2
	oneTE, twoTE, threeTE := 0, 0, 0
	for _, d := range trimmed {
		ad := d
		if ad < 0 {
			ad = -ad
		}
		if ad > 6000 || te <= 0 {
			continue
		}
		r := float64(ad) / float64(te)
		switch {
		case r >= 0.65 && r <= 1.45:
			oneTE++
		case r > 1.45 && r <= 2.45:
			twoTE++
		case r > 2.45 && r <= 3.7:
			threeTE++
		}
	}
	totClassified := max(1, oneTE+twoTE+threeTE)
	manchesterLike := float64(twoTE)/float64(totClassified) > 0.15 && float64(threeTE)/float64(totClassified) < 0.08 && oneTE > twoTE
	pwm31Like := float64(threeTE)/float64(totClassified) >= 0.25 && oneTE > 0

	// 1) Somfy Telis RTS: ~2400-2700 us wake pulse + 640 us Manchester (1280 us half/full).
	if longWake >= 2200 && longWake <= 2900 && te >= 520 && te <= 780 && symPairs >= 45 {
		return SignalAnalysis{
			Kind:           "Rolling",
			Algorithm:      "Somfy Telis RTS",
			IsRolling:      true,
			Encoding:       "Manchester",
			TEUS:           te,
			BitCount:       56,
			PreamblePulses: preamble,
			Detail:         fmt.Sprintf("Somfy RTS · TE %dus · 56b rolling", te),
			DecodeNote:     "Somfy Telis RTS detected (sync ~2.5ms + Manchester); decoder pending",
		}
	}

	// 2) Nice FloR-S: ~1500 us header pulse + ~350-550 us PWM (~52 bits) + preamble >= 4.
	if longWake >= 1350 && longWake <= 1750 && te >= 350 && te <= 620 && symPairs >= 48 && symPairs <= 80 {
		return SignalAnalysis{
			Kind:           "Rolling",
			Algorithm:      "Nice FloR-S",
			IsRolling:      true,
			Encoding:       "PWM OOK",
			TEUS:           te,
			BitCount:       52,
			PreamblePulses: preamble,
			Detail:         fmt.Sprintf("Nice FloR-S · TE %dus · 52b rolling", te),
			DecodeNote:     "Nice FloR-S rolling algorithm detected; decoder pending",
		}
	}

	// 3) KeeLoq (HCS200/201/300/301): ~11-12 equal 50% preamble cycles (~300-500us) + header gap ~10*TE (~3500-4500us) + 66 PWM bits (1:2 ratio).
	if preamble >= 8 && hasKeeLoqHeader(trimmed, te) && te >= 240 && te <= 560 {
		algorithm := "KeeLoq"
		note := "KeeLoq preamble detected; capture is incomplete"
		if len(highs) >= 50 {
			note = "KeeLoq hopping-code detected; decoder needs a complete 66-bit frame"
		}
		return SignalAnalysis{
			Kind:           "Rolling",
			Algorithm:      algorithm,
			IsRolling:      true,
			Encoding:       "PWM OOK",
			TEUS:           te,
			BitCount:       66,
			PreamblePulses: preamble,
			Detail:         fmt.Sprintf("KeeLoq · TE %dus · 66b rolling", te),
			DecodeNote:     note,
		}
	}

	// 4) FAAC SLH / Manchester 64-bit rolling (>= 10 preamble cycles + Manchester ~250-450 us or ~500-700 us CAME Atomo).
	if manchesterLike && symPairs >= 52 {
		algo := "Manchester Rolling"
		bits := symPairs
		switch {
		case preamble >= 8 && te >= 540 && te <= 720:
			algo = "CAME Atomo"
			bits = 62
		case preamble >= 10 && te >= 220 && te <= 380:
			algo = "FAAC SLH"
			bits = 64
		case freqMHz >= 310 && freqMHz <= 395 && te >= 200 && te <= 550:
			algo = "Security+ / Chamberlain"
		}
		return SignalAnalysis{
			Kind:           "Rolling",
			Algorithm:      algo,
			IsRolling:      true,
			Encoding:       "Manchester",
			TEUS:           te,
			BitCount:       bits,
			PreamblePulses: preamble,
			Detail:         fmt.Sprintf("%s · TE %dus · ~%db", algo, te, bits),
			DecodeNote:     fmt.Sprintf("%s rolling algorithm detected; decoder pending", algo),
		}
	}

	// 5) High-bit-count 2:1 PWM/Manchester rolling bursts (>= 56 data bits).
	estBits := estimateDataBits(trimmed, preamble, len(gaps))
	if estBits >= 56 && preamble >= 6 {
		algo := "Rolling Code (Unidentified)"
		if pwm31Like {
			algo = "Long PWM (Fixed/Rolling)"
		}
		return SignalAnalysis{
			Kind:           "Rolling",
			Algorithm:      algo,
			IsRolling:      true,
			Encoding:       "PWM OOK",
			TEUS:           te,
			BitCount:       estBits,
			PreamblePulses: preamble,
			Detail:         fmt.Sprintf("%s · TE %dus · ~%db", algo, te, estBits),
			DecodeNote:     fmt.Sprintf("%s detected (%d bits); decoder pending", algo, estBits),
		}
	}

	// 6) Fixed code classification (PT2262/Princeton 24-bit, CAME 12/24-bit, Linear 10-bit).
	algo := "OOK / Fixed"
	enc := "PWM OOK"
	if manchesterLike {
		enc = "Manchester"
	}
	switch {
	case pwm31Like && estBits >= 20 && estBits <= 26:
		algo = "Princeton (PT2262)"
	case estBits >= 11 && estBits <= 14 && len(gaps) > 0:
		algo = "CAME 12-bit"
	case estBits >= 22 && estBits <= 26 && preamble == 0:
		algo = "CAME 24-bit"
	case estBits >= 8 && estBits <= 12:
		algo = "Linear / DIP Fixed"
	}
	return SignalAnalysis{
		Kind:           "Fixed",
		Algorithm:      algo,
		IsRolling:      false,
		Encoding:       enc,
		TEUS:           te,
		BitCount:       estBits,
		PreamblePulses: preamble,
		Detail:         fmt.Sprintf("%s · TE %dus · ~%db", algo, te, estBits),
		DecodeNote:     fmt.Sprintf("Fixed code (%s, %s, ~%d bits)", algo, enc, estBits),
	}
}

func analysisFromRolling(f rolling.Frame) SignalAnalysis {
	enc := "PWM OOK"
	info, _ := rolling.Lookup(f.Protocol)
	if info.Encoding != "" {
		enc = info.Encoding
	} else if info.Modulation == "2-FSK" {
		enc = "2-FSK"
	}
	return SignalAnalysis{
		Kind:       "Rolling",
		Algorithm:  f.Protocol,
		IsRolling:  true,
		Encoding:   enc,
		BitCount:   f.Bits,
		Detail:     f.Summary(),
		DecodeNote: strings.ReplaceAll(f.Comment(), "\n", " · "),
	}
}

func countUniformPreamble(raw []int32) int {
	if len(raw) < 6 {
		return 0
	}
	ref := int32(0)
	count := 0
	for _, v := range raw {
		if v < 0 {
			v = -v
		}
		if v < 150 || v > 900 {
			if count >= 6 {
				break
			}
			count = 0
			ref = 0
			continue
		}
		if ref == 0 {
			ref = v
			count = 1
			continue
		}
		diff := v - ref
		if diff < 0 {
			diff = -diff
		}
		if float64(diff) <= float64(ref)*0.40 {
			count++
		} else {
			if count >= 6 {
				break
			}
			count = 1
			ref = v
		}
	}
	if count < 6 {
		return 0
	}
	return count
}

func findWakePulse(raw []int32) int {
	limit := min(12, len(raw))
	best := 0
	for i := 0; i < limit; i++ {
		v := int(raw[i])
		if v < 0 {
			v = -v
		}
		if v >= 1200 && v <= 3500 && v > best {
			best = v
		}
	}
	return best
}

func hasKeeLoqHeader(raw []int32, te int) bool {
	if te <= 0 {
		te = 400
	}
	minGap := max(2400, te*6)
	maxGap := max(5500, te*14)
	limit := min(40, len(raw))
	for i := 4; i < limit; i++ {
		if raw[i] < 0 {
			gap := -int(raw[i])
			if gap >= minGap && gap <= maxGap {
				return true
			}
		}
	}
	return false
}

func estimateTE(raw []int32) int {
	hist := make([]int, 2501)
	for _, d := range raw {
		ad := int(math.Abs(float64(d)))
		if ad >= 150 && ad <= 2500 {
			hist[ad]++
		}
	}
	// Find lowest dense pulse cluster above noise floor (>=150 us).
	bestBin := 0
	bestScore := 0
	for c := 180; c <= 950; c += 20 {
		score := 0
		for k := max(150, c-40); k <= min(2500, c+40); k++ {
			score += hist[k]
		}
		if score > bestScore {
			bestScore = score
			bestBin = c
		}
	}
	if bestBin == 0 {
		return 400
	}
	return bestBin
}

func estimateDataBits(raw []int32, preamblePulses, gaps int) int {
	frames := gaps + 1
	if frames < 1 {
		frames = 1
	}
	dataPulses := len(raw) - preamblePulses
	if dataPulses < 4 {
		dataPulses = len(raw)
	}
	perFramePairs := (dataPulses / frames) / 2
	if perFramePairs < 4 {
		perFramePairs = len(raw) / 2
	}
	return perFramePairs
}
