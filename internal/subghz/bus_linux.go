//go:build linux

package subghz

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Linux kernel UAPI constants verified against aarch64 <linux/gpio.h> and <linux/spi/spidev.h>.
const (
	gpioV2GetLineIOCTL       = 0xc250b407
	gpioV2LineSetValuesIOCTL = 0xc010b40f
	gpioV2LineFlagOutput     = 0x8
	gpioV2LineAttrIDOutVals  = 0x2

	spiIOCWrMode       = 0x40016b01
	spiIOCWrMaxSpeedHz = 0x40046b04
	spiIOCMessage1     = 0x40206b00
	spiNoCS            = 0x40
)

type gpioV2LineAttribute struct {
	ID      uint32
	Padding uint32
	Values  uint64
}

type gpioV2LineConfigAttribute struct {
	Attr gpioV2LineAttribute
	Mask uint64
}

type gpioV2LineConfig struct {
	Flags    uint64
	NumAttrs uint32
	Padding  [5]uint32
	Attrs    [10]gpioV2LineConfigAttribute
}

type gpioV2LineRequest struct {
	Offsets         [64]uint32
	Consumer        [32]byte
	Config          gpioV2LineConfig
	NumLines        uint32
	EventBufferSize uint32
	Padding         [5]uint32
	FD              int32
}

type gpioV2LineValues struct {
	Bits uint64
	Mask uint64
}

type spiIOCTransfer struct {
	TXBuf       uint64
	RXBuf       uint64
	Len         uint32
	SpeedHz     uint32
	DelayUsecs  uint16
	BitsPerWord uint8
	CSChange    uint8
	TXNBits     uint8
	RXNBits     uint8
	WordDelay   uint8
	Pad         uint8
}

// LinuxBus drives the Hydra RF cap directly via /dev/spidev0.1 (SPI_NO_CS),
// Linux GPIO v2 character device (/dev/gpiochip0), and the HAT power rail LED.
type LinuxBus struct {
	mu       sync.Mutex
	spiFD    int
	gpioFD   int
	opened   bool
	lineBits uint64 // bit 0=CC1101_CS(14), bit 1=NRF24_CS(22), bit 2=NRF24_CE(23)

	// gpiomem is the fast path for CS/CE toggles: a userspace GPIO ioctl costs
	// more than the SPI transfer itself on the CM0, and a sweep toggles CS
	// several times per frequency point.
	memFile *os.File
	mem     []byte

	SPIDev   string
	GPIOChip string
	RailLED  string
	MuxLED   string
}

// NewLinuxBus returns a Bus configured for the CardputerZero Cap-Bus wiring.
func NewLinuxBus() *LinuxBus {
	return &LinuxBus{
		spiFD:    -1,
		gpioFD:   -1,
		SPIDev:   DefaultSPIDev,
		GPIOChip: DefaultGPIOChip,
		RailLED:  DefaultRailLED,
		MuxLED:   DefaultMuxLED,
	}
}

func (b *LinuxBus) Open() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.opened {
		return nil
	}

	// Guard against driving GPIO23 while HAT_SW mux selects USB D+/D-.
	if data, err := os.ReadFile(b.MuxLED); err == nil {
		if strings.TrimSpace(string(data)) != "0" {
			return errors.New("ext_usb_gpio_fun is not 0 (USB mode active); refusing to drive GPIO23")
		}
	}

	if err := setLED(b.RailLED, 255); err != nil {
		return fmt.Errorf("enable HAT rail (%s): %w", b.RailLED, err)
	}
	time.Sleep(250 * time.Millisecond)

	// Best-effort release GPIO7 from spi0 CS1 so CC1101 GDO0 is not driven.
	if pinctrl, err := exec.LookPath("pinctrl"); err == nil {
		_ = exec.Command(pinctrl, "set", strconv.Itoa(PinCC1101GDO0), "ip", "pn").Run()
	}

	chipFD, err := unix.Open(b.GPIOChip, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = setLED(b.RailLED, 0)
		return fmt.Errorf("open %s: %w", b.GPIOChip, err)
	}

	var req gpioV2LineRequest
	req.Offsets[0] = PinCC1101CS
	req.Offsets[1] = PinNRF24CS
	req.Offsets[2] = PinNRF24CE
	copy(req.Consumer[:], "czhax-subghz")
	req.NumLines = 3
	req.Config.Flags = gpioV2LineFlagOutput
	req.Config.NumAttrs = 1
	req.Config.Attrs[0].Attr.ID = gpioV2LineAttrIDOutVals
	// CS lines idle HIGH (bits 0,1 = 1); CE idles LOW (bit 2 = 0).
	req.Config.Attrs[0].Attr.Values = 0x3
	req.Config.Attrs[0].Mask = 0x7

	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(chipFD), uintptr(gpioV2GetLineIOCTL), uintptr(unsafe.Pointer(&req)))
	_ = unix.Close(chipFD)
	if errno != 0 {
		_ = setLED(b.RailLED, 0)
		return fmt.Errorf("request GPIOs 14,22,23: %w", errno)
	}
	b.gpioFD = int(req.FD)
	b.lineBits = 0x3
	// Optional direct register path for CS/CE. The kernel line request above
	// still reserves and configures the pins; gpiomem only avoids the per-
	// transfer LINE_SET_VALUES ioctl.
	if f, err := os.OpenFile("/dev/gpiomem", os.O_RDWR, 0); err == nil {
		if mem, err := unix.Mmap(int(f.Fd()), 0, 4096, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED); err == nil {
			b.memFile = f
			b.mem = mem
			_ = b.writeLines(0x3)
		} else {
			_ = f.Close()
		}
	}

	spiFD, err := unix.Open(b.SPIDev, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = unix.Close(b.gpioFD)
		b.gpioFD = -1
		_ = setLED(b.RailLED, 0)
		return fmt.Errorf("open %s: %w", b.SPIDev, err)
	}

	mode := uint8(spiNoCS)
	_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(spiFD), uintptr(spiIOCWrMode), uintptr(unsafe.Pointer(&mode)))
	if errno != 0 {
		_ = unix.Close(spiFD)
		_ = unix.Close(b.gpioFD)
		b.gpioFD = -1
		_ = setLED(b.RailLED, 0)
		return fmt.Errorf("set SPI_NO_CS on %s: %w", b.SPIDev, errno)
	}

	b.spiFD = spiFD
	b.opened = true
	return nil
}

