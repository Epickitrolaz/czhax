package subghz

import (
	"fmt"
	"sync"
)

// RadioID selects one of the two SPI transceivers on the Hydra RF cap.
type RadioID int

const (
	RadioCC1101 RadioID = iota
	RadioNRF24
)

// Default Cap-Bus GPIO / SPI constants for the M5Stack CardputerZero.
const (
	DefaultSPIDev      = "/dev/spidev0.1"
	DefaultNRF24SPIDev = "/dev/spidev0.2"
	DefaultGPIOChip    = "/dev/gpiochip0"
	DefaultRailLED     = "/sys/class/leds/ext_5v_out/brightness"
	DefaultMuxLED      = "/sys/class/leds/ext_usb_gpio_fun/brightness"

	PinCC1101CS   = 14
	PinCC1101GDO0 = 7
	PinNRF24CS    = 22
	PinNRF24CE    = 23
	pinDisplayCS  = 8

	CC1101SPIHz = 1_000_000
	// The nRF24L01+ is specified to 10 MHz; 8 MHz cut a single register write
	// from 28 us to 8 us on the CM0, which dominates a carrier hop.
	NRF24SPIHz = 8_000_000
)

// collisionBus is optionally implemented by Bus backends that share an SPI
// controller with another kernel driver (e.g., ST7789V display on spi0.0) and
// can report when an ioctl stalled on the shared bus while CS was asserted.
type collisionBus interface {
	ConsumeCollision() bool
}

// batchBus is optionally implemented by Bus backends that can submit several
// independent SPI transfers in a single kernel ioctl (SPI_IOC_MESSAGE(N)).
// A carrier sweep retunes RF_CH once per channel, so batching removes a
// syscall round-trip per hop.
type batchBus interface {
	TransferBatch(radio RadioID, speedHz uint32, txs [][]byte, delayUsecs uint16) error
}

// Bus abstracts the shared Hydra RF SPI bus, software chip selects, CE line,
// and HAT power rail so radio logic can be tested without hardware.
type Bus interface {
	Open() error
	Close() error
	Transfer(radio RadioID, speedHz uint32, tx []byte) ([]byte, error)
	SetCE(high bool) error
}

// ProbeReport summarizes identification of both radios on the Hydra RF cap.
type ProbeReport struct {
	CC1101 CC1101Info
	NRF24  NRF24Info
}

// ProbeAll opens the bus, identifies both radios, and closes the bus cleanly.
func ProbeAll(bus Bus) (ProbeReport, error) {
	var rep ProbeReport
	if err := bus.Open(); err != nil {
		return rep, err
	}
	defer func() { _ = bus.Close() }()

	var errs []error
	cc, err := ProbeCC1101(bus)
	rep.CC1101 = cc
	if err != nil {
		errs = append(errs, fmt.Errorf("cc1101: %w", err))
	}

	nrf, err := ProbeNRF24(bus)
	rep.NRF24 = nrf
	if err != nil {
		errs = append(errs, fmt.Errorf("nrf24: %w", err))
	}

	if len(errs) > 0 {
		return rep, errs[0]
	}
	return rep, nil
}

// MockBus provides an in-memory Bus for unit tests without SPI/GPIO hardware.
type MockBus struct {
	mu      sync.Mutex
	Opened  bool
	CE      bool
	OpenErr error
	OnXfer  func(radio RadioID, speedHz uint32, tx []byte) ([]byte, error)
	OnSetCE func(high bool)
	XferLog []MockXfer
}

type MockXfer struct {
	Radio   RadioID
	SpeedHz uint32
	TX      []byte
}

func (m *MockBus) Open() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.OpenErr != nil {
		return m.OpenErr
	}
	m.Opened = true
	return nil
}

func (m *MockBus) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CE = false
	m.Opened = false
	return nil
}

func (m *MockBus) SetCE(high bool) error {
	m.mu.Lock()
	m.CE = high
	cb := m.OnSetCE
	m.mu.Unlock()
	if cb != nil {
		cb(high)
	}
	return nil
}

func (m *MockBus) Transfer(radio RadioID, speedHz uint32, tx []byte) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]byte, len(tx))
	copy(cp, tx)
	m.XferLog = append(m.XferLog, MockXfer{Radio: radio, SpeedHz: speedHz, TX: cp})
	if m.OnXfer != nil {
		return m.OnXfer(radio, speedHz, tx)
	}
	return make([]byte, len(tx)), nil
}

// ProbeCC1101Radio opens the bus, identifies only the CC1101, and closes it.
func ProbeCC1101Radio(bus Bus) (CC1101Info, error) {
	if err := bus.Open(); err != nil {
		return CC1101Info{}, err
	}
	defer func() { _ = bus.Close() }()
	return ProbeCC1101(bus)
}

// ProbeNRF24Radio opens the bus, identifies only the nRF24L01+, and closes it.
func ProbeNRF24Radio(bus Bus) (NRF24Info, error) {
	if err := bus.Open(); err != nil {
		return NRF24Info{}, err
	}
	defer func() { _ = bus.Close() }()
	return ProbeNRF24(bus)
}
