package subghz

import (
	"context"
	"time"
)

// scanNRF24Pass measures one complete channel pass. It assumes the radio is
// already in RX with CE configured.
func scanNRF24Pass(bus Bus, startCh, endCh, samplesPerCh int) ([]int, error) {
	if samplesPerCh <= 0 {
		samplesPerCh = 16
	}
	out := make([]int, 0, endCh-startCh+1)
	for ch := startCh; ch <= endCh; ch++ {
		if err := bus.SetCE(false); err != nil {
			return nil, err
		}
		if err := nrfWriteReg(bus, nrfRegRFCh, byte(ch)); err != nil {
			return nil, err
		}
		if err := bus.SetCE(true); err != nil {
			return nil, err
		}
		spinWait(250 * time.Microsecond)
		hits := 0
		for s := 0; s < samplesPerCh; s++ {
			rpd, err := nrfReadReg(bus, nrfRegRPD)
			if err != nil {
				return nil, err
			}
			if rpd&1 != 0 {
				hits++
			}
		}
		out = append(out, hits*100/samplesPerCh)
	}
	return out, nil
}

func configureNRF24Scanner(bus Bus) error {
	if _, err := ProbeNRF24(bus); err != nil {
		return err
	}
	_ = nrfCmd(bus, nrfCmdFlushRX)
	_ = nrfWriteReg(bus, nrfRegStatus, 0x70)
	_ = nrfWriteReg(bus, nrfRegFeature, 0x00)
	_ = nrfWriteReg(bus, nrfRegDynpd, 0x00)
	if err := nrfWriteReg(bus, nrfRegEnAA, 0x00); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegRFSetup, 0x0F); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x0F); err != nil { // PWR_UP=1, PRIM_RX=1, CRC on
		return err
	}
	time.Sleep(3 * time.Millisecond)
	return nil
}

// RunNRF24Scan opens the nRF24 once and scans the full channel range. onScan is
// called once per completed pass (never per channel). When repeat is true it
// keeps going until ctx is cancelled, with a short gap between passes.
func RunNRF24Scan(ctx context.Context, bus Bus, startCh, endCh, samplesPerCh int, gap time.Duration, repeat bool, onScan func([]int)) error {
	if startCh < 0 {
		startCh = 0
	}
	if endCh > 125 {
		endCh = 125
	}
	if endCh < startCh {
		endCh = startCh
	}
	if gap <= 0 {
		gap = 200 * time.Millisecond
	}

	var setupErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := OpenBusRetry(bus, 15, 100*time.Millisecond); err != nil {
			setupErr = err
			continue
		}
		if setupErr = configureNRF24Scanner(bus); setupErr == nil {
			break
		}
		_ = bus.SetCE(false)
		_ = nrfWriteReg(bus, nrfRegConfig, 0x08)
		_ = bus.Close()
		time.Sleep(250 * time.Millisecond)
	}
	if setupErr != nil {
		return setupErr
	}
	defer func() {
		_ = bus.SetCE(false)
		_ = nrfWriteReg(bus, nrfRegConfig, 0x08)
		_ = bus.Close()
	}()

	for {
		hits, err := scanNRF24Pass(bus, startCh, endCh, samplesPerCh)
		if err != nil {
			return err
		}
		onScan(hits)
		if !repeat {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(gap):
		}
	}
}
