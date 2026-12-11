//go:build linux

package nfc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	i2cRdwrIOCTL = 0x0707
	i2cMsgRD     = 0x0001

	gpioV2GetLineIOCTL   = 0xc250b407
	gpioV2LineFlagOutput = 0x8
	gpioV2LineAttrOutVal = 0x2
)

type i2cMsg struct {
	addr  uint16
	flags uint16
	len   uint16
	_     uint16
	buf   unsafe.Pointer
}

type i2cRdwrData struct {
	msgs  unsafe.Pointer
	nmsgs uint32
	_     uint32
}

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

// LinuxBus drives the M5Stack RFID2 (WS1850S) over /dev/i2c-1 @ 0x28,
// switching Cardputer Zero's Grove port (GPIO4) to I2C mode and enabling grove_5v_out.
type LinuxBus struct {
	mu          sync.Mutex
	i2cFD       int
	gpioFD      int
	opened      bool
	enabledRail bool

	I2CDev   string
	Addr     byte
	GPIOChip string
	RailLED  string
	GrovePin int
}

// NewLinuxBus returns a Bus configured for the Cardputer Zero side Grove port.
func NewLinuxBus() *LinuxBus {
	return &LinuxBus{
		i2cFD:    -1,
		gpioFD:   -1,
		I2CDev:   DefaultI2CDev,
		Addr:     DefaultI2CAddr,
		GPIOChip: DefaultGPIOChip,
		RailLED:  DefaultGroveRailLED,
		GrovePin: PinGroveSW,
	}
}

func (b *LinuxBus) Open() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.opened {
		return nil
	}

	// 1. Enable Grove 5V rail BEFORE switching GPIO4 to I2C1 so an unpowered
	//    module never clamps SDA1/SCL1 through ESD diodes.
	b.enabledRail = false
	if b.RailLED != "" {
		if raw, err := os.ReadFile(b.RailLED); err == nil {
			cur := strings.TrimSpace(string(raw))
			if cur == "" || cur == "0" {
				if fd, ierr := b.setGroveI2CMode(false); ierr == nil && fd >= 0 {
					_ = unix.Close(fd)
				}
				if err := os.WriteFile(b.RailLED, []byte("255\n"), 0o644); err != nil {
					return fmt.Errorf("enable grove 5V (%s): %w", b.RailLED, err)
				}
				b.enabledRail = true
				time.Sleep(60 * time.Millisecond)
			}
		}
	}

	// 2. Switch GROVE_SW (GPIO4) HIGH so the HY2.0-4P port connects to I2C1 instead of UART.
	gpioFD, err := b.setGroveI2CMode(true)
	if err != nil {
		b.rollbackRail()
		return err
	}
	b.gpioFD = gpioFD
	time.Sleep(15 * time.Millisecond)

	// 3. Open /dev/i2c-1.
	fd, err := unix.Open(b.I2CDev, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		if b.gpioFD >= 0 {
			_ = unix.Close(b.gpioFD)
			b.gpioFD = -1
		}
		b.rollbackRail()
		return fmt.Errorf("open %s: %w", b.I2CDev, err)
	}

	b.i2cFD = fd
	b.opened = true
	return nil
}

func (b *LinuxBus) rollbackRail() {
	if b.enabledRail && b.RailLED != "" {
		// Isolate Grove from I2C1 before cutting 5V so unpowered pins do not load SDA1/SCL1.
		if fd, err := b.setGroveI2CMode(false); err == nil && fd >= 0 {
			_ = unix.Close(fd)
		}
		_ = os.WriteFile(b.RailLED, []byte("0\n"), 0o644)
		b.enabledRail = false
	}
}

// ResetPower safely power-cycles the Grove 5V rail while isolating GPIO4 so a latched
// WS1850S recovers without clamping SDA1/SCL1.
func (b *LinuxBus) ResetPower() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened || b.RailLED == "" {
		return nil
	}
	if b.gpioFD >= 0 {
		_ = unix.Close(b.gpioFD)
		b.gpioFD = -1
	}
	if fd, err := b.setGroveI2CMode(false); err == nil && fd >= 0 {
		_ = unix.Close(fd)
	}
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(b.RailLED, []byte("0\n"), 0o644); err != nil {
		return err
	}
	time.Sleep(80 * time.Millisecond)
	if err := os.WriteFile(b.RailLED, []byte("255\n"), 0o644); err != nil {
		return err
	}
	time.Sleep(80 * time.Millisecond)
	gpioFD, err := b.setGroveI2CMode(true)
	if err != nil {
		return err
	}
	b.gpioFD = gpioFD
	time.Sleep(20 * time.Millisecond)
	return nil
}

