package subghz

import (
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

	pts, err := SweepCC1101(bus, CC1101SweepBands[0], CCModOOK)
	if err != nil {
		t.Fatalf("SweepCC1101: %v", err)
	}
	t.Logf("CC1101 433 ISM sweep (%d pts): first=%.2fM/%.1fdBm", len(pts), pts[0].FreqMHz, pts[0].RSSIdBm)

	if err := bus.Open(); err != nil {
		t.Fatalf("bus.Open RX: %v", err)
	}
	if err := StartCC1101RX(bus, DefaultCC1101Config()); err != nil {
		_ = bus.Close()
		t.Fatalf("StartCC1101RX: %v", err)
	}
	avg, peak, marc, err := SampleCC1101RSSI(bus, 4)
	StopCC1101(bus)
	_ = bus.Close()
	if err != nil {
		t.Fatalf("SampleCC1101RSSI: %v", err)
	}
	t.Logf("CC1101 RSSI: avg=%.1fdBm peak=%.1fdBm MARC=%s", avg, peak, MARCStr(marc))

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
	}
}
