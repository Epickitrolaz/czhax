package ui

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestDA1SupportsSixel(t *testing.T) {
	cases := []struct {
		resp string
		want bool
	}{
		{"\x1b[?62;4;22c", true},
		{"\x1b[?65;1;2;4c", true},
		{"\x1b[?6c", false},
		{"\x1b[?62;22c", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := da1SupportsSixel(tc.resp); got != tc.want {
			t.Fatalf("da1SupportsSixel(%q) = %v, want %v", tc.resp, got, tc.want)
		}
	}
}

func TestEncodeSixelIndexedAndStrips(t *testing.T) {
	w, h := 12, 12
	pix := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x == y {
				pix[y*w+x] = 63 // white peak
			} else if y < 6 {
				pix[y*w+x] = 10
			}
		}
	}

	full := EncodeSixelIndexed(pix, w, h, WaterfallPalette)
	if !strings.HasPrefix(full, "\x1bP0;0;0q\"1;1;12;12") {
		t.Fatalf("unexpected sixel header: %q", full[:min(40, len(full))])
	}
	if !strings.HasSuffix(full, "\x1b\\") {
		t.Fatalf("expected ST terminator, got %q", full[max(0, len(full)-10):])
	}
	// Verify RGB values are scaled 0..100 (white 255 -> 100, not 255).
	if !strings.Contains(full, "#63;2;100;100;100") {
		t.Fatalf("expected white register scaled to 100;100;100 in %q", full)
	}

	strips := EncodeSixelStrips(pix, w, h, 12, WaterfallPalette)
	if len(strips) != 1 {
		t.Fatalf("expected 1 strip for 12px height with cellH=12, got %d", len(strips))
	}

	// Ensure WrapSixelAt adds zero visible terminal cell width so Bubble Tea
	// line width checks stay exact.
	wrapped := "abc" + WrapSixelAt(2, 10, strips[0])
	if got := ansi.StringWidth(wrapped); got != 3 {
		t.Fatalf("expected visible width 3 with wrapped sixel, got %d", got)
	}
	if trunc := ansi.Truncate(wrapped, 3, ""); !strings.Contains(trunc, "\x1bP") {
		t.Fatalf("expected ansi.Truncate to preserve DCS sixel payload")
	}
}

func TestRasterizeImageCube64(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 50))
	for y := 0; y < 50; y++ {
		for x := 0; x < 100; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 2), G: uint8(y * 5), B: 128, A: 255})
		}
	}
	pix, w, h := RasterizeImageCube64(img, 60, 60)
	if w != 60 || h != 30 {
		t.Fatalf("expected aspect-preserving 60x30, got %dx%d", w, h)
	}
	if len(pix) != w*h {
		t.Fatalf("unexpected pix len %d", len(pix))
	}
	for i, v := range pix {
		if v >= 64 {
			t.Fatalf("pixel %d out of 6-bit palette range: %d", i, v)
		}
	}
}
