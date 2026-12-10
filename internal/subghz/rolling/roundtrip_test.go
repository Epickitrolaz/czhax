package rolling

import (
	"testing"
)

func TestSomfyTelisRoundTrip(t *testing.T) {
	f := Frame{Protocol: "Somfy Telis", Bits: 56, Serial: 0x121300, Button: 0x8, Counter: 0x2F}
	raw, mode, err := Generate(f, false)
	if err != nil || mode != EmulateRoll {
		t.Fatalf("generate: %v mode=%v", err, mode)
	}
	got, ok := Decode("Somfy Telis", raw, 433.92)
	if !ok {
		t.Fatalf("decode failed raw=%v", raw)
	}
	if got.Serial != f.Serial || got.Button != f.Button || got.Counter != f.Counter {
		t.Fatalf("mismatch: %+v", got)
	}
	next, _, err := Generate(got, true)
	if err != nil {
		t.Fatal(err)
	}
	got2, ok := Decode("Somfy Telis", next, 433.92)
	if !ok || got2.Counter != got.Counter+1 {
		t.Fatalf("roll failed: ok=%v %+v", ok, got2)
	}
}

func TestKeeLoqRoundTrip(t *testing.T) {
	// 0x123456789ABCDEF0, arbitrary encrypted payload.
	f := Frame{Protocol: "KeeLoq", Bits: 64, Key: 0x123456789ABCDEF0}
	raw, mode, err := Generate(f, false)
	if err != nil || mode != EmulateReplay {
		t.Fatalf("generate: %v mode=%v", err, mode)
	}
	got, ok := Decode("KeeLoq", raw, 433.92)
	if !ok {
		t.Fatalf("decode failed raw=%v", raw)
	}
	if got.Key != f.Key {
		t.Fatalf("key mismatch got %016X want %016X", got.Key, f.Key)
	}
}

func TestSecPlusV1RoundTrip(t *testing.T) {
	f := Frame{Protocol: "Security+ 1.0", Bits: 42}
	// fixed = 0x01020304 (valid), rolling = 0x12345678
	f.Key = uint64(0x01020304)<<32 | 0x12345678
	raw, mode, err := Generate(f, false)
	if err != nil || mode != EmulateRoll {
		t.Fatalf("generate: %v mode=%v", err, mode)
	}
	got, ok := Decode("Security+ 1.0", raw, 315)
	if !ok {
		t.Fatalf("decode failed")
	}
	if got.Fix != uint32(f.Key>>32) || got.Counter != uint32(f.Key) {
		t.Fatalf("mismatch got fix=%08X cnt=%08X want %08X %08X", got.Fix, got.Counter, uint32(f.Key>>32), uint32(f.Key))
	}
}

func TestSecPlusV2RoundTrip(t *testing.T) {
	f := makeSecV2Frame(0x12345, 1, 0x1234)
	raw, _, err := Generate(f, false)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := Decode("Security+ 2.0", raw, 315)
	if !ok {
		t.Fatalf("decode failed")
	}
	if got.Serial != f.Serial || got.Button != f.Button || got.Counter != f.Counter {
		t.Fatalf("decoded %+v want serial %X btn %X cnt %X", got, f.Serial, f.Button, f.Counter)
	}
	next, _, err := Generate(got, true)
	if err != nil {
		t.Fatal(err)
	}
	got2, ok := Decode("Security+ 2.0", next, 315)
	if !ok || got2.Counter != got.Counter+1 {
		t.Fatalf("roll failed: ok=%v %+v", ok, got2)
	}
}

