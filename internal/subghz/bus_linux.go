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

// LinuxBus drives the Hydra RF cap via /dev/spidev0.1 (CC1101) and either
// kernel-managed /dev/spidev0.2 (when czhax-hydra-rf.dtbo is loaded) or
// SPI_NO_CS with GPIO v2 lines (/dev/gpiochip0), plus the HAT power rail LED.
type LinuxBus struct {
	mu       sync.Mutex
	spiFD    int
	nrfSPIFD int
	gpioFD   int
	kernelCS bool
	opened   bool
	collided bool
	lineBits uint64 // SPI_NO_CS: bit 0=CC1101_CS(14), bit 1=NRF24_CS(22), bit 2=NRF24_CE(23); kernelCS: bit 0=NRF24_CE(23)

	// gpiomem is the fast path for CS/CE toggles: a userspace GPIO ioctl costs
	// more than the SPI transfer itself on the CM0, and a sweep toggles CS
	// several times per frequency point.
	memFile *os.File
	mem     []byte

	SPIDev      string
	NRF24SPIDev string
	GPIOChip    string
	RailLED     string
	MuxLED      string
}

// NewLinuxBus returns a Bus configured for the CardputerZero Cap-Bus wiring.
func NewLinuxBus() *LinuxBus {
	return &LinuxBus{
		spiFD:       -1,
		nrfSPIFD:    -1,
		gpioFD:      -1,
		SPIDev:      DefaultSPIDev,
		NRF24SPIDev: DefaultNRF24SPIDev,
		GPIOChip:    DefaultGPIOChip,
		RailLED:     DefaultRailLED,
		MuxLED:      DefaultMuxLED,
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

	// If czhax-hydra-rf.dtbo is loaded (/dev/spidev0.2 exists), let the kernel
	// spi0 driver own GPIO14 (spidev0.1) and GPIO22 (spidev0.2) atomically under
	// the spi0 bus lock so ST7789V display transfers on spi0.0 can never overlap.
	kernelCS := false
	if b.NRF24SPIDev != "" {
		if _, err := os.Stat(b.NRF24SPIDev); err == nil {
			kernelCS = true
		}
	}

	chipFD, err := unix.Open(b.GPIOChip, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = setLED(b.RailLED, 0)
		return fmt.Errorf("open %s: %w", b.GPIOChip, err)
	}

	var req gpioV2LineRequest
	copy(req.Consumer[:], "czhax-subghz")
	req.Config.Flags = gpioV2LineFlagOutput
	req.Config.NumAttrs = 1
	req.Config.Attrs[0].Attr.ID = gpioV2LineAttrIDOutVals
	if kernelCS {
		req.Offsets[0] = PinNRF24CE
		req.NumLines = 1
		req.Config.Attrs[0].Attr.Values = 0x0
		req.Config.Attrs[0].Mask = 0x1
	} else {
		req.Offsets[0] = PinCC1101CS
		req.Offsets[1] = PinNRF24CS
		req.Offsets[2] = PinNRF24CE
		req.NumLines = 3
		// CS lines idle HIGH (bits 0,1 = 1); CE idles LOW (bit 2 = 0).
		req.Config.Attrs[0].Attr.Values = 0x3
		req.Config.Attrs[0].Mask = 0x7
	}

	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(chipFD), uintptr(gpioV2GetLineIOCTL), uintptr(unsafe.Pointer(&req)))
	_ = unix.Close(chipFD)
	if errno != 0 {
		_ = setLED(b.RailLED, 0)
		return fmt.Errorf("request Hydra RF GPIOs: %w", errno)
	}
	b.gpioFD = int(req.FD)
	b.kernelCS = kernelCS
	if kernelCS {
		b.lineBits = 0x0
	} else {
		b.lineBits = 0x3
	}
	// Optional direct register path for CS/CE. The kernel line request above
	// still reserves and configures the pins; gpiomem only avoids the per-
	// transfer LINE_SET_VALUES ioctl.
	if f, err := os.OpenFile("/dev/gpiomem", os.O_RDWR, 0); err == nil {
		if mem, err := unix.Mmap(int(f.Fd()), 0, 4096, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED); err == nil {
			b.memFile = f
			b.mem = mem
			_ = b.writeLines(b.lineBits)
		} else {
			_ = f.Close()
		}
	}

	spiFD, err := unix.Open(b.SPIDev, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		b.releaseMapping()
		_ = unix.Close(b.gpioFD)
		b.gpioFD = -1
		_ = setLED(b.RailLED, 0)
		return fmt.Errorf("open %s: %w", b.SPIDev, err)
	}

	mode := uint8(0)
	if !kernelCS {
		mode = spiNoCS
	}
	_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(spiFD), uintptr(spiIOCWrMode), uintptr(unsafe.Pointer(&mode)))
	if errno != 0 {
		_ = unix.Close(spiFD)
		b.releaseMapping()
		_ = unix.Close(b.gpioFD)
		b.gpioFD = -1
		_ = setLED(b.RailLED, 0)
		return fmt.Errorf("set SPI mode on %s: %w", b.SPIDev, errno)
	}

	nrfSPIFD := -1
	if kernelCS {
		nrfSPIFD, err = unix.Open(b.NRF24SPIDev, unix.O_RDWR|unix.O_CLOEXEC, 0)
		if err != nil {
			_ = unix.Close(spiFD)
			b.releaseMapping()
			_ = unix.Close(b.gpioFD)
			b.gpioFD = -1
			_ = setLED(b.RailLED, 0)
			return fmt.Errorf("open %s: %w", b.NRF24SPIDev, err)
		}
		mode0 := uint8(0)
		_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(nrfSPIFD), uintptr(spiIOCWrMode), uintptr(unsafe.Pointer(&mode0)))
		if errno != 0 {
			_ = unix.Close(nrfSPIFD)
			_ = unix.Close(spiFD)
			b.releaseMapping()
			_ = unix.Close(b.gpioFD)
			b.gpioFD = -1
			_ = setLED(b.RailLED, 0)
			return fmt.Errorf("set SPI mode on %s: %w", b.NRF24SPIDev, errno)
		}
	}

	b.spiFD = spiFD
	b.nrfSPIFD = nrfSPIFD
	b.opened = true
	b.collided = false
	return nil
}

