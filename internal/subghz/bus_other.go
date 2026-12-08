//go:build !linux

package subghz

import "errors"

// LinuxBus is unsupported on non-Linux hosts.
type LinuxBus struct{}

func NewLinuxBus() *LinuxBus { return &LinuxBus{} }

func (b *LinuxBus) Open() error  { return errors.New("subghz hardware requires Linux") }
func (b *LinuxBus) Close() error { return nil }
func (b *LinuxBus) SetCE(bool) error {
	return errors.New("subghz hardware requires Linux")
}
func (b *LinuxBus) Transfer(RadioID, uint32, []byte) ([]byte, error) {
	return nil, errors.New("subghz hardware requires Linux")
}
