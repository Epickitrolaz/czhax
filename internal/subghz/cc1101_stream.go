package subghz

import (
	"context"
	"time"
)

// CC1101SweepDwell is the RSSI settle time per frequency. The CC1101 needs a
// few milliseconds after SRX for the RSSI register to reflect the new channel;
// 2 ms keeps a 300-928 MHz sweep under ~2 s on the CM0.
const CC1101SweepDwell = 2 * time.Millisecond

// RunCC1101Sweep continuously sweeps preset until ctx is cancelled, calling
// onPoints with the full (persistent) spectrum after every batch. The point
// slice is reused between cycles, so the UI never has to clear and redraw an
// empty chart. Set batch<=0 for a default of 16 points.
func RunCC1101Sweep(ctx context.Context, bus Bus, preset CC1101SweepPreset, mod CC1101Modulation, batch int, onPoints func([]CC1101SweepPoint, int)) error {
	if batch <= 0 {
		batch = 16
	}
	step := preset.StepMHz
	if step <= 0 {
		step = 0.1
	}
	start := preset.StartMHz
	end := preset.EndMHz
	if start < 300 {
		start = 300
	}
	if end > 928 {
		end = 928
	}
	if end < start {
		end = start
	}
	var freqs []float64
	for f := start; f <= end+step*0.25; f += step {
		freqs = append(freqs, f)
	}
	if len(freqs) == 0 {
		freqs = []float64{start}
	}
	pts := make([]CC1101SweepPoint, len(freqs))
	for i, f := range freqs {
		pts[i] = CC1101SweepPoint{FreqMHz: f, RSSIdBm: -120}
	}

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
	if err := ccWriteReg(bus, ccRegFSCTRL1, 0x06); err != nil {
		return err
	}
	if err := ccWriteReg(bus, ccRegMDMCFG2, mod.mdmcfg2Bits()|0x02); err != nil {
		return err
	}

	cycle := 0
	for {
		for i, f := range freqs {
			select {
			case <-ctx.Done():
				return nil
			default:
			}
			if err := ccStrobe(bus, ccStrobeSIDLE); err != nil {
				return err
			}
			fw := CC1101FreqWord(f)
			if err := ccWriteReg(bus, ccRegFREQ2, fw[0]); err != nil {
				return err
			}
			if err := ccWriteReg(bus, ccRegFREQ1, fw[1]); err != nil {
				return err
			}
			if err := ccWriteReg(bus, ccRegFREQ0, fw[2]); err != nil {
				return err
			}
			if err := ccStrobe(bus, ccStrobeSRX); err != nil {
				return err
			}
			time.Sleep(CC1101SweepDwell)
			raw, err := ccReadReg(bus, ccStatRSSI, true)
			if err != nil {
				return err
			}
			pts[i].RSSIdBm = DecodeCC1101RSSI(raw)
			if (i+1)%batch == 0 {
				onPoints(append([]CC1101SweepPoint(nil), pts...), cycle)
			}
		}
		onPoints(append([]CC1101SweepPoint(nil), pts...), cycle)
		cycle++
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(20 * time.Millisecond):
		}
	}
}
