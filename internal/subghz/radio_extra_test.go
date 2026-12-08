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
