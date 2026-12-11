//go:build !linux

package nfc

import "errors"

type LinuxBus struct {
	I2CDev   string
	Addr     byte
	GPIOChip string
	RailLED  string
	GrovePin int
}

func NewLinuxBus() *LinuxBus {
	return &LinuxBus{
		I2CDev:   DefaultI2CDev,
		Addr:     DefaultI2CAddr,
		GPIOChip: DefaultGPIOChip,
		RailLED:  DefaultGroveRailLED,
		GrovePin: PinGroveSW,
	}
}

func (b *LinuxBus) Open() error                    { return errors.New("NFC hardware requires Linux") }
func (b *LinuxBus) Close() error                   { return nil }
func (b *LinuxBus) ReadReg(byte) (byte, error)     { return 0, errors.New("NFC hardware requires Linux") }
func (b *LinuxBus) WriteReg(byte, byte) error      { return errors.New("NFC hardware requires Linux") }
func (b *LinuxBus) WriteFIFO([]byte) error         { return errors.New("NFC hardware requires Linux") }
func (b *LinuxBus) ReadFIFO(int) ([]byte, error)   { return nil, errors.New("NFC hardware requires Linux") }
