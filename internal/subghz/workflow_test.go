package subghz

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestAnalyzeRawDetectsKeeLoqAndSomfyAndFixed(t *testing.T) {
	// Synthetic KeeLoq frame: 12 uniform 400us preamble cycles + 4000us header gap + 66 PWM bits (~400/800us).
	keeloq := make([]int32, 0, 180)
	for i := 0; i < 12; i++ {
		keeloq = append(keeloq, 400, -400)
	}
	keeloq = append(keeloq, -4000)
	for i := 0; i < 66; i++ {
		if i%2 == 0 {
			keeloq = append(keeloq, 400, -800)
		} else {
			keeloq = append(keeloq, 800, -400)
		}
	}
	ka := AnalyzeRaw(keeloq, 433.92, CCModOOK)
	if !ka.IsRolling || !strings.Contains(ka.Algorithm, "KeeLoq") {
		t.Fatalf("expected KeeLoq rolling classification, got %+v", ka)
	}

	// Synthetic Somfy Telis RTS frame: 2550us wake pulse + ~640us Manchester pairs.
	somfy := []int32{2550, -2550, 640, -640, 640, -640, 2550, -640}
	for i := 0; i < 56; i++ {
		if i%3 == 0 {
			somfy = append(somfy, 1280, -640)
		} else {
			somfy = append(somfy, 640, -640)
		}
	}
	sa := AnalyzeRaw(somfy, 433.42, CCModOOK)
	if !sa.IsRolling || !strings.Contains(sa.Algorithm, "Somfy") {
		t.Fatalf("expected Somfy rolling classification, got %+v", sa)
	}

	// Synthetic fixed 24-bit PT2262 (1:3 ratio, no long uniform rolling preamble).
	pt := make([]int32, 0, 60)
	for i := 0; i < 24; i++ {
		if i%2 == 0 {
			pt = append(pt, 350, -1050)
		} else {
			pt = append(pt, 1050, -350)
		}
	}
	pa := AnalyzeRaw(pt, 433.92, CCModOOK)
	if pa.IsRolling {
		t.Fatalf("expected fixed classification for PT2262, got %+v", pa)
	}
	if !strings.Contains(pa.Algorithm, "Princeton") {
		t.Fatalf("expected Princeton algorithm for PT2262, got %+v", pa)
	}
}

func TestAnalyzeSubFileKeyRolling(t *testing.T) {
	f := SubFile{
		Filetype:  "Flipper SubGhz Key File",
		Frequency: 433920000,
		Protocol:  "Nice FloR-S",
		Bit:       52,
		Key:       []byte{0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC, 0xD0},
	}
	a := AnalyzeSubFile(f)
	if !a.IsRolling || a.Kind != "Rolling" {
		t.Fatalf("expected rolling classification for Nice FloR-S key file, got %+v", a)
	}
}

func TestJamRangesForFrontendIncludesSpotAndValidBand(t *testing.T) {
	ranges := JamRangesForFrontend("424", 433.92)
	if len(ranges) < 3 {
		t.Fatalf("expected at least 3 jam ranges for 424, got %d", len(ranges))
	}
	if ranges[0].StartMHz != 433.92 || ranges[0].EndMHz != 433.92 {
		t.Fatalf("expected first range to be spot 433.92, got %+v", ranges[0])
	}
	for _, r := range ranges {
		if r.StartMHz < 387 || r.EndMHz > 464 {
			t.Fatalf("range %+v escaped 424 band", r)
		}
	}
}

func TestRunCC1101JamStopsCleanly(t *testing.T) {
	bus := &MockBus{
		OnXfer: func(_ RadioID, _ uint32, tx []byte) ([]byte, error) {
			rx := make([]byte, len(tx))
			if len(tx) >= 2 && (tx[0]&0xC0) == 0xC0 {
				switch tx[0] & 0x3F {
				case 0x31:
					rx[1] = 0x14 // VERSION
				case 0x35:
					rx[1] = 0x01 // MARCSTATE IDLE
				}
			}
			return rx, nil
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	var seenCycles int64
	err := RunCC1101Jam(ctx, bus, CCModOOK, 0, SubJamSweep, 433.0, 434.0, 0.5, 15, func(cycles int64, curMHz float64) {
		seenCycles = cycles
	})
	if err != nil {
		t.Fatalf("RunCC1101Jam failed: %v", err)
	}
	if seenCycles == 0 {
		t.Fatalf("expected at least 1 jam cycle before context timeout")
	}
}
