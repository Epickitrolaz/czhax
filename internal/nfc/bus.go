package nfc

import "fmt"

const (
	DefaultI2CDev       = "/dev/i2c-1"
	DefaultI2CAddr      = 0x28
	DefaultGPIOChip     = "/dev/gpiochip0"
	DefaultGroveRailLED = "/sys/class/leds/grove_5v_out/brightness"
	PinGroveSW          = 4
)

// Bus abstracts register and FIFO I/O for the WS1850S / MFRC522 NFC front end.
type Bus interface {
	Open() error
	Close() error
	ReadReg(reg byte) (byte, error)
	WriteReg(reg, val byte) error
	WriteFIFO(data []byte) error
	ReadFIFO(n int) ([]byte, error)
}

// RxGainPreset describes a selectable receiver gain level in RFCfgReg.
type RxGainPreset struct {
	Label string
	Reg   byte // RFCfgReg value (bits 6:4 = RxGain)
	DB    int
}

// RxGainPresets lists the selectable MFRC522/WS1850S receiver gain settings.
var RxGainPresets = []RxGainPreset{
	{Label: "33 dB", Reg: 0x48, DB: 33},
	{Label: "38 dB", Reg: 0x58, DB: 38},
	{Label: "43 dB", Reg: 0x68, DB: 43},
	{Label: "48 dB", Reg: 0x78, DB: 48},
}

// ChipInfo summarizes a probed NFC front end.
type ChipInfo struct {
	Version byte
	Name    string
	I2CDev  string
	Addr    byte
	RxGain  RxGainPreset
}

// ChipName returns a human-readable silicon name from VersionReg (0x37).
func ChipName(ver byte) string {
	switch ver {
	case 0x15:
		return "WS1850S (RFID2)"
	case 0x91:
		return "MFRC522 v1.0"
	case 0x92:
		return "MFRC522 v2.0"
	case 0x88:
		return "FM17522"
	case 0x12:
		return "FM17522E"
	case 0x00, 0xFF:
		return "Not detected"
	default:
		return fmt.Sprintf("RC522-compat (0x%02X)", ver)
	}
}