func (b *LinuxBus) setGroveI2CMode(enable bool) (int, error) {
	if b.GrovePin < 0 {
		return -1, nil
	}
	val := uint64(0)
	pinctrlLvl := "dl"
	ledVal := "0\n"
	if enable {
		val = 1
		pinctrlLvl = "dh"
		ledVal = "255\n"
	}
	// Prefer the kernel grove_fun LED node if writable (it owns GPIO4 on Cardputer Zero).
	if err := os.WriteFile("/sys/class/leds/grove_fun/brightness", []byte(ledVal), 0o644); err == nil {
		return -1, nil
	}
	if b.GPIOChip != "" {
		if chipFD, err := unix.Open(b.GPIOChip, unix.O_RDONLY|unix.O_CLOEXEC, 0); err == nil {
			var req gpioV2LineRequest
			copy(req.Consumer[:], "czhax-nfc")
			req.Offsets[0] = uint32(b.GrovePin)
			req.NumLines = 1
			req.Config.Flags = gpioV2LineFlagOutput
			req.Config.NumAttrs = 1
			req.Config.Attrs[0].Attr.ID = gpioV2LineAttrOutVal
			req.Config.Attrs[0].Attr.Values = val
			req.Config.Attrs[0].Mask = 1
			_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(chipFD), uintptr(gpioV2GetLineIOCTL), uintptr(unsafe.Pointer(&req)))
			_ = unix.Close(chipFD)
			if errno == 0 {
				return int(req.FD), nil
			}
		}
	}
	if pinctrl, err := exec.LookPath("pinctrl"); err == nil {
		out, err := exec.Command(pinctrl, "set", strconv.Itoa(b.GrovePin), "op", pinctrlLvl).CombinedOutput()
		if err == nil {
			return -1, nil
		}
		return -1, fmt.Errorf("switch GPIO%d to I2C: %v (%s)", b.GrovePin, err, strings.TrimSpace(string(out)))
	}
	return -1, errors.New("could not switch Grove port (GPIO4) to I2C mode")
}

func (b *LinuxBus) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened {
		return nil
	}
	if b.i2cFD >= 0 {
		_ = unix.Close(b.i2cFD)
		b.i2cFD = -1
	}
	if b.gpioFD >= 0 {
		_ = unix.Close(b.gpioFD)
		b.gpioFD = -1
	}
	b.rollbackRail()
	b.opened = false
	return nil
}

func (b *LinuxBus) ReadReg(reg byte) (byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened || b.i2cFD < 0 {
		return 0, errors.New("i2c bus not open")
	}
	tx := [1]byte{reg}
	rx := [1]byte{}
	msgs := [2]i2cMsg{
		{addr: uint16(b.Addr), flags: 0, len: 1, buf: unsafe.Pointer(&tx[0])},
		{addr: uint16(b.Addr), flags: i2cMsgRD, len: 1, buf: unsafe.Pointer(&rx[0])},
	}
	data := i2cRdwrData{msgs: unsafe.Pointer(&msgs[0]), nmsgs: 2}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(b.i2cFD), uintptr(i2cRdwrIOCTL), uintptr(unsafe.Pointer(&data)))
	runtime.KeepAlive(&tx)
	runtime.KeepAlive(&rx)
	runtime.KeepAlive(&msgs)
	if errno != 0 {
		return 0, fmt.Errorf("i2c read reg 0x%02X: %w", reg, errno)
	}
	return rx[0], nil
}

func (b *LinuxBus) WriteReg(reg, val byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened || b.i2cFD < 0 {
		return errors.New("i2c bus not open")
	}
	tx := [2]byte{reg, val}
	msgs := [1]i2cMsg{
		{addr: uint16(b.Addr), flags: 0, len: 2, buf: unsafe.Pointer(&tx[0])},
	}
	data := i2cRdwrData{msgs: unsafe.Pointer(&msgs[0]), nmsgs: 1}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(b.i2cFD), uintptr(i2cRdwrIOCTL), uintptr(unsafe.Pointer(&data)))
	runtime.KeepAlive(&tx)
	runtime.KeepAlive(&msgs)
	if errno != 0 {
		return fmt.Errorf("i2c write reg 0x%02X: %w", reg, errno)
	}
	return nil
}

func (b *LinuxBus) WriteFIFO(payload []byte) error {
	if len(payload) == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened || b.i2cFD < 0 {
		return errors.New("i2c bus not open")
	}
	tx := make([]byte, 1+len(payload))
	tx[0] = regFIFOData
	copy(tx[1:], payload)
	msgs := [1]i2cMsg{
		{addr: uint16(b.Addr), flags: 0, len: uint16(len(tx)), buf: unsafe.Pointer(&tx[0])},
	}
	data := i2cRdwrData{msgs: unsafe.Pointer(&msgs[0]), nmsgs: 1}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(b.i2cFD), uintptr(i2cRdwrIOCTL), uintptr(unsafe.Pointer(&data)))
	runtime.KeepAlive(tx)
	runtime.KeepAlive(&msgs)
	if errno != 0 {
		return fmt.Errorf("i2c write FIFO (%d bytes): %w", len(payload), errno)
	}
	return nil
}

func (b *LinuxBus) ReadFIFO(n int) ([]byte, error) {
	if n <= 0 {
		return nil, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened || b.i2cFD < 0 {
		return nil, errors.New("i2c bus not open")
	}
	tx := [1]byte{regFIFOData}
	rx := make([]byte, n)
	msgs := [2]i2cMsg{
		{addr: uint16(b.Addr), flags: 0, len: 1, buf: unsafe.Pointer(&tx[0])},
		{addr: uint16(b.Addr), flags: i2cMsgRD, len: uint16(n), buf: unsafe.Pointer(&rx[0])},
	}
	data := i2cRdwrData{msgs: unsafe.Pointer(&msgs[0]), nmsgs: 2}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(b.i2cFD), uintptr(i2cRdwrIOCTL), uintptr(unsafe.Pointer(&data)))
	runtime.KeepAlive(&tx)
	runtime.KeepAlive(rx)
	runtime.KeepAlive(&msgs)
	if errno != 0 {
		return nil, fmt.Errorf("i2c read FIFO (%d bytes): %w", n, errno)
	}
	return rx, nil
}
