package subghz

import (
	"fmt"
	"math"
	"os"
	"testing"
)

func TestCC1101FreqWordAndDecode(t *testing.T) {
	fw := CC1101FreqWord(433.50)
	if fw != [3]byte{0x10, 0xAC, 0x4F} {
		t.Fatalf("433.50 MHz word = %#v, want [0x10, 0xAC, 0x4F]", fw)
	}
	gotMHz := CC1101WordToMHz(fw[0], fw[1], fw[2])
	if math.Abs(gotMHz-433.50) > 0.01 {
		t.Fatalf("roundtrip MHz = %.4f, want ~433.50", gotMHz)
	}

	if got := DecodeCC1101RSSI(0xC6); math.Abs(got-(-103.0)) > 0.1 {
		t.Fatalf("DecodeCC1101RSSI(0xC6) = %.1f, want -103.0", got)
	}
}

func TestProbeAllMockBus(t *testing.T) {
	rfCh := byte(0x02)
	bus := &MockBus{
		OnXfer: func(radio RadioID, _ uint32, tx []byte) ([]byte, error) {
			rx := make([]byte, len(tx))
			if radio == RadioCC1101 {
				switch tx[0] {
				case 0xC0 | ccStatPARTNUM:
					rx[1] = 0x00
				case 0xC0 | ccStatVERSION:
					rx[1] = 0x14
				case 0xC0 | ccStatMARCSTATE:
					rx[1] = 0x01
				case 0x80 | ccRegFREQ2:
					rx[1] = 0x1E
				case 0x80 | ccRegFREQ1:
					rx[1] = 0xC4
				case 0x80 | ccRegFREQ0:
					rx[1] = 0xEC
				case 0x80 | ccRegPKTCTRL1:
					rx[1] = 0x04
				case 0x80 | ccRegPKTCTRL0:
					rx[1] = 0x45
				}
				return rx, nil
			}
			cmd := tx[0]
			if cmd >= 0x20 && cmd <= 0x3D {
				reg := cmd & 0x1F
				if reg == nrfRegRFCh {
					rfCh = tx[1]
				}
				rx[0] = 0x0E
				return rx, nil
			}
			switch cmd {
			case nrfRegRXAddrP0:
				copy(rx[1:], []byte{0xE7, 0xE7, 0xE7, 0xE7, 0xE7})
			case nrfRegConfig:
				rx[1] = 0x08
			case nrfRegEnAA:
				rx[1] = 0x3F
			case nrfRegRFCh:
				rx[1] = rfCh
			case nrfRegRFSetup:
				rx[1] = 0x0F
			case nrfRegStatus:
				rx[1] = 0x0E
			case nrfRegFIFOStatus:
				rx[1] = 0x11
			}
			return rx, nil
		},
	}

	rep, err := ProbeAll(bus)
	if err != nil {
		t.Fatalf("ProbeAll failed: %v", err)
	}
	if !rep.CC1101.Present || rep.CC1101.Version != 0x14 {
		t.Fatalf("unexpected CC1101 info: %+v", rep.CC1101)
	}
	if !rep.NRF24.Present || rep.NRF24.AddrP0 != [5]byte{0xE7, 0xE7, 0xE7, 0xE7, 0xE7} {
		t.Fatalf("unexpected nRF24 info: %+v", rep.NRF24)
	}
	if bus.Opened {
		t.Fatalf("expected bus to be closed after ProbeAll")
	}
}

