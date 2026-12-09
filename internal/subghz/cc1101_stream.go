package subghz

import (
	"context"
	"time"
)

// A sweep averages several RSSI reads per frequency. A single 100 us sample
// varies by >10 dB at the noise floor; four samples at 250 us (1 ms) bring the
// point-to-point correlation of two consecutive sweeps from ~0.4 to ~0.8, and
// the UI EMA below takes it further without another radio pass.
const (
	CC1101SweepSettle  = 250 * time.Microsecond
	CC1101SweepSamples = 4
)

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
	ema := make([]float64, len(freqs))
	seen := make([]bool, len(freqs))
	for i, f := range freqs {
		pts[i] = CC1101SweepPoint{FreqMHz: f, RSSIdBm: -120}
	}

	var probeErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := OpenBusRetry(bus, 15, 100*time.Millisecond); err != nil {
			probeErr = err
			continue
		}
		if _, probeErr = ProbeCC1101(bus); probeErr == nil {
			break
		}
		StopCC1101(bus)
		_ = bus.Close()
		time.Sleep(250 * time.Millisecond)
	}
	if probeErr != nil {
		return probeErr
	}
	defer func() {
		StopCC1101(bus)
		_ = bus.Close()
	}()
	if err := ccStrobe(bus, ccStrobeSRES); err != nil {
		return err
	}
	time.Sleep(5 * time.Millisecond)
	if err := ccWriteReg(bus, ccRegFSCTRL1, 0x06); err != nil {
		return err
	}
	if err := ccWriteReg(bus, ccRegMDMCFG4, 0x30); err != nil { // ~464 kHz wide RX filter
		return err
	}
	if err := ccWriteReg(bus, ccRegMDMCFG2, mod.mdmcfg2Bits()|0x02); err != nil {
		return err
	}

	cycle := 0
	lastEmit := time.Time{}
	emit := func(force bool) {
		if !force && time.Since(lastEmit) < 50*time.Millisecond {
			return
		}
		lastEmit = time.Now()
		onPoints(append([]CC1101SweepPoint(nil), pts...), cycle)
	}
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
			ccWaitIdle(bus)
			if err := ccWriteFreq(bus, CC1101FreqWord(f)); err != nil {
				return err
			}
			if err := ccStrobe(bus, ccStrobeSRX); err != nil {
				return err
			}
			ccWaitRX(bus)
			sum := 0.0
			for sample := 0; sample < CC1101SweepSamples; sample++ {
				spinWait(CC1101SweepSettle)
				raw, err := ccReadReg(bus, ccStatRSSI, true)
				if err != nil {
					return err
				}
				sum += DecodeCC1101RSSI(raw)
			}
			measured := sum / float64(CC1101SweepSamples)
			if !seen[i] {
				ema[i] = measured
				seen[i] = true
			} else {
				ema[i] = 0.7*measured + 0.3*ema[i]
			}
			pts[i].RSSIdBm = ema[i]
			_ = batch // update the chart once per completed sweep, not per point
		}
		emit(true)
		cycle++
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(20 * time.Millisecond):
		}
	}
}
