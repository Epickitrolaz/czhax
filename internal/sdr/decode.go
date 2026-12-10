package sdr

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// DecodeConfig describes one SDR decoder run.
type DecodeConfig struct {
	Mode        DecodeMode
	DeviceIndex int
	GainDB      int // -1 = Auto
	FreqHz      int64
}

// DecodeTool returns the external demodulator the mode depends on.
func DecodeTool(m DecodeMode) string {
	switch m {
	case DecodeAIS:
		return "rtl_ais"
	case DecodeAPRS:
		return "rtl_fm"
	default:
		return "rtl_adsb"
	}
}

// DecodeToolMissingError builds the one-line error shown in the tab.
func DecodeToolMissingError(m DecodeMode) error {
	return fmt.Errorf("%s not installed (run: sudo apt install %s)", DecodeTool(m), decodePackage(m))
}

func decodePackage(m DecodeMode) string {
	switch m {
	case DecodeAIS:
		return "rtl-ais"
	case DecodeAPRS:
		return "rtl-sdr"
	default:
		return "rtl-sdr"
	}
}

// BuildDecodeArgs returns the demodulator command line for a decoder. Tests use
// it to assert the gain/device mapping without touching hardware.
func BuildDecodeArgs(cfg DecodeConfig) (string, []string, error) {
	bin := FindTool(DecodeTool(cfg.Mode))
	if bin == "" {
		return "", nil, DecodeToolMissingError(cfg.Mode)
	}
	dev := strconv.Itoa(max(0, cfg.DeviceIndex))
	gain := cfg.GainDB
	switch cfg.Mode {
	case DecodeADSB:
		args := []string{"-d", dev}
		if gain >= 0 {
			args = append(args, "-g", strconv.FormatFloat(float64(gain), 'f', 1, 64))
		}
		return bin, args, nil
	case DecodeAIS:
		args := []string{"-d", dev}
		if gain >= 0 {
			args = append(args, "-g", strconv.FormatFloat(float64(gain), 'f', 1, 64))
		}
		return bin, args, nil
	case DecodeAPRS:
		freq := cfg.FreqHz
		if freq == 0 {
			freq = DecodeFreqHz(DecodeAPRS)
		}
		args := []string{
			"-d", dev,
			"-f", strconv.FormatInt(freq, 10),
			"-M", "fm",
			"-s", "22050",
			"-A", "fast",
			"-l", "0",
		}
		if gain >= 0 {
			args = append(args, "-g", strconv.Itoa(gain))
		}
		args = append(args, "-")
		return bin, args, nil
	}
	return "", nil, fmt.Errorf("unknown decoder %v", cfg.Mode)
}

// RunDecode starts the external demodulator and streams decoded events until
// ctx is canceled. The shared USB semaphore serialises access with the other
// SDR tabs.
func RunDecode(ctx context.Context, cfg DecodeConfig, onEvent func(DecodeEvent), onStatus func(string)) error {
	bin, args, err := BuildDecodeArgs(cfg)
	if err != nil {
		return err
	}
	release, err := acquireUSB(ctx)
	if err != nil {
		return err
	}
	defer release()

	DetachDVBDriverIfNeeded(DiscoverUSBDevices())

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		return nil
	}
	cmd.WaitDelay = 1500 * time.Millisecond

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s: %w", DecodeTool(cfg.Mode), err)
	}

	var errMu sync.Mutex
	var lastErrLine string
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			errMu.Lock()
			lastErrLine = line
			errMu.Unlock()
			if onStatus != nil && !strings.Contains(strings.ToLower(line), "supported devices") {
				onStatus(line)
			}
		}
	}()

	switch cfg.Mode {
	case DecodeADSB:
		err = runADSBLines(ctx, stdout, onEvent)
	case DecodeAIS:
		err = runAISLines(ctx, stdout, onEvent)
	default:
		err = runAPRSSamples(ctx, stdout, onEvent)
	}

	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if waitErr != nil {
		errMu.Lock()
		msg := lastErrLine
		errMu.Unlock()
		if msg != "" {
			return errors.New(humanizeRTLErr(msg))
		}
		return waitErr
	}
	return nil
}

func runADSBLines(ctx context.Context, r io.Reader, onEvent func(DecodeEvent)) error {
	dec := NewADSBDecoder()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 256*1024)
	for sc.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg, err := ParseADSBHex(sc.Text())
		if err != nil {
			continue
		}
		if ev, ok := dec.Decode(msg); ok && onEvent != nil {
			onEvent(ev)
		}
	}
	return sc.Err()
}

func runAISLines(ctx context.Context, r io.Reader, onEvent func(DecodeEvent)) error {
	dec := NewAISDecoder()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 256*1024)
	for sc.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if ev, ok := dec.DecodeNMEA(sc.Text()); ok && onEvent != nil {
			onEvent(ev)
		}
	}
	return sc.Err()
}

func runAPRSSamples(ctx context.Context, r io.Reader, onEvent func(DecodeEvent)) error {
	demod := NewAFSKDemodulator(22050)
	aprs := APRSDecoder{}
	demod.SetEmitter(func(f AX25Frame) {
		if ev, ok := aprs.Decode(f); ok && onEvent != nil {
			onEvent(ev)
		}
	})
	buf := make([]byte, 8192)
	pcm := make([]int16, 4096)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := r.Read(buf)
		if n > 0 {
			even := n &^ 1
			for i := 0; i < even; i += 2 {
				pcm[i/2] = int16(binary.LittleEndian.Uint16(buf[i : i+2]))
			}
			demod.Feed(pcm[:even/2], nil)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}