func makeSecV2Frame(serial uint32, btn uint8, cnt uint32) Frame {
	fixed1 := uint32(btn)<<12 | serial>>20
	fixed2 := serial & 0xFFFFF
	rolling := uint32(reverseKey(uint64(cnt), 28))
	var digits [18]uint8
	for i := 17; i >= 0; i-- {
		digits[i] = uint8(rolling % 3)
		rolling /= 3
	}
	var r1, r2 [9]uint8
	r2[8], r1[8] = digits[0], digits[1]
	r2[4], r2[5], r2[6], r2[7] = digits[2], digits[3], digits[4], digits[5]
	r1[4], r1[5], r1[6], r1[7] = digits[6], digits[7], digits[8], digits[9]
	r2[0], r2[1], r2[2], r2[3] = digits[10], digits[11], digits[12], digits[13]
	r1[0], r1[1], r1[2], r1[3] = digits[14], digits[15], digits[16], digits[17]
	v1, _ := secEncodeHalf(r1, fixed1)
	v2, _ := secEncodeHalf(r2, fixed2)
	f := Frame{
		Protocol: "Security+ 2.0", Bits: 62,
		Key: secV2Header | secV2Pkt2 | v2,
		Aux: secV2Header | secV2Pkt1 | v1, AuxBits: 62,
	}
	analyzeSecPlusV2(&f)
	return f
}

func TestProtocolRoundTrips(t *testing.T) {
	cases := []Frame{
		{Protocol: "Somfy Telis", Bits: 56, Serial: 0x121300, Button: 8, Counter: 0x2F},
		{Protocol: "Somfy Keytis", Bits: 56, Serial: 0x37D3CD, Button: 4, Counter: 0x2F},
		{Protocol: "Nice FloR-S", Bits: 52, Key: 0x1C5783607F7B3},
		{Protocol: "Nice FloR-S", Bits: 52, Key: 0x24A7D9A522F, Aux: 0x899D6, AuxBits: 20},
		{Protocol: "CAME Atomo", Bits: 62, Key: 0x1FAFF13ED0F7D9EF & (1<<62 - 1)},
		{Protocol: "Alutech AT-4N", Bits: 64, Key: 0x0123456789ABCDEF, CRC: 0x5A},
		{Protocol: "KingGates Stylo4k", Bits: 89, Key: 0x1C9037F0C80000, Aux: 0x0CE280BA0, AuxBits: 36},
		{Protocol: "FAAC SLH", Bits: 64, Key: 0x0123456789ABCDEF},
		{Protocol: "iDo 117/111", Bits: 48, Key: 0x0123456789AB},
		{Protocol: "Star Line", Bits: 64, Key: 0x0123456789ABCDEF},
		{Protocol: "Hay21", Bits: 21, Key: 0x1877B9},
		{Protocol: "KIA Seed", Bits: 61, Key: 0x0F011243B04EC17D & (1<<61 - 1)},
		{Protocol: "Scher-Khan", Bits: 51, Key: 0x0E8C1619E830C},
		{Protocol: "Security+ 1.0", Bits: 42, Key: uint64(0x01020304)<<32 | 0x12345678},
		{Protocol: "Phoenix V2", Bits: 52, Key: 0xC63E01B9615720 & (1<<52 - 1)},
		{Protocol: "Prastel", Bits: 42, Key: 0x1A2B3C4D5E6 & (1<<42 - 1)},
		{Protocol: "Ditec GOL4", Bits: 54, Key: 0xCCB2F83208122 & (1<<54 - 1)},
		{Protocol: "Jarolift", Bits: 72, Key: 0x123456789ABCDEF0, Aux: 0x5A, AuxBits: 8},
		{Protocol: "Beninca ARC", Bits: 128, Key: 0x0123456789ABCDEF, Aux: 0xFEDCBA9876543210, AuxBits: 64},
		{Protocol: "BelKorn", Bits: 118, Key: 0x80123456789ABCDE, Aux: 0x0123456789ABC1, AuxBits: 54},
	}
	for _, f := range cases {
		t.Run(f.Protocol, func(t *testing.T) {
			raw, _, err := Generate(f, false)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := Decode(f.Protocol, raw, 433.92)
			if !ok {
				t.Fatalf("decode failed (%d pulses)", len(raw))
			}
			if f.Key != 0 && got.Key != f.Key {
				t.Fatalf("key %0*X != %0*X (bits %d/%d)", (f.Bits+3)/4, got.Key, (f.Bits+3)/4, f.Key, got.Bits, f.Bits)
			}
			if f.Key == 0 {
				if got.Serial != f.Serial || got.Button != f.Button || got.Counter != f.Counter {
					t.Fatalf("fields %+v want serial %X btn %X cnt %X", got, f.Serial, f.Button, f.Counter)
				}
			}
			if f.Aux != 0 && got.Aux != f.Aux {
				t.Fatalf("aux %X != %X", got.Aux, f.Aux)
			}
		})
	}
}

