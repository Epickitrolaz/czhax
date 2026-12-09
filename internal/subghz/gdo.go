//go:build linux

package subghz

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// GPLEV0 is the BCM GPIO level register inside /dev/gpiomem.
const gpiomemLevel0 = 0x34

// GDO0 captures the CC1101 demodulated bit stream from GPIO7. The kernel SPI
// driver owns the pin as spi0 CS1, so the GPIO character device refuses a line
// request; /dev/gpiomem exposes GPLEV0 directly and lets us sample the level
// after pinctrl has parked the pin as a plain input. This is the only userspace
// path that works on the stock Cardputer Zero device tree.
type GDO0 struct {
	file *os.File
	mem  []byte
	mu   sync.Mutex
}

// OpenGDO0 releases GPIO7 from spi0 CS1 and maps the GPIO registers.
func OpenGDO0() (*GDO0, error) {
	if pinctrl, err := exec.LookPath("pinctrl"); err == nil {
		_ = exec.Command(pinctrl, "set", strconv.Itoa(PinCC1101GDO0), "ip", "pn").Run()
	}
	f, err := os.OpenFile("/dev/gpiomem", os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/gpiomem: %w", err)
	}
	mem, err := unix.Mmap(int(f.Fd()), 0, 4096, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("map /dev/gpiomem: %w", err)
	}
	return &GDO0{file: f, mem: mem}, nil
}

// Close unmaps the GPIO registers.
func (g *GDO0) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.mem != nil {
		_ = unix.Munmap(g.mem)
		g.mem = nil
	}
	if g.file != nil {
		_ = g.file.Close()
		g.file = nil
	}
}

// Level reports the current GPIO7 state.
func (g *GDO0) Level() uint32 {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.mem == nil {
		return 0
	}
	return (binary.LittleEndian.Uint32(g.mem[gpiomemLevel0:]) >> PinCC1101GDO0) & 1
}

// CaptureRaw busy-samples GPIO7 for d and returns filtered signed microsecond
// pulses (positive = carrier on). minPulseUS removes the async-serial noise
// floor while keeping every real OOK/2-FSK pulse.
func (g *GDO0) CaptureRaw(d time.Duration, minPulseUS int32, maxEdges int) []int32 {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.mem == nil {
		return nil
	}
	if d <= 0 {
		d = 250 * time.Millisecond
	}
	if minPulseUS <= 0 {
		minPulseUS = 60
	}
	levelReg := g.mem[gpiomemLevel0:]
	start := time.Now()
	threshold := time.Duration(minPulseUS) * time.Microsecond
	lastLevel := (binary.LittleEndian.Uint32(levelReg) >> PinCC1101GDO0) & 1
	changeAt := start
	recorded := false

	edges := make([]GDOEdge, 0, 256)
	for time.Since(start) < d {
		lv := (binary.LittleEndian.Uint32(levelReg) >> PinCC1101GDO0) & 1
		now := time.Now()
		if lv != lastLevel {
			lastLevel = lv
			changeAt = now
			recorded = false
			continue
		}
		// Record a transition only once the pin has been stable for the
		// configured minimum pulse width. This rejects the async-serial noise
		// floor in the capture loop instead of storing hundreds of thousands of
		// glitch edges that would then have to be filtered in RAM.
		if !recorded && now.Sub(changeAt) >= threshold {
			edges = append(edges, GDOEdge{TimeNS: uint64(changeAt.UnixNano()), Rising: lastLevel == 1})
			recorded = true
			if maxEdges > 0 && len(edges) >= maxEdges {
				break
			}
		}
	}
	return TrimRaw(EdgesToRaw(edges))
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// GPIOAvailable reports whether the HAT GPIO character device exists.
func GPIOAvailable() bool {
	_, err := os.Stat(DefaultGPIOChip)
	return err == nil
}

// FilterRaw removes pulses shorter than minUS and merges same-polarity
// neighbours left behind by the removal.
func FilterRaw(raw []int32, minUS int32) []int32 {
	if minUS <= 0 {
		return raw
	}
	out := make([]int32, 0, len(raw))
	for _, v := range raw {
		if abs32(v) < minUS {
			continue
		}
		if n := len(out); n > 0 && (out[n-1] > 0) == (v > 0) {
			out[n-1] += v
			continue
		}
		out = append(out, v)
	}
	return out
}

// ErrGDOUnavailable is returned when /dev/gpiomem is not readable.
var ErrGDOUnavailable = errors.New("GDO0 capture requires /dev/gpiomem")