// ConsumeCollision reports whether a prior SPI transfer stalled waiting on
// the shared spi0 controller (indicating a display SPI frame overlapped CS),
// clearing the flag.
func (b *LinuxBus) ConsumeCollision() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.collided
	b.collided = false
	return c
}

// waitDisplayIdle waits until spi0 CS0 (the ST7789V display) has been inactive
// (HIGH) continuously for 80 us so we do not assert radio CS into an ongoing
// display SPI transfer.
func (b *LinuxBus) waitDisplayIdle() {
	if b.mem == nil {
		return
	}
	deadline := time.Now().Add(50 * time.Millisecond)
	idleSince := time.Time{}
	for time.Now().Before(deadline) {
		gplev := binary.LittleEndian.Uint32(b.mem[0x34:])
		if (gplev>>pinDisplayCS)&1 == 1 {
			if idleSince.IsZero() {
				idleSince = time.Now()
			} else if time.Since(idleSince) >= 80*time.Microsecond {
				return
			}
		} else {
			idleSince = time.Time{}
		}
		spinWait(15 * time.Microsecond)
	}
}

func (b *LinuxBus) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened {
		return nil
	}
	if b.gpioFD >= 0 {
		// Force CS lines high, CE low before releasing.
		if b.kernelCS {
			_ = b.writeLines(0x0)
		} else {
			_ = b.writeLines(0x3)
		}
	}
	// Drop the HAT rail *before* releasing the GPIO lines. A follow-up Open can
	// only acquire the lines after this Close finishes; setting the rail last
	// would let the new sweep power up and then be turned off by the old Close.
	_ = setLED(b.RailLED, 0)
	if b.gpioFD >= 0 {
		_ = unix.Close(b.gpioFD)
		b.gpioFD = -1
	}
	b.releaseMapping()
	if b.nrfSPIFD >= 0 {
		_ = unix.Close(b.nrfSPIFD)
		b.nrfSPIFD = -1
	}
	if b.spiFD >= 0 {
		_ = unix.Close(b.spiFD)
		b.spiFD = -1
	}
	b.kernelCS = false
	b.opened = false
	return nil
}

func (b *LinuxBus) releaseMapping() {
	if b.mem != nil {
		_ = unix.Munmap(b.mem)
		b.mem = nil
	}
	if b.memFile != nil {
		_ = b.memFile.Close()
		b.memFile = nil
	}
}

func (b *LinuxBus) writeLines(bits uint64) error {
	if b.kernelCS {
		if b.mem != nil {
			if bits&0x1 != 0 {
				binary.LittleEndian.PutUint32(b.mem[0x1C:], 1<<PinNRF24CE)
			} else {
				binary.LittleEndian.PutUint32(b.mem[0x28:], 1<<PinNRF24CE)
			}
			b.lineBits = bits & 0x1
			return nil
		}
		vals := gpioV2LineValues{Bits: bits & 0x1, Mask: 0x1}
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(b.gpioFD), uintptr(gpioV2LineSetValuesIOCTL), uintptr(unsafe.Pointer(&vals)))
		if errno != 0 {
			return errno
		}
		b.lineBits = bits & 0x1
		return nil
	}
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
	if b.kernelCS {
		var bits uint64
		if high {
			bits = 0x1
		}
		return b.writeLines(bits)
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
	return b.transferLocked(radio, speedHz, tx)
}

