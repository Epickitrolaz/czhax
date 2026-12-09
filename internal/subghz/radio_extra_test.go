package subghz

import (
	"context"
	"encoding/hex"
	"math"
	"testing"
	"time"
)

func TestCC1101DataRateRegs(t *testing.T) {
	for _, bps := range []float64{1000, 4800, 9600, 38400, 100000} {
		e, m, actual := CC1101DataRateRegs(bps)
		if e > 15 {
			t.Fatalf("e=%d out of range", e)
		}
		if math.Abs(actual-bps) > bps*0.05 {
			t.Fatalf("bps %.0f -> %.0f (e=%d m=%d), error > 5%%", bps, actual, e, m)
		}
	}
}

func TestEncodeRawBits(t *testing.T) {
	bits := EncodeRawBits([]int32{100, -100, 200}, 100)
	if len(bits) != 4 {
		t.Fatalf("bits = %v, want 4", bits)
	}
	if !bits[0] || bits[1] || !bits[2] || !bits[3] {
		t.Fatalf("unexpected bit pattern: %v", bits)
	}
	if got := packBits([]bool{true, false, true, false, false, false, false, false}); len(got) != 1 || got[0] != 0xA0 {
		t.Fatalf("packBits = %X, want A0", got)
	}
}

func TestPresets(t *testing.T) {
	if got := NearestPresetIndex(433.92); SubFreqPresets[got].MHz != 433.92 {
		t.Fatalf("nearest 433.92 = %v", SubFreqPresets[got])
	}
	if got := PresetByIndex(-10); got.Name != SubFreqPresets[0].Name {
		t.Fatalf("negative index = %v", got)
	}
	if got := PresetByIndex(9999); got.Name != SubFreqPresets[len(SubFreqPresets)-1].Name {
		t.Fatalf("large index = %v", got)
	}
}

// TestNRF24SnifferMockBus checks the register sequence used for promiscuous
// capture: 2-byte address, CRC off, dynamic payload length, PA_MIN.
func TestNRF24SnifferMockBus(t *testing.T) {
	writes := map[byte]byte{}
	dyn := byte(0)
	bus := &MockBus{
		OnXfer: func(_ RadioID, _ uint32, tx []byte) ([]byte, error) {
			rx := make([]byte, len(tx))
			if len(tx) >= 2 {
				cmd := tx[0]
				switch {
				case cmd == nrfCmdRRegister|nrfRegFIFOStatus:
					rx[1] = 0x01 // RX empty
				case cmd == nrfCmdRRegister|nrfRegRPD:
					rx[1] = 0
				case cmd == nrfCmdWRegister|nrfRegDynpd:
					dyn = tx[1]
				}
				if cmd&0xE0 == nrfCmdWRegister {
					writes[cmd&0x1F] = tx[1]
				}
			}
			return rx, nil
		},
	}
	if err := bus.Open(); err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	if err := StartNRF24Sniffer(bus, 75, [2]byte{0xAA, 0x00}); err != nil {
		t.Fatal(err)
	}
	if writes[nrfRegSetupAW] != 0x00 {
		t.Fatalf("SETUP_AW = %02X, want 00", writes[nrfRegSetupAW])
	}
	if writes[nrfRegConfig] != 0x03 {
		t.Fatalf("CONFIG = %02X, want 03", writes[nrfRegConfig])
	}
	if writes[nrfRegFeature] != nrfFeatureEN_DPL || dyn != nrfDynpdP0 {
		t.Fatalf("DPL not enabled: FEATURE=%02X DYNPD=%02X", writes[nrfRegFeature], dyn)
	}
	if writes[nrfRegRFSetup] != 0x00 {
		t.Fatalf("RF_SETUP = %02X, want PA_MIN", writes[nrfRegRFSetup])
	}
}

