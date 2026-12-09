//go:build !linux

package subghz

import (
	"errors"
	"time"
)

// GDO0 is a stub on non-Linux platforms.
type GDO0 struct{}

// OpenGDO0 is unsupported outside Linux.
func OpenGDO0() (*GDO0, error) {
	return nil, errors.New("GDO0 capture requires Linux")
}

// Close releases the event line.
func (g *GDO0) Close() {}

// Level always returns 0 outside Linux.
func (g *GDO0) Level() uint32 { return 0 }

// CaptureRaw is unsupported outside Linux.
func (g *GDO0) CaptureRaw(_ time.Duration, _ int32, _ int) []int32 { return nil }

// GPIOAvailable is false outside Linux.
func GPIOAvailable() bool { return false }
