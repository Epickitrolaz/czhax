package subghz_test

import (
	"path/filepath"
	"testing"

	"github.com/czhax/czhax/internal/subghz"
	"github.com/czhax/czhax/internal/subghz/rolling"
)

// These fixtures are excerpts of the Flipper Zero firmware decoder test
// captures, so the ported decoders are checked against real air signals.
func TestRollingRealCaptures(t *testing.T) {
	dir := filepath.Join("testdata", "rolling")
	cases := []struct {
		file    string
		proto   string
		key     uint64
		serial  uint32
		button  uint8
		counter uint32
	}{
		{"somfy_telis_raw.sub", "Somfy Telis", 0xA78183899B8888, 0x121300, 7, 0x20A},
		{"somfy_keytis_raw.sub", "Somfy Keytis", 0xA45F5F1B2DFE33, 0x36D3CD, 4, 0x44},
		{"nice_flor_s_raw.sub", "Nice FloR-S", 0x1C2863FC03074, 0, 0, 0},
		{"came_atomo_raw.sub", "CAME Atomo", 0x184F8DB91369D86F, 0, 0, 1},
		{"faac_slh_raw.sub", "FAAC SLH", 0xA03A05283CFAA63B, 0x4A05C05, 1, 0},
		{"ido_117_111_raw.sub", "iDo 117/111", 0x574A0CBBBF40, 0x52EA, 3, 0},
		{"kia_seed_raw.sub", "KIA Seed", 0xF054A43B04EC109, 0x43B04EC, 1, 0x54A},
		{"security_pls_1_0_raw.sub", "Security+ 1.0", 0x1C41D239E6A38BCC, 0x10BEB57, 0, 0xE6A38BCC},
		{"security_pls_2_0_raw.sub", "Security+ 2.0", 0x3D020760C164, 0x42CBA1A4, 0x68, 0xE500096},
		{"cenmax_raw.sub", "Star Line", 0xEA608D9B44E08064, 0x10722, 0x26, 0},
		{"doorhan_raw.sub", "KeeLoq", 0x1AB6695A81636CB4, 0xD36C681, 2, 0},
		{"alutech_at_4n_raw.sub", "Alutech AT-4N", 0xED65BE24B253C334, 0, 0, 0},
		{"kinggates_stylo4k_raw.sub", "KingGates Stylo4k", 0x1C9037F0C80000, 0x130F8127, 0xE, 0},
		{"hay21_raw.sub", "Hay21", 0x1877B7, 0xBD, 0xC3, 0xB},
		{"nice_one_raw.sub", "Nice FloR-S", 0x24A7D9A522F, 0, 0, 0},
		{"phoenix_v2_raw.sub", "Phoenix V2", 0xC467086805BDA, 0x610E6230, 1, 0x36A},
	}
	for _, c := range cases {
		t.Run(c.proto, func(t *testing.T) {
			f, err := subghz.LoadSubFile(filepath.Join(dir, c.file))
			if err != nil {
				t.Fatal(err)
			}
			fr, ok := rolling.Decode(c.proto, f.Raw, f.FrequencyMHz())
			if !ok {
				t.Fatal("decode failed")
			}
			if fr.Key != c.key || fr.Serial != c.serial || fr.Button != c.button || fr.Counter != c.counter {
				t.Fatalf("got key=%X sn=%X btn=%X cnt=%X", fr.Key, fr.Serial, fr.Button, fr.Counter)
			}
		})
	}
}

func TestRollingRealKeyFile(t *testing.T) {
	f, err := subghz.LoadSubFile(filepath.Join("testdata", "rolling", "scher_khan_magic_code.sub"))
	if err != nil {
		t.Fatal(err)
	}
	fr, ok := subghz.RollingFrame(f)
	if !ok {
		t.Fatal("key decode failed")
	}
	if fr.Protocol != "Scher-Khan" || fr.Bits == 0 {
		t.Fatalf("decoded %+v", fr)
	}
}

func TestRollingKeyEmulation(t *testing.T) {
	for _, name := range []string{"security_pls_2_0.sub", "security_pls_1_0.sub"} {
		t.Run(name, func(t *testing.T) {
			f, err := subghz.LoadSubFile(filepath.Join("testdata", "rolling", name))
			if err != nil {
				t.Fatal(err)
			}
			fr, ok := subghz.RollingFrame(f)
			if !ok {
				t.Fatal("frame decode failed")
			}
			if fr.Protocol != f.Protocol {
				t.Fatalf("protocol %q", fr.Protocol)
			}
			raw, mode, err := subghz.Emulate(fr, true)
			if err != nil {
				t.Fatal(err)
			}
			if mode != rolling.EmulateRoll || len(raw) == 0 {
				t.Fatalf("mode=%v pulses=%d", mode, len(raw))
			}
			next, ok := rolling.Decode(f.Protocol, raw, f.FrequencyMHz())
			if !ok {
				t.Fatal("regenerated frame did not decode")
			}
			if next.Counter <= fr.Counter && fr.Protocol == "Security+ 2.0" {
				t.Fatalf("counter did not advance: %X -> %X", fr.Counter, next.Counter)
			}
		})
	}
}

func TestRollingAutodetectRealCaptures(t *testing.T) {
	dir := filepath.Join("testdata", "rolling")
	cases := map[string]string{
		"somfy_telis_raw.sub":       "Somfy Telis",
		"somfy_keytis_raw.sub":      "Somfy Keytis",
		"nice_flor_s_raw.sub":       "Nice FloR-S",
		"nice_one_raw.sub":          "Nice FloR-S",
		"phoenix_v2_raw.sub":        "Phoenix V2",
		"came_atomo_raw.sub":        "CAME Atomo",
		"alutech_at_4n_raw.sub":     "Alutech AT-4N",
		"kinggates_stylo4k_raw.sub": "KingGates Stylo4k",
		"faac_slh_raw.sub":          "FAAC SLH",
		"ido_117_111_raw.sub":       "iDo 117/111",
		"cenmax_raw.sub":            "Star Line",
		"hay21_raw.sub":             "Hay21",
		"kia_seed_raw.sub":          "KIA Seed",
		"security_pls_1_0_raw.sub":  "Security+ 1.0",
		"security_pls_2_0_raw.sub":  "Security+ 2.0",
		"doorhan_raw.sub":           "KeeLoq",
	}
	for file, want := range cases {
		t.Run(want, func(t *testing.T) {
			f, err := subghz.LoadSubFile(filepath.Join(dir, file))
			if err != nil {
				t.Fatal(err)
			}
			got, ok := rolling.Decode("", f.Raw, f.FrequencyMHz())
			if !ok {
				t.Fatal("autodetect failed")
			}
			if got.Protocol != want {
				t.Fatalf("got %q want %q", got.Protocol, want)
			}
		})
	}
}
