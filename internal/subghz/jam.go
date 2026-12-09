package subghz

import (
	"context"
	"fmt"
	"time"
)

// SubJamMode selects the CC1101 interference waveform.
type SubJamMode int

const (
	SubJamCW    SubJamMode = iota // continuous carrier on target frequency
	SubJamNoise                   // pseudorandom packet/noise flood on target freq
	SubJamSweep                   // fast carrier hopping across frequency range
	SubJamBurst                   // periodic high-duty jamming bursts
	SubJamCount
)

func SubJamModeName(mode SubJamMode) string {
	switch mode {
	case SubJamNoise:
		return "Noise flood"
	case SubJamSweep:
		return "Band sweep"
	case SubJamBurst:
		return "Burst pulse"
	default:
		return "CW carrier"
	}
}

// SubJamRange defines a selectable Sub-GHz jam frequency span inside an SKU band.
type SubJamRange struct {
	Name     string
	StartMHz float64
	EndMHz   float64
	StepMHz  float64
	Note     string
}

// JamRangesForFrontend returns jam frequency presets valid for the selected SKU,
// starting with the user's spot/cursor frequency.
func JamRangesForFrontend(sku string, spotMHz float64) []SubJamRange {
	f := SubGHzFrontendBySKU(sku)
	if spotMHz < f.MinMHz || spotMHz > f.MaxMHz {
		spotMHz = f.DefaultMHz
	}
	spot := SubJamRange{
		Name:     fmt.Sprintf("%.2f MHz", spotMHz),
		StartMHz: spotMHz,
		EndMHz:   spotMHz,
		StepMHz:  0.10,
		Note:     "Spot target",
	}
	switch f.SKU {
	case "824":
		return []SubJamRange{
			spot,
			{Name: "868 ISM", StartMHz: 868.0, EndMHz: 869.8, StepMHz: 0.20, Note: "868.0-869.8 MHz"},
			{Name: "868 SRD", StartMHz: 863.0, EndMHz: 870.0, StepMHz: 0.25, Note: "863-870 MHz"},
			{Name: "Full 824", StartMHz: 860.0, EndMHz: 880.0, StepMHz: 0.50, Note: "860-880 MHz"},
		}
	case "924":
		return []SubJamRange{
			spot,
			{Name: "915 Narrow", StartMHz: 914.0, EndMHz: 916.0, StepMHz: 0.20, Note: "914-916 MHz"},
			{Name: "915 ISM", StartMHz: 902.0, EndMHz: 928.0, StepMHz: 0.50, Note: "902-928 MHz"},
		}
	default:
		return []SubJamRange{
			spot,
			{Name: "433 ISM", StartMHz: 433.05, EndMHz: 434.79, StepMHz: 0.20, Note: "433.05-434.79 MHz"},
			{Name: "433 Wide", StartMHz: 425.0, EndMHz: 445.0, StepMHz: 0.50, Note: "425-445 MHz"},
			{Name: "Full 424", StartMHz: 387.0, EndMHz: 464.0, StepMHz: 1.00, Note: "387-464 MHz"},
		}
	}
}

var jamNoisePayload = []byte{
	0xAA, 0x55, 0xF0, 0x0F, 0xCC, 0x33, 0x99, 0x66,
	0xA5, 0x5A, 0xD3, 0x91, 0xE7, 0x4B, 0x1D, 0x82,
	0xFF, 0x00, 0xAB, 0xCD, 0xEF, 0x12, 0x34, 0x56,
	0x78, 0x9A, 0xBC, 0xDE, 0xF1, 0x23, 0x45, 0x67,
}

var jamCWPayload = []byte{
	0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF,
	0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF,
	0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF,
	0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF,
}