func TestSendNRF24AndCC1101MockBus(t *testing.T) {
	rfCh := byte(0x02)
	txQueued := false
	status := byte(0x0E)

	var bus *MockBus
	bus = &MockBus{
		OnSetCE: func(high bool) {
			if high && txQueued {
				status = 0x2E
				txQueued = false
			}
		},
		OnXfer: func(radio RadioID, _ uint32, tx []byte) ([]byte, error) {
			rx := make([]byte, len(tx))
			if radio == RadioCC1101 {
				switch tx[0] {
				case 0xC0 | ccStatVERSION:
					rx[1] = 0x14
				case 0xC0 | ccStatTXBYTES:
					if txQueued {
						rx[1] = 0
					} else {
						rx[1] = 8
					}
				case ccStrobeSTX:
					txQueued = true
				case 0xC0 | ccStatMARCSTATE:
					rx[1] = 0x01
				}
				return rx, nil
			}
			cmd := tx[0]
			switch {
			case cmd == nrfCmdWTXPayload:
				txQueued = true
			case cmd >= 0x20 && cmd <= 0x3D:
				if cmd&0x1F == nrfRegRFCh {
					rfCh = tx[1]
				}
			case cmd == nrfRegRXAddrP0:
				copy(rx[1:], []byte{0xE7, 0xE7, 0xE7, 0xE7, 0xE7})
			case cmd == nrfRegConfig:
				rx[1] = 0x0E
			case cmd == nrfRegEnAA:
				rx[1] = 0x00
			case cmd == nrfRegRFCh:
				rx[1] = rfCh
			case cmd == nrfRegStatus:
				rx[1] = status
			case cmd == nrfRegFIFOStatus:
				if txQueued {
					rx[1] = 0x01
				} else {
					rx[1] = 0x11
				}
			}
			return rx, nil
		},
	}

	nrfRes, err := SendNRF24Packet(bus, DefaultNRF24Config(), []byte{1, 2, 3, 4, 5, 6, 7, 8})
	if err != nil {
		t.Fatalf("SendNRF24Packet failed: %v", err)
	}
	if nrfRes.FIFOPre != 0x01 || nrfRes.FIFOPost != 0x11 || !nrfRes.TXDone {
		t.Fatalf("unexpected nRF24 TX result: %+v", nrfRes)
	}

	txQueued = false
	ccRes, err := SendCC1101TestPacket(bus, DefaultCC1101Config(), []byte{1, 2, 3, 4, 5, 6, 7, 8})
	if err != nil {
		t.Fatalf("SendCC1101TestPacket failed: %v", err)
	}
	if ccRes.PreBytes != 8 || ccRes.PostBytes != 0 {
		t.Fatalf("unexpected CC1101 TX result: %+v", ccRes)
	}
}