func TestScanNRF24PrefixesCancelled(t *testing.T) {
	bus := &MockBus{OnXfer: func(_ RadioID, _ uint32, tx []byte) ([]byte, error) {
		rx := make([]byte, len(tx))
		if len(tx) >= 2 && tx[0] == nrfCmdRRegister|nrfRegFIFOStatus {
			rx[1] = 0x01
		}
		return rx, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	hits, err := ScanNRF24Prefixes(ctx, bus, 75, 0, 0xFFFF, 1*time.Microsecond, nil)
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if len(hits) != 0 {
		t.Fatalf("hits = %d, want 0", len(hits))
	}
}

func TestParseHexForJammer(t *testing.T) {
	b, err := ParseHexBytes("aa bb cc", 32)
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(b) != "aabbcc" {
		t.Fatalf("got %X", b)
	}
}

func TestNRF24Presets(t *testing.T) {
	if len(NRF24BandPresets) == 0 || len(NRF24JamPresets) == 0 || len(CC1101SweepPresets) == 0 {
		t.Fatal("preset lists must not be empty")
	}
	for _, p := range NRF24BandPresets {
		if p.StartCh < 0 || p.EndCh > 125 || p.EndCh < p.StartCh {
			t.Fatalf("bad band preset %+v", p)
		}
	}
	for _, p := range NRF24JamPresets {
		if p.StartCh < 0 || p.EndCh > 125 || p.EndCh < p.StartCh {
			t.Fatalf("bad jam preset %+v", p)
		}
		if p.Mode < JamCarrier || p.Mode > JamSweep {
			t.Fatalf("bad jam mode %+v", p)
		}
	}
	for _, p := range CC1101SweepPresets {
		if p.StartMHz < 300 || p.EndMHz > 928 || p.EndMHz < p.StartMHz || p.StepMHz <= 0 {
			t.Fatalf("bad CC1101 sweep preset %+v", p)
		}
	}
	if got := NRF24BandPresetByIndex(9999); got.Name != NRF24BandPresets[len(NRF24BandPresets)-1].Name {
		t.Fatalf("band clamp = %+v", got)
	}
	if got := NRF24JamPresetByIndex(9999); got.Name != NRF24JamPresets[len(NRF24JamPresets)-1].Name {
		t.Fatalf("jam clamp = %+v", got)
	}
	if got := CC1101SweepPresetByIndex(-1); got.Name != CC1101SweepPresets[0].Name {
		t.Fatalf("sweep clamp = %+v", got)
	}
}

func TestNextNRF24Channel(t *testing.T) {
	if got := NextNRF24Channel(12, 12, 14); got != 13 {
		t.Fatalf("next = %d, want 13", got)
	}
	if got := NextNRF24Channel(14, 12, 14); got != 12 {
		t.Fatalf("wrap = %d, want 12", got)
	}
	if got := NextNRF24Channel(75, 75, 75); got != 75 {
		t.Fatalf("single = %d, want 75", got)
	}
}

func TestSweepCC1101RangeMock(t *testing.T) {
	bus := &MockBus{OnXfer: func(radio RadioID, _ uint32, tx []byte) ([]byte, error) {
		rx := make([]byte, len(tx))
		if radio != RadioCC1101 {
			return rx, nil
		}
		switch tx[0] {
		case 0xC0 | ccStatPARTNUM:
			rx[1] = 0x00
		case 0xC0 | ccStatVERSION:
			rx[1] = 0x14
		case 0xC0 | ccStatMARCSTATE:
			rx[1] = 0x0D
		case 0xC0 | ccStatRSSI:
			rx[1] = 0xC6 // -103 dBm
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
	}}
	pts, err := SweepCC1101Range(bus, 300, 301, 0.5, CCModOOK)
	if err != nil {
		t.Fatalf("SweepCC1101Range: %v", err)
	}
	if len(pts) != 3 {
		t.Fatalf("points = %d, want 3", len(pts))
	}
	if math.Abs(pts[1].FreqMHz-300.5) > 0.01 {
		t.Fatalf("mid freq = %.2f", pts[1].FreqMHz)
	}
	if pts[0].RSSIdBm != -103 {
		t.Fatalf("rssi = %.1f, want -103", pts[0].RSSIdBm)
	}
}

func TestRunCC1101SweepStreamsAndStops(t *testing.T) {
	bus := &MockBus{OnXfer: func(radio RadioID, _ uint32, tx []byte) ([]byte, error) {
		rx := make([]byte, len(tx))
		if radio != RadioCC1101 {
			return rx, nil
		}
		switch tx[0] {
		case 0xC0 | ccStatPARTNUM:
			rx[1] = 0x00
		case 0xC0 | ccStatVERSION:
			rx[1] = 0x14
		case 0xC0 | ccStatMARCSTATE:
			rx[1] = 0x0D
		case 0xC0 | ccStatRSSI:
			rx[1] = 0xC6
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
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frames := make(chan int, 4)
	done := make(chan error, 1)
	go func() {
		done <- RunCC1101Sweep(ctx, bus, CC1101SweepPreset{Name: "test", StartMHz: 300, EndMHz: 300.5, StepMHz: 0.25}, CCModOOK, 2, func(pts []CC1101SweepPoint, cycle int) {
			select {
			case frames <- len(pts):
			default:
			}
		})
	}()
	select {
	case n := <-frames:
		if n != 3 {
			t.Fatalf("frame points = %d, want 3", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no streaming frame")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("sweep returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sweep did not stop after cancel")
	}
}

func TestSubGHzFrontendsLimitRanges(t *testing.T) {
	if got := SubGHzFrontendBySKU(""); got.SKU != "424" {
		t.Fatalf("default frontend = %s, want 424", got.SKU)
	}
	for _, f := range SubGHzFrontends {
		freqs := FreqPresetsForFrontend(f.SKU)
		if len(freqs) == 0 {
			t.Fatalf("%s has no frequency presets", f.SKU)
		}
		for _, p := range freqs {
			if p.MHz < f.MinMHz || p.MHz > f.MaxMHz {
				t.Fatalf("%s freq preset %.2f outside %.0f-%.0f", f.SKU, p.MHz, f.MinMHz, f.MaxMHz)
			}
		}
		sweeps := SweepPresetsForFrontend(f.SKU)
		if len(sweeps) == 0 || sweeps[0].StartMHz < f.MinMHz || sweeps[0].EndMHz > f.MaxMHz {
			t.Fatalf("%s bad sweep presets: %+v", f.SKU, sweeps)
		}
		for _, p := range sweeps {
			if p.StartMHz < f.MinMHz || p.EndMHz > f.MaxMHz {
				t.Fatalf("%s sweep preset %+v outside %.0f-%.0f", f.SKU, p, f.MinMHz, f.MaxMHz)
			}
		}
	}
}

func TestCC1101ConfiguresAutocalAndAnalogRegs(t *testing.T) {
	writes := map[byte]byte{}
	bus := &MockBus{OnXfer: func(radio RadioID, _ uint32, tx []byte) ([]byte, error) {
		rx := make([]byte, len(tx))
		if radio == RadioCC1101 {
			if len(tx) == 2 && tx[0]&0x80 == 0 {
				writes[tx[0]&0x3F] = tx[1]
			}
			if tx[0] == (0xC0 | ccStatMARCSTATE) {
				rx[1] = 0x0D
			}
		}
		return rx, nil
	}}
	if err := bus.Open(); err != nil {
		t.Fatal(err)
	}
	defer bus.Close()

	cfg := CC1101Config{FreqMHz: 433.92, Mod: CCModOOK}
	if err := StartCC1101AsyncRX(bus, cfg); err != nil {
		t.Fatalf("StartCC1101AsyncRX: %v", err)
	}
	if writes[ccRegMCSM0] != 0x18 {
		t.Fatalf("MCSM0 = 0x%02X, want 0x18 (FS_AUTOCAL=01)", writes[ccRegMCSM0])
	}
	if writes[ccRegFREND1] != 0xB6 || writes[ccRegFIFOTHR] != 0x47 {
		t.Fatalf("FREND1=0x%02X FIFOTHR=0x%02X, want 0xB6/0x47", writes[ccRegFREND1], writes[ccRegFIFOTHR])
	}
	if writes[ccRegAGCCTRL2] != 0x07 || writes[ccRegAGCCTRL1] != 0x00 || writes[ccRegAGCCTRL0] != 0x91 {
		t.Fatalf("AGCCTRL = %02X/%02X/%02X, want 07/00/91", writes[ccRegAGCCTRL2], writes[ccRegAGCCTRL1], writes[ccRegAGCCTRL0])
	}
	if writes[ccRegTEST0] != 0x0B {
		t.Fatalf("TEST0 = 0x%02X, want 0x0B (VCO_SEL_CAL_EN=1)", writes[ccRegTEST0])
	}
	if ccSweepMDMCFG4(0.5) != 0x37 || ccSweepMDMCFG4(0.10) != 0x67 || ccSweepMDMCFG4(0.02) != 0xA7 {
		t.Fatalf("unexpected ccSweepMDMCFG4 outputs: %02X %02X %02X", ccSweepMDMCFG4(0.5), ccSweepMDMCFG4(0.10), ccSweepMDMCFG4(0.02))
	}
}

type mockCollisionBus struct {
	MockBus
	collided bool
}

func (m *mockCollisionBus) ConsumeCollision() bool {
	c := m.collided
	m.collided = false
	return c
}

func TestRunCC1101SweepRecoversFromCollision(t *testing.T) {
	regs := map[byte]byte{}
	var bus *mockCollisionBus
	cycleAttempt := 0
	bus = &mockCollisionBus{
		MockBus: MockBus{
			OnXfer: func(radio RadioID, _ uint32, tx []byte) ([]byte, error) {
				rx := make([]byte, len(tx))
				if radio != RadioCC1101 {
					return rx, nil
				}
				cmd := tx[0]
				if cmd == ccStrobeSIDLE {
					regs[ccStatMARCSTATE] = 0x01
					return rx, nil
				}
				if cmd == ccStrobeSRX {
					regs[ccStatMARCSTATE] = 0x0D
					return rx, nil
				}
				if cmd == ccStrobeSRES {
					cycleAttempt++
					return rx, nil
				}
				if len(tx) == 2 && cmd&0x80 == 0 {
					regs[cmd&0x3F] = tx[1]
					return rx, nil
				}
				switch cmd {
				case 0xC0 | ccStatPARTNUM:
					rx[1] = 0x00
				case 0xC0 | ccStatVERSION:
					rx[1] = 0x14
				case 0xC0 | ccStatMARCSTATE:
					if v, ok := regs[ccStatMARCSTATE]; ok {
						rx[1] = v
					} else {
						rx[1] = 0x0D
					}
				case 0xC0 | ccStatRXBYTES:
					rx[1] = 0x00
				case 0xC0 | ccStatRSSI:
					if cycleAttempt <= 2 {
						// Corrupted first sweep attempt: fake garbage + trigger collision.
						rx[1] = 0x20 // -58 dBm garbage across the whole band
						bus.collided = true
					} else {
						rx[1] = 0xC6 // -103 dBm clean
					}
				case 0x80 | ccRegFIFOTHR, 0x80 | ccRegFSCTRL1, 0x80 | ccRegMDMCFG4, 0x80 | ccRegMDMCFG3, 0x80 | ccRegMDMCFG2, 0x80 | ccRegMCSM0, 0x80 | ccRegFREND1, 0x80 | ccRegTEST2, 0x80 | ccRegTEST1, 0x80 | ccRegTEST0:
					rx[1] = regs[cmd&0x3F]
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
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gotCh := make(chan []CC1101SweepPoint, 2)
	done := make(chan error, 1)
	go func() {
		done <- RunCC1101Sweep(ctx, bus, CC1101SweepPreset{Name: "test", StartMHz: 433.0, EndMHz: 433.2, StepMHz: 0.1}, CCModOOK, 2, func(pts []CC1101SweepPoint, _ int) {
			select {
			case gotCh <- pts:
			default:
			}
		})
	}()

	select {
	case pts := <-gotCh:
		// Must not contain the -58 dBm corrupted cycle; must reflect the clean -103 dBm recovery cycle.
		if pts[0].RSSIdBm != -103 {
			t.Fatalf("expected clean -103 dBm after collision recovery, got %.1f", pts[0].RSSIdBm)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for recovered sweep frame")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("RunCC1101Sweep: %v", err)
	}
}

func TestSweepClampsUpperBandEdgeAndValidPresets(t *testing.T) {
	inCC1101Band := func(f float64) bool {
		return (f >= 300 && f <= 348) || (f >= 387 && f <= 464) || (f >= 779 && f <= 928)
	}
	for _, p := range CC1101SweepPresets {
		if p.Name == "Full" {
			continue
		}
		if !inCC1101Band(p.StartMHz) || !inCC1101Band(p.EndMHz) {
			t.Fatalf("preset %+v touches CC1101 VCO gap or out-of-range frequency", p)
		}
	}
	for _, f := range SubGHzFrontends {
		if !inCC1101Band(f.MinMHz) || !inCC1101Band(f.MaxMHz) || !inCC1101Band(f.DefaultMHz) {
			t.Fatalf("frontend %+v outside CC1101 VCO bands", f)
		}
	}
	for _, p := range NRF24BandPresets {
		if p.StartCh < 0 || p.EndCh > 125 || p.StartCh > p.EndCh {
			t.Fatalf("invalid nRF24 band preset: %+v", p)
		}
	}

	regs := map[byte]byte{}
	bus := &MockBus{
		OnXfer: func(radio RadioID, _ uint32, tx []byte) ([]byte, error) {
			rx := make([]byte, len(tx))
			if radio != RadioCC1101 || len(tx) == 0 {
				return rx, nil
			}
			cmd := tx[0]
			if len(tx) == 2 && cmd&0x80 == 0 {
				regs[cmd&0x3F] = tx[1]
				return rx, nil
			}
			switch cmd {
			case 0xC0 | ccStatVERSION:
				rx[1] = 0x14
			case 0xC0 | ccStatMARCSTATE:
				rx[1] = 0x0D
			case 0xC0 | ccStatRSSI:
				rx[1] = 0xCE
			case 0x80 | ccRegPKTCTRL1:
				rx[1] = 0x04
			case 0x80 | ccRegPKTCTRL0:
				rx[1] = 0x45
			default:
				if cmd&0x80 != 0 {
					rx[1] = regs[cmd&0x3F]
				}
			}
			return rx, nil
		},
	}
	pts, err := SweepCC1101RangeDetailed(bus, 779, 928, 10, CCModOOK, 0, 1)
	if err != nil {
		t.Fatalf("SweepCC1101RangeDetailed: %v", err)
	}
	if len(pts) == 0 || pts[0].FreqMHz != 779 || pts[len(pts)-1].FreqMHz > 928 {
		t.Fatalf("sweep out of bounds: first=%.2f last=%.2f", pts[0].FreqMHz, pts[len(pts)-1].FreqMHz)
	}
}

func TestCC1101OOKWritesPAIndex1Table(t *testing.T) {
	var patable []byte
	var frend0 byte
	var queuedBytes byte
	bus := &MockBus{
		OnXfer: func(radio RadioID, _ uint32, tx []byte) ([]byte, error) {
			rx := make([]byte, len(tx))
			if radio != RadioCC1101 || len(tx) == 0 {
				return rx, nil
			}
			switch tx[0] {
			case 0xC0 | ccStatVERSION:
				rx[1] = 0x14
			case 0xC0 | ccStatMARCSTATE:
				rx[1] = 0x01 // IDLE
			case 0xC0 | ccStatTXBYTES:
				rx[1] = queuedBytes
			case ccTXFIFO:
				queuedBytes = byte(len(tx) - 1)
			case ccStrobeSTX, ccStrobeSFTX:
				queuedBytes = 0
			case ccRegFREND0:
				if len(tx) >= 2 {
					frend0 = tx[1]
				}
			case ccPATABLE | 0x40:
				patable = append([]byte(nil), tx[1:]...)
			}
			return rx, nil
		},
	}
	cfg := DefaultCC1101Config()
	cfg.FreqMHz = 433.92
	res, err := SendCC1101Raw(bus, cfg, []int32{400, -400, 400, -400})
	if err != nil {
		t.Fatalf("SendCC1101Raw: %v", err)
	}
	if frend0 != 0x11 {
		t.Fatalf("FREND0 = 0x%02X, want 0x11 for OOK", frend0)
	}
	if len(patable) != 2 || patable[0] != 0x00 || patable[1] != CC1101PowerPresets[0].Raw {
		t.Fatalf("PATABLE = % X, want [00 %02X]", patable, CC1101PowerPresets[0].Raw)
	}
	if res.PreBytes == 0 || res.PostBytes != 0 {
		t.Fatalf("unexpected TX byte counts: %+v", res)
	}
}