func TestAutodetect(t *testing.T) {
	cases := []Frame{
		{Protocol: "Somfy Telis", Bits: 56, Serial: 0x121300, Button: 8, Counter: 0x2F},
		{Protocol: "Somfy Keytis", Bits: 56, Serial: 0x37D3CD, Button: 4, Counter: 0x2F},
		{Protocol: "Nice FloR-S", Bits: 52, Key: 0x1C5783607F7B3},
		{Protocol: "Nice FloR-S", Bits: 52, Key: 0x24A7D9A522F, Aux: 0x899D6, AuxBits: 20},
		{Protocol: "CAME Atomo", Bits: 62, Key: 0x1FAFF13ED0F7D9EF & (1<<62 - 1)},
		{Protocol: "Alutech AT-4N", Bits: 64, Key: 0x0123456789ABCDEF, CRC: 0x5A},
		{Protocol: "KingGates Stylo4k", Bits: 89, Key: 0x1C9037F0C80000, Aux: 0x0CE280BA0, AuxBits: 36},
		{Protocol: "FAAC SLH", Bits: 64, Key: 0x0123456789ABCDEF},
		{Protocol: "iDo 117/111", Bits: 48, Key: 0x0123456789AB},
		{Protocol: "Star Line", Bits: 64, Key: 0x0123456789ABCDEF},
		{Protocol: "Hay21", Bits: 21, Key: 0x1877B9},
		{Protocol: "KIA Seed", Bits: 61, Key: 0x0F011243B04EC17D & (1<<61 - 1)},
		{Protocol: "Scher-Khan", Bits: 51, Key: 0x0E8C1619E830C},
		{Protocol: "Security+ 1.0", Bits: 42, Key: uint64(0x01020304)<<32 | 0x12345678},
		{Protocol: "Phoenix V2", Bits: 52, Key: 0xC63E01B9615720 & (1<<52 - 1)},
		{Protocol: "Prastel", Bits: 42, Key: 0x1A2B3C4D5E6 & (1<<42 - 1)},
		{Protocol: "Ditec GOL4", Bits: 54, Key: 0xCCB2F83208122 & (1<<54 - 1)},
		{Protocol: "KeeLoq", Bits: 64, Key: 0x123456789ABCDEF0},
	}
	for _, f := range cases {
		t.Run(f.Protocol, func(t *testing.T) {
			raw, _, err := Generate(f, false)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := Decode("", raw, 433.92)
			if !ok {
				t.Fatal("decode failed")
			}
			if got.Protocol != f.Protocol {
				t.Fatalf("autodetect got %q want %q", got.Protocol, f.Protocol)
			}
		})
	}
}

func TestRollingCounterAdvance(t *testing.T) {
	cases := []Frame{
		{Protocol: "Somfy Keytis", Bits: 56, Serial: 0x37D3CD, Button: 4, Counter: 0x2F},
		{Protocol: "Hay21", Bits: 21, Key: 0x1877B9, Counter: 0xB},
		{Protocol: "Scher-Khan", Bits: 51, Key: 0x0E8C1619E830C, Counter: 0x830C},
		{Protocol: "Phoenix V2", Bits: 52, Key: 0xC63E01B9615720 & (1<<52 - 1)},
		{Protocol: "Prastel", Bits: 42, Key: 0x1A2B3C4D5E6 & (1<<42 - 1)},
		{Protocol: "Ditec GOL4", Bits: 54, Key: 0xCCB2F83208122 & (1<<54 - 1)},
	}
	for _, f := range cases {
		t.Run(f.Protocol, func(t *testing.T) {
			raw, mode, err := Generate(f, true)
			if err != nil || mode != EmulateRoll {
				t.Fatalf("generate: %v mode=%v", err, mode)
			}
			got, ok := Decode(f.Protocol, raw, 433.92)
			if !ok {
				t.Fatal("decode failed")
			}
			if got.Counter != f.Counter+1 {
				t.Fatalf("counter %X -> %X", f.Counter, got.Counter)
			}
		})
	}
}
