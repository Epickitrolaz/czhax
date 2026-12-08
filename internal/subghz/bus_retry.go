package subghz

import "time"

// OpenBusRetry retries Bus.Open while another short-lived command is still
// releasing the shared Hydra RF SPI/GPIO lines. A cancelled capture closes the
// bus asynchronously, so an immediate follow-up action can otherwise see EBUSY.
func OpenBusRetry(bus Bus, attempts int, delay time.Duration) error {
	if attempts < 1 {
		attempts = 1
	}
	var err error
	for i := 0; i < attempts; i++ {
		if err = bus.Open(); err == nil {
			return nil
		}
		if i+1 < attempts {
			time.Sleep(delay)
		}
	}
	return err
}