func TestHardwareLive(t *testing.T) {
	if os.Getenv("CZHAX_HW_TEST") != "1" {
		t.Skip("set CZHAX_HW_TEST=1 on CardputerZero hardware to run")
	}
	bus := NewLinuxBus()
	rep, err := ProbeAll(bus)
	if err != nil {
		t.Fatalf("ProbeAll: %v", err)
	}
	t.Logf("ProbeAll OK: CC1101 PART=0x%02X VER=0x%02X, NRF24 Addr=%X CFG=0x%02X",
		rep.CC1101.PartNum, rep.CC1101.Version, rep.NRF24.AddrP0, rep.NRF24.Config)

	hits, err := ScanNRF24Channels(bus, 0, 20, 8)
	if err != nil {
		t.Fatalf("ScanNRF24Channels: %v", err)
	}
	t.Logf("nRF24 RPD ch 0..20: %v", hits)

	pts, err := SweepCC1101RangeDetailed(bus, 433.00, 434.80, 0.10, CCModOOK, CC1101SweepSettle, CC1101SweepSamples)
	if err != nil {
		t.Fatalf("SweepCC1101RangeDetailed: %v", err)
	}
	peakPt := pts[0]
	for _, pt := range pts {
		if pt.RSSIdBm > peakPt.RSSIdBm {
			peakPt = pt
		}
	}
	t.Logf("CC1101 433 ISM sweep (%d pts): first=%.2fM/%.1fdBm peak=%.2fM/%.1fdBm", len(pts), pts[0].FreqMHz, pts[0].RSSIdBm, peakPt.FreqMHz, peakPt.RSSIdBm)

	for _, b := range []struct {
		name             string
		lo, hi, step     float64
	}{
		{"300-348", 300, 348, 4},
		{"387-464", 387, 464, 4},
		{"779-928", 779, 928, 10},
	} {
		bpts, err := SweepCC1101RangeDetailed(bus, b.lo, b.hi, b.step, CCModOOK, CC1101SweepSettle, CC1101SweepSamples)
		if err != nil {
			t.Fatalf("Sweep %s: %v", b.name, err)
		}
		var minDB, maxDB float64
		minDB, maxDB = bpts[0].RSSIdBm, bpts[0].RSSIdBm
		var samples []string
		for i, pt := range bpts {
			if pt.RSSIdBm < minDB {
				minDB = pt.RSSIdBm
			}
			if pt.RSSIdBm > maxDB {
				maxDB = pt.RSSIdBm
			}
			if i == 0 || i == len(bpts)/2 || i == len(bpts)-1 {
				samples = append(samples, fmt.Sprintf("%.0fM:%.1f", pt.FreqMHz, pt.RSSIdBm))
			}
		}
		t.Logf("Band %s (%d pts): min=%.1f max=%.1f edges=%v", b.name, len(bpts), minDB, maxDB, samples)
	}

	if err := bus.Open(); err != nil {
		t.Fatalf("bus.Open RX: %v", err)
	}
	cfg := DefaultCC1101Config()
	cfg.FreqMHz = 433.92
	if err := StartCC1101RX(bus, cfg); err != nil {
		_ = bus.Close()
		t.Fatalf("StartCC1101RX: %v", err)
	}
	avg, peak, marc, err := SampleCC1101RSSI(bus, 4)
	if err != nil {
		StopCC1101(bus)
		_ = bus.Close()
		t.Fatalf("SampleCC1101RSSI: %v", err)
	}
	t.Logf("CC1101 RX 433.92MHz: avg=%.1fdBm peak=%.1fdBm MARC=%s", avg, peak, MARCStr(marc))

	if err := StartCC1101AsyncRX(bus, cfg); err != nil {
		StopCC1101(bus)
		_ = bus.Close()
		t.Fatalf("StartCC1101AsyncRX: %v", err)
	}
	asyncAvg, asyncPeak, asyncMarc, err := SampleCC1101RSSI(bus, 4)
	StopCC1101(bus)
	_ = bus.Close()
	if err != nil {
		t.Fatalf("SampleCC1101RSSI async: %v", err)
	}
	t.Logf("CC1101 AsyncRX 433.92MHz: avg=%.1fdBm peak=%.1fdBm MARC=%s", asyncAvg, asyncPeak, MARCStr(asyncMarc))

	if os.Getenv("CZHAX_HW_TX") == "1" {
		nrfRes, err := SendNRF24Packet(bus, DefaultNRF24Config(), []byte{0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5})
		if err != nil {
			t.Fatalf("SendNRF24Packet: %v", err)
		}
		t.Logf("nRF24 TX: %+v", nrfRes)
		if !nrfRes.TXDone || nrfRes.FIFOPost != 0x11 {
			t.Fatalf("expected TXDone & empty FIFO, got %+v", nrfRes)
		}

		ccRes, err := SendCC1101TestPacket(bus, DefaultCC1101Config(), []byte{0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5})
		if err != nil {
			t.Fatalf("SendCC1101TestPacket: %v", err)
		}
		t.Logf("CC1101 TX: %+v", ccRes)
		if ccRes.PreBytes != 8 || ccRes.PostBytes != 0 {
			t.Fatalf("expected TXBYTES 8->0, got %+v", ccRes)
		}

		rawCfg := DefaultCC1101Config()
		rawCfg.FreqMHz = 433.92
		rawRes, err := SendCC1101Raw(bus, rawCfg, []int32{500, -500, 500, -500, 1000, -500, 500, -1000})
		if err != nil {
			t.Fatalf("SendCC1101Raw: %v", err)
		}
		t.Logf("CC1101 Raw TX (433.92 MHz): %+v", rawRes)
		if rawRes.PreBytes == 0 || rawRes.PostBytes != 0 {
			t.Fatalf("expected raw TXBYTES >0->0, got %+v", rawRes)
		}
	}
}
