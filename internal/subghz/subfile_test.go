package subghz

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestRawHelpers(t *testing.T) {
	edges := []GDOEdge{
		{TimeNS: 0, Rising: true},
		{TimeNS: 400_000, Rising: false},
		{TimeNS: 800_000, Rising: true},
		{TimeNS: 1_600_000, Rising: false},
	}
	raw := EdgesToRaw(edges)
	want := []int32{400, -400, 800}
	if len(raw) != len(want) {
		t.Fatalf("raw = %v, want %v", raw, want)
	}
	for i := range want {
		if raw[i] != want[i] {
			t.Fatalf("raw = %v, want %v", raw, want)
		}
	}

	// Removing the 30us and 20us noise gaps merges the three carrier pulses.
	filtered := FilterRaw([]int32{400, -30, 800, -20, 400}, 60)
	if len(filtered) != 1 || filtered[0] != 1600 {
		t.Fatalf("FilterRaw = %v, want [1600]", filtered)
	}
	// A real gap (>= minUS) is preserved.
	filtered = FilterRaw([]int32{400, -700, 800}, 60)
	if len(filtered) != 3 || filtered[1] != -700 {
		t.Fatalf("FilterRaw kept-gap = %v, want [400 -700 800]", filtered)
	}
	if got := TrimRaw([]int32{-100, 400, -400, 800, -100}); len(got) != 3 {
		t.Fatalf("TrimRaw = %v, want two pulses", got)
	}
	if got := RawMinPulseUS([]int32{-500, 300, -100, 900}); got != 300 {
		t.Fatalf("RawMinPulseUS = %d, want 300", got)
	}
}

func TestSubFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sig.sub")
	raw := []int32{350, -1050, 350, -350, 700}
	if err := WriteSubFile(path, 433_920_000, SubPresetOOK650, raw); err != nil {
		t.Fatal(err)
	}
	f, err := LoadSubFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if f.Frequency != 433_920_000 {
		t.Fatalf("freq = %d", f.Frequency)
	}
	if math.Abs(f.FrequencyMHz()-433.92) > 0.001 {
		t.Fatalf("freq MHz = %.3f", f.FrequencyMHz())
	}
	if len(f.Raw) != len(raw) {
		t.Fatalf("raw len = %d, want %d", len(f.Raw), len(raw))
	}
	for i := range raw {
		if f.Raw[i] != raw[i] {
			t.Fatalf("raw[%d] = %d, want %d", i, f.Raw[i], raw[i])
		}
	}
	if !f.IsRaw() {
		t.Fatal("expected raw file")
	}

	list := ListSubFiles(dir)
	if len(list) != 1 {
		t.Fatalf("ListSubFiles = %d, want 1", len(list))
	}
	if err := DeleteSubFile(path); err != nil {
		t.Fatal(err)
	}
	if len(ListSubFiles(dir)) != 0 {
		t.Fatal("expected the file list to be empty after delete")
	}
}

func TestSubFileKeyParse(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key.sub")
	body := "Filetype: Flipper SubGhz Key File\nVersion: 1\nFrequency: 433920000\n" +
		"Preset: FuriHalSubGhzPresetOok650Async\nProtocol: Princeton\nBit: 24\nTE: 403\n" +
		"Key: 00 00 00 00 00 12 34 56\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := LoadSubFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if f.IsRaw() {
		t.Fatal("key file reported as raw")
	}
	if f.Protocol != "Princeton" || f.Bit != 24 || f.TE != 403 {
		t.Fatalf("unexpected key metadata: %+v", f)
	}
	if len(f.Key) != 8 || f.Key[7] != 0x56 {
		t.Fatalf("unexpected key bytes: %v", f.Key)
	}
}
