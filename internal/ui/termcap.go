package ui

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// TermCaps describes the active terminal's pixel and color capabilities.
type TermCaps struct {
	Sixel     bool
	TrueColor bool
	CellW     int
	CellH     int
}

const (
	defaultCellW = 6
	defaultCellH = 12
)

// DetectTermCaps inspects the environment, window pixel dimensions, and (when on
// a non-fbcon TTY) Primary Device Attributes to detect TrueColor, Sixel, and cell size.
func DetectTermCaps() TermCaps {
	caps := TermCaps{
		CellW: defaultCellW,
		CellH: defaultCellH,
	}

	termEnv := strings.ToLower(strings.TrimSpace(os.Getenv("TERM")))
	colorTerm := strings.ToLower(strings.TrimSpace(os.Getenv("COLORTERM")))
	termProg := strings.ToLower(strings.TrimSpace(os.Getenv("TERM_PROGRAM")))

	if colorTerm == "truecolor" || colorTerm == "24bit" ||
		strings.HasPrefix(termEnv, "foot") ||
		strings.HasPrefix(termEnv, "xterm-256color") ||
		strings.HasPrefix(termEnv, "xterm-direct") ||
		strings.HasPrefix(termEnv, "kitty") ||
		termEnv == "wezterm" || termEnv == "alacritty" || termEnv == "ghostty" || termEnv == "contour" {
		caps.TrueColor = true
	}

	caps.RefreshCellSize(0, 0)

	switch strings.ToLower(strings.TrimSpace(os.Getenv("CZHAX_SIXEL"))) {
	case "1", "true", "yes":
		caps.Sixel = true
		caps.TrueColor = true
		return caps
	case "0", "false", "no":
		caps.Sixel = false
		return caps
	}

	if termEnv == "linux" {
		// Kernel fbcon VT does not support Sixel or 24-bit color.
		caps.Sixel = false
		caps.TrueColor = false
		return caps
	}

	if strings.HasPrefix(termEnv, "foot") ||
		strings.HasPrefix(termEnv, "mlterm") ||
		strings.HasPrefix(termEnv, "yaft") ||
		termEnv == "wezterm" || termEnv == "contour" || termEnv == "xterm-sixel" ||
		strings.Contains(termProg, "wezterm") || strings.Contains(termProg, "iterm") ||
		strings.Contains(termProg, "mintty") || strings.Contains(termProg, "contour") {
		caps.Sixel = true
		return caps
	}

	if os.Getenv("TMUX") == "" && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		if da1, ok := queryDA1(int(os.Stdin.Fd()), int(os.Stdout.Fd()), 50*time.Millisecond); ok {
			caps.Sixel = da1SupportsSixel(da1)
		}
	}

	return caps
}

// RefreshCellSize updates CellW and CellH from TIOCGWINSZ pixel dimensions when
// available, preserving sensible defaults when running without a pixel PTY.
func (c *TermCaps) RefreshCellSize(cols, rows int) {
	if c.CellW <= 0 {
		c.CellW = defaultCellW
	}
	if c.CellH <= 0 {
		c.CellH = defaultCellH
	}
	fd := int(os.Stdout.Fd())
	if !term.IsTerminal(fd) {
		return
	}
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil || ws == nil {
		return
	}
	cc := int(ws.Col)
	rr := int(ws.Row)
	if cols > 0 {
		cc = cols
	}
	if rows > 0 {
		rr = rows
	}
	if cc <= 0 || rr <= 0 || ws.Xpixel == 0 || ws.Ypixel == 0 {
		return
	}
	cw := int(ws.Xpixel) / cc
	ch := int(ws.Ypixel) / rr
	if cw >= 3 && cw <= 32 {
		c.CellW = cw
	}
	if ch >= 6 && ch <= 64 {
		c.CellH = ch
	}
}

func queryDA1(inFD, outFD int, timeout time.Duration) (string, bool) {
	oldState, err := term.MakeRaw(inFD)
	if err != nil {
		return "", false
	}
	defer func() {
		_ = term.Restore(inFD, oldState)
	}()

	if _, err := unix.Write(outFD, []byte("\x1b[c")); err != nil {
		return "", false
	}

	deadline := time.Now().Add(timeout)
	var out bytes.Buffer
	buf := make([]byte, 128)
	pfd := []unix.PollFd{{Fd: int32(inFD), Events: unix.POLLIN}}

	for time.Now().Before(deadline) {
		rem := int(time.Until(deadline).Milliseconds())
		if rem < 1 {
			rem = 1
		}
		n, err := unix.Poll(pfd, rem)
		if err != nil || n <= 0 || (pfd[0].Revents&unix.POLLIN) == 0 {
			break
		}
		nr, rerr := unix.Read(inFD, buf)
		if nr > 0 {
			out.Write(buf[:nr])
			if bytes.ContainsRune(buf[:nr], 'c') {
				break
			}
		}
		if rerr != nil {
			break
		}
	}
	s := out.String()
	return s, strings.Contains(s, "\x1b[?") && strings.Contains(s, "c")
}

// da1SupportsSixel checks whether a VT Primary Device Attributes response
// (e.g. "\x1b[?62;4;22c") advertises extension 4 (Sixel graphics).
func da1SupportsSixel(resp string) bool {
	start := strings.Index(resp, "\x1b[?")
	if start < 0 {
		return false
	}
	body := resp[start+3:]
	end := strings.IndexByte(body, 'c')
	if end < 0 {
		return false
	}
	for _, part := range strings.Split(body[:end], ";") {
		if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && n == 4 {
			return true
		}
	}
	return false
}
