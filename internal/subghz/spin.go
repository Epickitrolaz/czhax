package subghz

import "time"

// SpinWait is a short busy-wait. Go's timer wheel on the CM0 can round a
// 10-100 us time.Sleep up to the next scheduler tick (~1 ms), which dominates
// every SPI transfer and makes a 315-point sweep take seconds. All waits in
// the SPI hot path use this instead.
func SpinWait(d time.Duration) {
	if d <= 0 {
		return
	}
	end := time.Now().Add(d)
	for time.Now().Before(end) {
	}
}

func spinWait(d time.Duration) { SpinWait(d) }
