package subghz

import (
	"context"
	"fmt"
	"time"
)

// SubJamMode selects the CC1101 interference waveform.
type SubJamMode int

const (
	SubJamCW    SubJamMode = iota // continuous uninterrupted carrier on target frequency
	SubJamNoise                   // wideband high-deviation PRBS noise flood
	SubJamSweep                   // continuous high-duty noise hopping across frequency range
	SubJamBurst                   // periodic full-power interference bursts (HopMS on / HopMS off)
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

// SubJamHopOptions lists selectable hop / burst dwell intervals in ms (0 = max speed).
var SubJamHopOptions = []int{0, 10, 25, 50, 100, 250, 500}

// SubJamRange defines a selectable Sub-GHz jam frequency span inside an SKU band.
type SubJamRange struct {
	Name     string
	StartMHz float64
	EndMHz   float64
	StepMHz  float64
	Note     string
}

// JamRangesForFrontend returns jam frequency presets valid for the selected SKU,
// starting with the user's manual spot frequency.
func JamRangesForFrontend(sku string, spotMHz float64) []SubJamRange {
	f := SubGHzFrontendBySKU(sku)
	if spotMHz < f.MinMHz || spotMHz > f.MaxMHz {
		spotMHz = f.DefaultMHz
	}
	spot := SubJamRange{
		Name:     "Spot",
		StartMHz: spotMHz,
		EndMHz:   spotMHz,
		StepMHz:  0.10,
		Note:     fmt.Sprintf("%.2f MHz", spotMHz),
	}
	switch f.SKU {
	case "824":
		return []SubJamRange{
			spot,
			{Name: "868 ISM", StartMHz: 868.0, EndMHz: 869.8, StepMHz: 0.25, Note: "868.0-869.8M"},
			{Name: "868 SRD", StartMHz: 863.0, EndMHz: 870.0, StepMHz: 0.30, Note: "863-870M"},
			{Name: "Full 824", StartMHz: 860.0, EndMHz: 880.0, StepMHz: 0.40, Note: "860-880M"},
		}
	case "924":
		return []SubJamRange{
			spot,
			{Name: "915 Narrow", StartMHz: 914.0, EndMHz: 916.0, StepMHz: 0.25, Note: "914-916M"},
			{Name: "915 ISM", StartMHz: 902.0, EndMHz: 928.0, StepMHz: 0.40, Note: "902-928M"},
		}
	default:
		return []SubJamRange{
			spot,
			{Name: "433 ISM", StartMHz: 433.05, EndMHz: 434.79, StepMHz: 0.25, Note: "433.05-434.79M"},
			{Name: "433 Wide", StartMHz: 425.0, EndMHz: 445.0, StepMHz: 0.35, Note: "425-445M"},
			{Name: "Full 424", StartMHz: 387.0, EndMHz: 464.0, StepMHz: 0.50, Note: "387-464M"},
		}
	}
}

var jamNoiseBlock = [32]byte{
	0xD3, 0x91, 0xA5, 0x5A, 0xE7, 0x4B, 0x1D, 0x82,
	0x6C, 0xB4, 0x9E, 0x37, 0xF0, 0x0F, 0xCC, 0x33,
	0x79, 0x2E, 0xC5, 0x8A, 0x4D, 0xF3, 0x16, 0x9B,
	0x55, 0xAA, 0x81, 0x7E, 0x3A, 0xC9, 0x62, 0xD4,
}

var jamCWBlock [32]byte

func init() {
	for i := range jamCWBlock {
		jamCWBlock[i] = 0xFF
	}
}

const (
	ccRegMCSM1  = 0x17
	ccPKTInfinite = 0x02 // infinite packet length: keeps transmitting uninterrupted while FIFO is fed
)

// RunCC1101Jam transmits continuous or frequency-hopping interference across
// [startMHz, endMHz] using infinite TXFIFO streaming so there are no inter-packet
// calibration gaps. hopMS sets the dwell time per frequency on BandSweep (and
// pulse width on BurstPulse).
func RunCC1101Jam(
	ctx context.Context,
	bus Bus,
	mod CC1101Modulation,
	powerIdx int,
	mode SubJamMode,
	startMHz, endMHz, stepMHz float64,
	hopMS int,
	onProgress func(cycles int64, curMHz float64),
) error {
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
		stepMHz = 0.25
	}
	if hopMS < 0 {
		hopMS = 0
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

	// Shape bitrate and deviation to the chosen waveform:
	// - CW carrier uses 4.8 kBaud + 2-FSK zero deviation (or OOK 0xFF) so 64 FIFO bytes hold >100ms
	//   of constant uninterrupted carrier at full PATABLE power.
	// - Noise/Sweep/Burst use ~100 kBaud + ~127 kHz FSK deviation for wide RF spectral energy.
	effMod := mod
	mdm4, mdm3, dev := byte(0x2C), byte(0x00), byte(0x64) // ~100 kBaud, ~127 kHz deviation
	block := jamNoiseBlock[:]
	if mode == SubJamCW {
		effMod = CCMod2FSK
		if mod == CCModOOK {
			effMod = CCModOOK
		}
		mdm4, mdm3, dev = 0x37, 0x83, 0x00 // ~4.8 kBaud CW carrier
		block = jamCWBlock[:]
	}

	if err := ccInitRadio(bus, mdm4, mdm3, effMod.mdmcfg2Bits()); err != nil {
		return err
	}
	for _, kv := range [][2]byte{
		{ccRegPKTLEN, 0xFF},
		{ccRegPKTCTRL0, ccPKTInfinite}, // infinite TX: no packet end gaps while refilling FIFO
		{ccRegPKTCTRL1, 0x00},
		{ccRegMCSM1, 0x02}, // TXOFF_MODE = stay in TX (or recover cleanly on underflow)
		{ccRegDEVIATN, dev},
	} {
		if err := ccWriteReg(bus, kv[0], kv[1]); err != nil {
			return err
		}
	}
	if err := ccWriteTXPower(bus, effMod, pwr.Raw); err != nil {
		return err
	}

	freqs := buildJamFreqList(startMHz, endMHz, stepMHz, mode)
	txBurst := make([]byte, 1+len(block))
	txBurst[0] = ccTXFIFO | 0x40
	copy(txBurst[1:], block)

	var cycles int64
	lastF := -1.0
	dwell := time.Duration(hopMS) * time.Millisecond
	refillSleep := 2 * time.Millisecond
	if mode == SubJamCW {
		refillSleep = 10 * time.Millisecond
	}

	inTX := false
	for {
		for _, fMHz := range freqs {
			select {
			case <-ctx.Done():
				return nil
			default:
			}
			if fMHz != lastF || !inTX {
				if inTX {
					if err := ccStrobe(bus, ccStrobeSIDLE); err != nil {
						return err
					}
					ccWaitIdle(bus)
				}
				if err := ccWriteFreq(bus, CC1101FreqWord(fMHz)); err != nil {
					return err
				}
				_ = ccStrobe(bus, ccStrobeSFTX)
				if _, err := bus.Transfer(RadioCC1101, CC1101SPIHz, txBurst); err != nil {
					return err
				}
				if _, err := bus.Transfer(RadioCC1101, CC1101SPIHz, txBurst); err != nil {
					return err
				}
				if err := ccStrobe(bus, ccStrobeSTX); err != nil {
					return err
				}
				lastF = fMHz
				inTX = true
			}

			// Dwell continuously in infinite TX for the full hop interval (or 1 pass at 0ms).
			endAt := time.Now().Add(dwell)
			if mode == SubJamCW && hopMS == 0 {
				endAt = time.Now().Add(25 * time.Millisecond)
			}
			for {
				select {
				case <-ctx.Done():
					return nil
				default:
				}
				marc, err := ccReadReg(bus, ccStatMARCSTATE, true)
				if err != nil {
					return err
				}
				if (marc & 0x1F) == 0x16 { // TXFIFO_UNDERFLOW
					_ = ccStrobe(bus, ccStrobeSFTX)
					if _, err := bus.Transfer(RadioCC1101, CC1101SPIHz, txBurst); err != nil {
						return err
					}
					if err := ccStrobe(bus, ccStrobeSTX); err != nil {
						return err
					}
				} else {
					txb, err := ccReadReg(bus, ccStatTXBYTES, true)
					if err != nil {
						return err
					}
					if int(txb&0x7F) <= 32 {
						if _, err := bus.Transfer(RadioCC1101, CC1101SPIHz, txBurst); err != nil {
							return err
						}
					}
				}
				cycles++
				if onProgress != nil && (cycles == 1 || cycles%10 == 0 || len(freqs) > 1) {
					onProgress(cycles, fMHz)
				}
				if hopMS == 0 && mode == SubJamSweep {
					spinWait(1500 * time.Microsecond)
					break
				}
				if time.Now().After(endAt) {
					break
				}
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(refillSleep):
				}
			}

			if mode == SubJamBurst {
				_ = ccStrobe(bus, ccStrobeSIDLE)
				ccWaitIdle(bus)
				inTX = false
				if hopMS > 0 {
					select {
					case <-ctx.Done():
						return nil
					case <-time.After(dwell):
					}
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
