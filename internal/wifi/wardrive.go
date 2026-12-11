package wifi

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ScanNetworksFreq scans a single frequency in MHz. It is the wardriving
// workhorse: one adapter, one channel, no full-scan latency.
func ScanNetworksFreq(iface string, freqMHz int) ([]Network, error) {
	return scanFreqWith(defaultScanner(), iface, freqMHz)
}

func scanFreqWith(s scanner, iface string, freqMHz int) ([]Network, error) {
	iface = strings.TrimSpace(iface)
	if iface == "" {
		return nil, errors.New("missing interface")
	}
	if freqMHz <= 0 {
		return nil, fmt.Errorf("invalid frequency %d", freqMHz)
	}
	out, err := runPrivileged(s, 10*time.Second, "iw", "dev", iface, "scan", "freq", strconv.Itoa(freqMHz))
	if err != nil {
		return nil, fmt.Errorf("iw scan %s@%d: %s", iface, freqMHz, cleanCmdError(out, err))
	}
	nets := parseIWScan(out)
	s.applyActive(nets, iface)
	return nets, nil
}

// PrepareScanIface detaches an adapter from NetworkManager and brings it up so
// iw can drive the channel plan directly. Best effort: a missing nmcli is fine.
func PrepareScanIface(iface string) error {
	iface = strings.TrimSpace(iface)
	if iface == "" {
		return errors.New("missing interface")
	}
	s := defaultScanner()
	if s.hasBin == nil || s.hasBin("nmcli") {
		_, _ = runPrivileged(s, 6*time.Second, "nmcli", "device", "set", iface, "managed", "no")
	}
	if out, err := runPrivileged(s, 6*time.Second, "ip", "link", "set", iface, "up"); err != nil {
		return fmt.Errorf("bring %s up: %s", iface, cleanCmdError(out, err))
	}
	return nil
}

// ReleaseScanIface hands an adapter back to NetworkManager after a survey.
func ReleaseScanIface(iface string) error {
	iface = strings.TrimSpace(iface)
	if iface == "" {
		return nil
	}
	s := defaultScanner()
	if s.hasBin != nil && !s.hasBin("nmcli") {
		return nil
	}
	_, err := runPrivileged(s, 6*time.Second, "nmcli", "device", "set", iface, "managed", "yes")
	return err
}

// WirelessNames lists the wireless interface names visible to the system.
func WirelessNames() []string {
	var names []string
	dirs, err := os.ReadDir("/sys/class/net")
	if err != nil {
		return nil
	}
	for _, entry := range dirs {
		name := entry.Name()
		if name == "lo" {
			continue
		}
		if _, err := os.Stat(filepath.Join("/sys/class/net", name, "phy80211")); err != nil {
			continue
		}
		names = append(names, name)
	}
	return names
}
