package subghz

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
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

	if err := bus.Open(); err != nil {
		t.Fatalf("bus.Open nRF24 RX: %v", err)
	}
	if err := StartNRF24RX(bus, DefaultNRF24Config()); err != nil {
		_ = bus.Close()
		t.Fatalf("StartNRF24RX: %v", err)
	}
	_, rxRPD, err := PollNRF24RX(bus, DefaultNRF24Config())
	StopNRF24(bus)
	_ = bus.Close()
	if err != nil {
		t.Fatalf("PollNRF24RX: %v", err)
	}
	t.Logf("nRF24 StartNRF24RX/PollNRF24RX ch75 OK (rpd=%d)", rxRPD)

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
		name         string
		lo, hi, step float64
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
		for _, rate := range []NRF24Rate{NRFRate1Mbps, NRFRate2Mbps, NRFRate250kbps} {
			ncfg := DefaultNRF24Config()
			ncfg.Rate = rate
			nrfRes, err := SendNRF24Packet(bus, ncfg, []byte{0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5})
			if err != nil {
				t.Fatalf("SendNRF24Packet(%s): %v", rate, err)
			}
			t.Logf("nRF24 TX (%s, no-ACK): %+v", rate, nrfRes)
			if !nrfRes.TXDone || nrfRes.FIFOPost != 0x11 {
				t.Fatalf("expected TXDone & empty FIFO (%s), got %+v", rate, nrfRes)
			}
		}

		ackCfg := DefaultNRF24Config()
		ackCfg.AutoACK = true
		ackRes, err := SendNRF24Packet(bus, ackCfg, []byte{0x5A, 0x5A, 0x5A, 0x5A})
		if err != nil {
			t.Fatalf("SendNRF24Packet(AutoACK): %v", err)
		}
		t.Logf("nRF24 TX (AutoACK, no peer): %+v", ackRes)
		if !ackRes.MaxRT {
			t.Fatalf("expected MAX_RT with AutoACK & no peer, got %+v", ackRes)
		}

		if err := bus.Open(); err != nil {
			t.Fatalf("bus.Open nRF24 carrier/flood: %v", err)
		}
		if err := StartNRF24Carrier(bus, 75, NRFPowerMin); err != nil {
			_ = bus.Close()
			t.Fatalf("StartNRF24Carrier: %v", err)
		}
		cCfg, _ := nrfReadReg(bus, nrfRegConfig)
		cSetup, _ := nrfReadReg(bus, nrfRegRFSetup)
		StopNRF24Carrier(bus)
		t.Logf("nRF24 Carrier regs: CONFIG=0x%02X RF_SETUP=0x%02X", cCfg, cSetup)
		if cCfg&0x02 == 0 || cSetup != (nrfRFSetupCONTWAVE|nrfRFSetupPLLLock) {
			_ = bus.Close()
			t.Fatalf("unexpected carrier regs: CONFIG=0x%02X RF_SETUP=0x%02X", cCfg, cSetup)
		}

		// Constant-wave sweep throughput: midpoint VCO calibration (ch 45) with
		// CE held continuously high at max speed (settle=0) across 0..125 and 13-ch list.
		if err := StartNRF24Carrier(bus, 45, NRFPowerMin); err != nil {
			StopNRF24(bus)
			_ = bus.Close()
			t.Fatalf("StartNRF24Carrier sweep: %v", err)
		}
		pass := make([]int, 126)
		for i := range pass {
			pass[i] = i
		}
		for _, settle := range []uint16{0} {
			hops := 0
			t0 := time.Now()
			for time.Since(t0) < 500*time.Millisecond {
				n, err := SweepNRF24CarrierChannels(bus, pass, settle)
				if err != nil {
					StopNRF24Carrier(bus)
					StopNRF24(bus)
					_ = bus.Close()
					t.Fatalf("SweepNRF24CarrierChannels(settle=%dus): %v", settle, err)
				}
				hops += n
			}
			el := time.Since(t0)
			t.Logf("nRF24 CW sweep settle=%dus: %d hops / %s = %.0f hops/s, %.1f passes/s (126 ch)",
				settle, hops, el.Round(time.Millisecond), float64(hops)/el.Seconds(), float64(hops)/126/el.Seconds())
		}

		// JamList mode: the fixed 13-channel repo list, continuously batched with CE high.
		list := NRF24JamChannels(JamList, 2, 83)
		listHops := 0
		lt0 := time.Now()
		for time.Since(lt0) < 500*time.Millisecond {
			n, err := SweepNRF24CarrierChannels(bus, list, 0)
			if err != nil {
				StopNRF24(bus)
				_ = bus.Close()
				t.Fatalf("JamList sweep: %v", err)
			}
			listHops += n
		}
		StopNRF24Carrier(bus)
		lel := time.Since(lt0)
		t.Logf("nRF24 CW list sweep (%d ch): %d hops / %s = %.0f hops/s, %.0f passes/s",
			len(list), listHops, lel.Round(time.Millisecond), float64(listHops)/lel.Seconds(),
			float64(listHops)/float64(len(list))/lel.Seconds())

		// JamWide mode: REUSE_TX_PL 2 Mbps GFSK stepped every 2 MHz across 0..125 (63 ch).
		wide := NRF24JamChannels(JamWide, 0, 125)
		if err := StartNRF24Wideband(bus, wide[0], NRFPowerMin); err != nil {
			StopNRF24(bus)
			_ = bus.Close()
			t.Fatalf("StartNRF24Wideband: %v", err)
		}
		wideHops := 0
		wt0 := time.Now()
		for idx := 0; time.Since(wt0) < 500*time.Millisecond; idx++ {
			ch := wide[idx%len(wide)]
			if err := SetNRF24WidebandChannel(bus, ch); err != nil {
				StopNRF24(bus)
				_ = bus.Close()
				t.Fatalf("SetNRF24WidebandChannel(%d): %v", ch, err)
			}
			spinWait(280 * time.Microsecond)
			wideHops++
		}
		wel := time.Since(wt0)
		StopNRF24(bus)
		t.Logf("nRF24 Wideband 2M (%d ch): %d hops / %s = %.0f hops/s, %.1f passes/s",
			len(wide), wideHops, wel.Round(time.Millisecond), float64(wideHops)/wel.Seconds(),
			float64(wideHops)/float64(len(wide))/wel.Seconds())

		if err := StartNRF24Flood(bus, DefaultNRF24Config()); err != nil {
			_ = bus.Close()
			t.Fatalf("StartNRF24Flood: %v", err)
		}
		if err := BurstNRF24Flood(bus, []byte{0xAA, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA}); err != nil {
			StopNRF24(bus)
			_ = bus.Close()
			t.Fatalf("BurstNRF24Flood: %v", err)
		}
		fFifo, _ := nrfReadReg(bus, nrfRegFIFOStatus)
		StopNRF24(bus)
		_ = bus.Close()
		t.Logf("nRF24 Flood post-burst FIFO=0x%02X", fFifo)
		if fFifo&0x10 == 0 {
			t.Fatalf("expected TX_EMPTY after BurstNRF24Flood, got FIFO=0x%02X", fFifo)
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

func bitRevTest(b byte) byte {
	var r byte
	for i := 0; i < 8; i++ {
		if b&(1<<i) != 0 {
			r |= 1 << (7 - i)
		}
	}
	return r
}

func bleCRC24Test(pdu []byte) [3]byte {
	crc := uint32(0x555555)
	for _, d := range pdu {
		for i := 0; i < 8; i++ {
			inBit := uint32((d >> i) & 1)
			msb := (crc >> 23) & 1
			crc = (crc << 1) & 0xFFFFFF
			if (msb ^ inBit) != 0 {
				crc ^= 0x00065B
			}
		}
	}
	return [3]byte{
		bitRevTest(byte(crc >> 16)),
		bitRevTest(byte(crc >> 8)),
		bitRevTest(byte(crc)),
	}
}

func bleWhitenTest(buf []byte, ch int) []byte {
	reg := [7]byte{1, byte((ch >> 5) & 1), byte((ch >> 4) & 1), byte((ch >> 3) & 1), byte((ch >> 2) & 1), byte((ch >> 1) & 1), byte(ch & 1)}
	out := make([]byte, len(buf))
	copy(out, buf)
	for i := range out {
		var w byte
		for b := 0; b < 8; b++ {
			fb := reg[6]
			w |= fb << b
			reg[6] = reg[5]
			reg[5] = reg[4]
			reg[4] = reg[3] ^ fb
			reg[3] = reg[2]
			reg[2] = reg[1]
			reg[1] = reg[0]
			reg[0] = fb
		}
		out[i] ^= w
	}
	return out
}

func buildBLEBeaconTest(name string, bleCh int) []byte {
	mac := []byte{0x11, 0x22, 0x33, 0x44, 0x55, 0xC0}
	ad := []byte{2, 0x01, 0x06, byte(1 + len(name)), 0x09}
	ad = append(ad, []byte(name)...)
	pdu := make([]byte, 0, 2+6+len(ad)+3)
	pdu = append(pdu, 0x42, byte(6+len(ad)))
	pdu = append(pdu, mac...)
	pdu = append(pdu, ad...)
	crc := bleCRC24Test(pdu)
	pdu = append(pdu, crc[:]...)
	w := bleWhitenTest(pdu, bleCh)
	for i := range w {
		w[i] = bitRevTest(w[i])
	}
	return w
}

// TestNRF24OverTheAirBLE verifies real RF TX and RX over the air on CardputerZero
// by exchanging BLE advertising frames between the nRF24L01+ and onboard hci0.
func TestNRF24OverTheAirBLE(t *testing.T) {
	if os.Getenv("CZHAX_HW_OTA") != "1" {
		t.Skip("set CZHAX_HW_OTA=1 on CardputerZero hardware to run")
	}
	bus := NewLinuxBus()
	if err := bus.Open(); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		StopNRF24(bus)
		_ = bus.Close()
	}()

	// 1. nRF24 TX -> hci0 RX (BLE ADV_NONCONN_IND on ch 37/38/39 at PA_MIN)
	_ = bus.SetCE(false)
	_ = nrfWriteReg(bus, nrfRegConfig, 0x08)
	time.Sleep(2 * time.Millisecond)
	_ = nrfCmd(bus, nrfCmdFlushTX)
	_ = nrfCmd(bus, nrfCmdFlushRX)
	_ = nrfWriteReg(bus, nrfRegStatus, 0x70)
	_ = nrfWriteReg(bus, nrfRegFeature, 0x00)
	_ = nrfWriteReg(bus, nrfRegDynpd, 0x00)
	_ = nrfWriteReg(bus, nrfRegEnAA, 0x00)
	_ = nrfWriteReg(bus, nrfRegEnRXAddr, 0x00)
	_ = nrfWriteReg(bus, nrfRegSetupAW, 0x02)
	_ = nrfWriteReg(bus, nrfRegSetupRetr, 0x00)
	_ = nrfWriteReg(bus, nrfRegRFSetup, 0x00)
	_ = nrfWriteBytes(bus, nrfRegTXAddr, []byte{0x71, 0x91, 0x7D, 0x6B})
	_ = nrfWriteReg(bus, nrfRegConfig, 0x02)
	time.Sleep(3 * time.Millisecond)

	advChs := []struct {
		nrfCh   byte
		payload []byte
	}{
		{2, buildBLEBeaconTest("CZHAX-NRF", 37)},
		{26, buildBLEBeaconTest("CZHAX-NRF", 38)},
		{80, buildBLEBeaconTest("CZHAX-NRF", 39)},
	}
	scanCmd := exec.Command("bluetoothctl", "--timeout", "4", "scan", "le")
	var scanOut bytes.Buffer
	scanCmd.Stdout = &scanOut
	scanCmd.Stderr = &scanOut
	if err := scanCmd.Start(); err != nil {
		t.Fatalf("start bluetoothctl: %v", err)
	}
	time.Sleep(500 * time.Millisecond)

	txSent := 0
	for idx, end := 0, time.Now().Add(3*time.Second); time.Now().Before(end); idx++ {
		c := advChs[idx%3]
		_ = nrfWriteReg(bus, nrfRegRFCh, c.nrfCh)
		_, _ = bus.Transfer(RadioNRF24, NRF24SPIHz, append([]byte{nrfCmdWTXPayload}, c.payload...))
		_ = bus.SetCE(true)
		spinWait(20 * time.Microsecond)
		_ = bus.SetCE(false)
		spinWait(600 * time.Microsecond)
		st, _ := nrfReadReg(bus, nrfRegStatus)
		if st&0x20 != 0 {
			txSent++
		}
		_ = nrfWriteReg(bus, nrfRegStatus, 0x70)
		time.Sleep(2 * time.Millisecond)
	}
	_ = scanCmd.Wait()
	if !strings.Contains(scanOut.String(), "CZHAX-NRF") {
		t.Fatalf("hci0 did not receive nRF24 BLE beacon (sent=%d):\n%s", txSent, scanOut.String())
	}
	t.Logf("nRF24 TX -> hci0 RX OK (sent=%d packets, CZHAX-NRF received)", txSent)

	// 2. hci0 TX -> nRF24 RX (StartNRF24Sniffer fixed-32B promiscuous capture on ch 2)
	_ = exec.Command("hcitool", "-i", "hci0", "cmd", "0x08", "0x000a", "00").Run()
	_ = exec.Command("hcitool", "-i", "hci0", "cmd", "0x08", "0x0006",
		"20", "00", "20", "00", "03", "00", "00", "00", "00", "00", "00", "00", "00", "01", "00").Run()
	_ = exec.Command("hcitool", "-i", "hci0", "cmd", "0x08", "0x0008",
		"0e", "02", "01", "06", "09", "09", "43", "5a", "48", "41", "58", "2d", "50", "49",
		"00", "00", "00", "00", "00", "00", "00", "00", "00", "00", "00", "00", "00", "00", "00", "00", "00").Run()
	_ = exec.Command("hcitool", "-i", "hci0", "cmd", "0x08", "0x000a", "01").Run()
	defer func() {
		_ = exec.Command("hcitool", "-i", "hci0", "cmd", "0x08", "0x000a", "00").Run()
	}()

	if err := StartNRF24Sniffer(bus, 2, [2]byte{0x7D, 0x6B}); err != nil {
		t.Fatalf("StartNRF24Sniffer: %v", err)
	}
	rxMatched := false
	rxTotal := 0
	for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end) && !rxMatched; {
		pkts, _, err := PollNRF24Sniffer(bus, 2)
		if err != nil {
			t.Fatalf("PollNRF24Sniffer: %v", err)
		}
		for _, p := range pkts {
			rxTotal++
			if len(p.Payload) < 25 {
				continue
			}
			rev := make([]byte, len(p.Payload))
			for i, b := range p.Payload {
				rev[i] = bitRevTest(b)
			}
			dewhitened := bleWhitenTest(rev[2:], 37)
			if bytes.Contains(dewhitened, []byte("CZHAX-PI")) {
				gotCRC := [3]byte{dewhitened[22], dewhitened[23], dewhitened[24]}
				wantCRC := bleCRC24Test(dewhitened[:22])
				if gotCRC == wantCRC {
					rxMatched = true
					t.Logf("hci0 TX -> nRF24 Sniffer RX OK (pkt #%d, CRC=%s)", rxTotal, hex.EncodeToString(gotCRC[:]))
					break
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !rxMatched {
		t.Fatalf("nRF24 Sniffer RX did not capture hci0 BLE beacon (rxTotal=%d)", rxTotal)
	}
}