// TransferBatch submits independent transfers in one SPI_IOC_MESSAGE(N) ioctl
// when the kernel owns the chip select (spidev0.x). Each transfer gets its own
// CS frame (CSChange between messages), which is what a register write needs.
// delayUsecs is applied after each transfer by the SPI core. On the software
// chip-select path the transfers are issued one at a time.
func (b *LinuxBus) TransferBatch(radio RadioID, speedHz uint32, txs [][]byte, delayUsecs uint16) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened {
		return errors.New("subghz bus not open")
	}
	if len(txs) == 0 {
		return nil
	}
	if speedHz == 0 {
		if radio == RadioCC1101 {
			speedHz = CC1101SPIHz
		} else {
			speedHz = NRF24SPIHz
		}
	}
	if !b.kernelCS {
		for _, tx := range txs {
			if _, err := b.transferLocked(radio, speedHz, tx); err != nil {
				return err
			}
			if delayUsecs > 0 {
				spinWait(time.Duration(delayUsecs) * time.Microsecond)
			}
		}
		return nil
	}

	fd := b.spiFD
	if radio == RadioNRF24 {
		fd = b.nrfSPIFD
	}
	totalLen := 0
	for _, tx := range txs {
		if len(tx) == 0 {
			return errors.New("spi batch transfer: empty message")
		}
		totalLen += len(tx)
	}
	bufs := make([]spiIOCTransfer, len(txs))
	rxBuf := make([]byte, totalLen)
	rxOff := 0
	for i, tx := range txs {
		cs := uint8(1)
		if i == len(txs)-1 {
			cs = 0
		}
		bufs[i] = spiIOCTransfer{
			TXBuf:       uint64(uintptr(unsafe.Pointer(&tx[0]))),
			RXBuf:       uint64(uintptr(unsafe.Pointer(&rxBuf[rxOff]))),
			Len:         uint32(len(tx)),
			SpeedHz:     speedHz,
			DelayUsecs:  delayUsecs,
			BitsPerWord: 8,
			CSChange:    cs,
		}
		rxOff += len(tx)
	}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), spiIOCMessageN(len(bufs)), uintptr(unsafe.Pointer(&bufs[0])))
	if errno != 0 {
		return fmt.Errorf("spi batch transfer: %w", errno)
	}
	return nil
}

// spiIOCMessageN returns the SPI_IOC_MESSAGE(n) ioctl request number:
// _IOW('k', 0, char[n*sizeof(spi_ioc_transfer)]).
func spiIOCMessageN(n int) uintptr {
	return 0x40000000 | 0x6b00 | uintptr(n*int(unsafe.Sizeof(spiIOCTransfer{})))<<16
}

func (b *LinuxBus) transferLocked(radio RadioID, speedHz uint32, tx []byte) ([]byte, error) {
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
	if b.kernelCS {
		fd := b.spiFD
		if radio == RadioNRF24 {
			fd = b.nrfSPIFD
		}
		tr := spiIOCTransfer{
			TXBuf:       uint64(uintptr(unsafe.Pointer(&tx[0]))),
			RXBuf:       uint64(uintptr(unsafe.Pointer(&rx[0]))),
			Len:         uint32(len(tx)),
			SpeedHz:     speedHz,
			BitsPerWord: 8,
		}
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(spiIOCMessage1), uintptr(unsafe.Pointer(&tr)))
		if errno != 0 {
			return nil, fmt.Errorf("spi transfer: %w", errno)
		}
		return rx, nil
	}

	csMask := uint64(0x1) // bit 0 = CC1101_CS
	if radio == RadioNRF24 {
		csMask = 0x2 // bit 1 = NRF24_CS
	}

	// Wait for any active spi0.0 display transfer to finish before pulling a
	// radio CS line low.
	b.waitDisplayIdle()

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
	t0 := time.Now()
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(b.spiFD), uintptr(spiIOCMessage1), uintptr(unsafe.Pointer(&tr)))
	elapsed := time.Since(t0)

	// Always deassert CSn after every transaction to end access cleanly.
	deassertErr := b.writeLines(b.lineBits | 0x3)
	spinWait(2 * time.Microsecond)

	maxExpected := time.Duration(len(tx))*8*time.Second/time.Duration(speedHz) + 400*time.Microsecond
	if elapsed > maxExpected {
		b.collided = true
	}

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