func (b *LinuxBus) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened {
		return nil
	}
	if b.gpioFD >= 0 {
		// Force CS lines high, CE low before releasing.
		_ = b.writeLines(0x3)
	}
	// Drop the HAT rail *before* releasing the GPIO lines. A follow-up Open can
	// only acquire the lines after this Close finishes; setting the rail last
	// would let the new sweep power up and then be turned off by the old Close.
	_ = setLED(b.RailLED, 0)
	if b.gpioFD >= 0 {
		_ = unix.Close(b.gpioFD)
		b.gpioFD = -1
	}
	if b.mem != nil {
		_ = unix.Munmap(b.mem)
		b.mem = nil
	}
	if b.memFile != nil {
		_ = b.memFile.Close()
		b.memFile = nil
	}
	if b.spiFD >= 0 {
		_ = unix.Close(b.spiFD)
		b.spiFD = -1
	}
	b.opened = false
	return nil
}

func (b *LinuxBus) writeLines(bits uint64) error {
	if b.mem != nil {
		// GPSET0/GPCLR0 are write-1-to-act registers; writing only the selected
		// pins leaves every other GPIO untouched.
		var set, clr uint32
		for bit, pin := range []uint{PinCC1101CS, PinNRF24CS, PinNRF24CE} {
			if bits&(1<<bit) != 0 {
				set |= 1 << pin
			} else {
				clr |= 1 << pin
			}
		}
		if set != 0 {
			binary.LittleEndian.PutUint32(b.mem[0x1C:], set)
		}
		if clr != 0 {
			binary.LittleEndian.PutUint32(b.mem[0x28:], clr)
		}
		b.lineBits = bits
		return nil
	}
	vals := gpioV2LineValues{Bits: bits, Mask: 0x7}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(b.gpioFD), uintptr(gpioV2LineSetValuesIOCTL), uintptr(unsafe.Pointer(&vals)))
	if errno != 0 {
		return errno
	}
	b.lineBits = bits
	return nil
}

func (b *LinuxBus) SetCE(high bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened {
		return errors.New("subghz bus not open")
	}
	bits := b.lineBits &^ 0x4
	if high {
		bits |= 0x4
	}
	return b.writeLines(bits)
}

func (b *LinuxBus) Transfer(radio RadioID, speedHz uint32, tx []byte) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened {
		return nil, errors.New("subghz bus not open")
	}
	if len(tx) == 0 {
		return nil, nil
	}
	if speedHz == 0 {
		if radio == RadioCC1101 {
			speedHz = CC1101SPIHz
		} else {
			speedHz = NRF24SPIHz
		}
	}

	rx := make([]byte, len(tx))
	csMask := uint64(0x1) // bit 0 = CC1101_CS
	if radio == RadioNRF24 {
		csMask = 0x2 // bit 1 = NRF24_CS
	}

	// Assert selected CS low while keeping the other CS high and preserving CE.
	asserted := (b.lineBits | 0x3) &^ csMask
	if err := b.writeLines(asserted); err != nil {
		return nil, fmt.Errorf("assert CS: %w", err)
	}
	spinWait(2 * time.Microsecond)

	tr := spiIOCTransfer{
		TXBuf:       uint64(uintptr(unsafe.Pointer(&tx[0]))),
		RXBuf:       uint64(uintptr(unsafe.Pointer(&rx[0]))),
		Len:         uint32(len(tx)),
		SpeedHz:     speedHz,
		BitsPerWord: 8,
	}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(b.spiFD), uintptr(spiIOCMessage1), uintptr(unsafe.Pointer(&tr)))

	// Always deassert CSn after every transaction to end access cleanly.
	deassertErr := b.writeLines(b.lineBits | 0x3)
	spinWait(2 * time.Microsecond)

	if errno != 0 {
		return nil, fmt.Errorf("spi transfer: %w", errno)
	}
	if deassertErr != nil {
		return nil, fmt.Errorf("deassert CS: %w", deassertErr)
	}
	return rx, nil
}

func setLED(path string, val int) error {
	return os.WriteFile(path, []byte(strconv.Itoa(val)), 0o644)
}