// RunCC1101Jam transmits interference frames across [startMHz, endMHz] until
// ctx is cancelled, always shutting down and freeing the SPI bus on exit.
func RunCC1101Jam(ctx context.Context, bus Bus, mod CC1101Modulation, powerIdx int, mode SubJamMode, startMHz, endMHz, stepMHz float64, onProgress func(cycles int64, curMHz float64)) error {
	if endMHz < startMHz {
		startMHz, endMHz = endMHz, startMHz
	}
	if startMHz < 300 {
		startMHz = 300
	}
	if endMHz > 928 {
		endMHz = 928
	}
	if stepMHz <= 0 {
		stepMHz = 0.20
	}
	if powerIdx < 0 || powerIdx >= len(CC1101PowerPresets) {
		powerIdx = 0
	}
	pwr := CC1101PowerPresets[powerIdx]

	if err := OpenBusRetry(bus, 15, 100*time.Millisecond); err != nil {
		return err
	}
	defer func() {
		StopCC1101(bus)
		_ = bus.Close()
	}()

	if _, err := ProbeCC1101(bus); err != nil {
		return err
	}
	if err := ccStrobe(bus, ccStrobeSRES); err != nil {
		return err
	}
	time.Sleep(5 * time.Millisecond)

	// ~50 kBaud TX rate, 540 kHz channel filter, fixed-packet 32 bytes for fast FIFO bursts.
	if err := ccInitRadio(bus, 0x3A, 0xF8, mod.mdmcfg2Bits()); err != nil {
		return err
	}
	for _, kv := range [][2]byte{
		{ccRegPKTLEN, byte(len(jamCWPayload))},
		{ccRegPKTCTRL0, 0x00}, // fixed length, no CRC, raw bits out
		{ccRegPKTCTRL1, 0x00},
		{ccRegDEVIATN, 0x47}, // ~47 kHz FSK deviation when not OOK
	} {
		if err := ccWriteReg(bus, kv[0], kv[1]); err != nil {
			return err
		}
	}
	if err := ccWriteTXPower(bus, mod, pwr.Raw); err != nil {
		return err
	}

	freqs := buildJamFreqList(startMHz, endMHz, stepMHz, mode)
	payload := jamCWPayload
	switch mode {
	case SubJamNoise:
		payload = jamNoisePayload
	case SubJamBurst:
		payload = []byte{0xFF, 0xFF, 0xFF, 0xFF, 0x00, 0x00, 0xFF, 0xFF, 0xFF, 0xFF, 0x00, 0x00, 0xFF, 0xFF, 0xFF, 0xFF}
		_ = ccWriteReg(bus, ccRegPKTLEN, byte(len(payload)))
	}

	txBuf := make([]byte, 1+len(payload))
	txBuf[0] = ccTXFIFO | 0x40
	copy(txBuf[1:], payload)

	var cycles int64
	lastF := -1.0
	for {
		for _, fMHz := range freqs {
			select {
			case <-ctx.Done():
				return nil
			default:
			}
			if fMHz != lastF {
				if err := ccStrobe(bus, ccStrobeSIDLE); err != nil {
					return err
				}
				ccWaitIdle(bus)
				if err := ccWriteFreq(bus, CC1101FreqWord(fMHz)); err != nil {
					return err
				}
				lastF = fMHz
			}
			_ = ccStrobe(bus, ccStrobeSFTX)
			if _, err := bus.Transfer(RadioCC1101, CC1101SPIHz, txBuf); err != nil {
				return err
			}
			if err := ccStrobe(bus, ccStrobeSTX); err != nil {
				return err
			}
			time.Sleep(6 * time.Millisecond)
			_ = ccStrobe(bus, ccStrobeSIDLE)
			cycles++
			if onProgress != nil && (cycles == 1 || cycles%10 == 0 || len(freqs) > 1) {
				onProgress(cycles, fMHz)
			}
			if mode == SubJamBurst {
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(14 * time.Millisecond):
				}
			}
		}
	}
}

func buildJamFreqList(startMHz, endMHz, stepMHz float64, mode SubJamMode) []float64 {
	if mode != SubJamSweep || endMHz <= startMHz+1e-6 {
		return []float64{(startMHz + endMHz) / 2}
	}
	var out []float64
	for f := startMHz; f <= endMHz+stepMHz*0.25; f += stepMHz {
		freq := f
		if freq > endMHz {
			freq = endMHz
		}
		out = append(out, freq)
		if freq >= endMHz {
			break
		}
	}
	if len(out) == 0 {
		return []float64{(startMHz + endMHz) / 2}
	}
	return out
}
