package subghz

import (
	"encoding/binary"
	"testing"

	"github.com/czhax/czhax/internal/subghz/rolling"
)

func rollingKeyBytes(key uint64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, key)
	return b
}

func TestRollingSubFileKey(t *testing.T) {
	raw, _, err := rolling.Generate(rolling.Frame{
		Protocol: "Somfy Telis", Bits: 56, Serial: 0x121300, Button: 8, Counter: 0x2F,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	fr, ok := rolling.Decode("Somfy Telis", raw, 433.92)
	if !ok {
		t.Fatal("decode failed")
	}
	f := SubFile{
		Filetype:  "Flipper SubGhz Key File",
		Frequency: 433920000,
		Protocol:  "Somfy Telis",
		Bit:       56,
		Key:       rollingKeyBytes(fr.Key),
	}
	got, ok := RollingFrame(f)
	if !ok {
		t.Fatal("RollingFrame failed")
	}
	if got.Serial != 0x121300 || got.Button != 8 || got.Counter != 0x2F {
		t.Fatalf("decoded %+v", got)
	}
	a := AnalyzeSubFile(f)
	if !a.IsRolling || a.Algorithm != "Somfy Telis" {
		t.Fatalf("analysis %+v", a)
	}
	next, mode, err := Emulate(got, true)
	if err != nil || mode != rolling.EmulateRoll || len(next) == 0 {
		t.Fatalf("emulate: %v mode=%v pulses=%d", err, mode, len(next))
	}
	got2, ok := rolling.Decode("Somfy Telis", next, 433.92)
	if !ok || got2.Counter != got.Counter+1 {
		t.Fatalf("rolled frame %+v ok=%v", got2, ok)
	}
}
