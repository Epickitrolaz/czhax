package ui

import (
	"fmt"
	"image"
	"image/color"
	"strconv"
	"strings"
)

// WaterfallPalette holds a 64-entry high-contrast RGB palette (Turbo-inspired)
// tuned for the Cardputer Zero 1.9" ST7789 IPS display.
var WaterfallPalette [64][3]uint8

// CubePalette64 holds a uniform 4x4x4 RGB cube palette for fast photo/image Sixel encoding.
var CubePalette64 [64][3]uint8

var bayer4x4 = [4][4]int{
	{0, 8, 2, 10},
	{12, 4, 14, 6},
	{3, 11, 1, 9},
	{15, 7, 13, 5},
}

func init() {
	// Anchor stops: black -> deep blue -> cyan -> green -> yellow -> orange -> red -> white
	type stop struct {
		pos     float64
		r, g, b float64
	}
	stops := []stop{
		{0.00, 0, 0, 0},
		{0.16, 16, 36, 128},
		{0.34, 0, 148, 224},
		{0.52, 34, 214, 120},
		{0.68, 240, 232, 48},
		{0.84, 255, 112, 24},
		{0.94, 255, 48, 48},
		{1.00, 255, 255, 255},
	}
	for i := 0; i < 64; i++ {
		t := float64(i) / 63.0
		var s0, s1 stop
		s0 = stops[0]
		s1 = stops[len(stops)-1]
		for k := 0; k < len(stops)-1; k++ {
			if t >= stops[k].pos && t <= stops[k+1].pos {
				s0 = stops[k]
				s1 = stops[k+1]
				break
			}
		}
		f := 0.0
		if s1.pos > s0.pos {
			f = (t - s0.pos) / (s1.pos - s0.pos)
		}
		WaterfallPalette[i] = [3]uint8{
			uint8(s0.r + f*(s1.r-s0.r) + 0.5),
			uint8(s0.g + f*(s1.g-s0.g) + 0.5),
			uint8(s0.b + f*(s1.b-s0.b) + 0.5),
		}
	}

	levels := [4]uint8{0, 85, 170, 255}
	for r := 0; r < 4; r++ {
		for g := 0; g < 4; g++ {
			for b := 0; b < 4; b++ {
				CubePalette64[(r<<4)|(g<<2)|b] = [3]uint8{levels[r], levels[g], levels[b]}
			}
		}
	}
}

// WrapSixelAt positions a Sixel DCS sequence at 1-based terminal coordinates (row, col)
// while saving and restoring the terminal cursor so Bubble Tea line tracking stays intact.
func WrapSixelAt(row1, col1 int, sixelSeq string) string {
	if sixelSeq == "" {
		return ""
	}
	return fmt.Sprintf("\x1b7\x1b[%d;%dH%s\x1b8", row1, col1, sixelSeq)
}

// EncodeSixelIndexed encodes a row-major indexed pixel buffer (values 0..63) into
// a complete DCS Sixel escape sequence (\x1bP...\x1b\\).
func EncodeSixelIndexed(pix []uint8, w, h int, palette [64][3]uint8) string {
	if w <= 0 || h <= 0 || len(pix) < w*h {
		return ""
	}
	var sb strings.Builder
	sb.Grow(w*h/2 + 512)
	encodeSixelBandSlice(&sb, pix, w, 0, h, palette)
	return sb.String()
}

// EncodeSixelStrips encodes a row-major indexed buffer into one Sixel sequence per
// terminal row of height cellH (must be a positive multiple of 6, e.g. 12px on foot).
func EncodeSixelStrips(pix []uint8, w, h, cellH int, palette [64][3]uint8) []string {
	if w <= 0 || h <= 0 || cellH <= 0 || cellH%6 != 0 || len(pix) < w*h {
		return nil
	}
	rows := (h + cellH - 1) / cellH
	out := make([]string, rows)
	var sb strings.Builder
	for r := 0; r < rows; r++ {
		y0 := r * cellH
		y1 := y0 + cellH
		if y1 > h {
			y1 = h
		}
		sb.Reset()
		encodeSixelBandSlice(&sb, pix, w, y0, y1, palette)
		out[r] = sb.String()
	}
	return out
}

func encodeSixelBandSlice(sb *strings.Builder, pix []uint8, w, y0, y1 int, palette [64][3]uint8) {
	sh := y1 - y0
	if w <= 0 || sh <= 0 {
		return
	}

	// Scan which palette entries are actually used in this slice so we only
	// emit the needed color register definitions.
	var usedMask uint64
	for y := y0; y < y1; y++ {
		row := pix[y*w : y*w+w]
		for x := 0; x < w; x++ {
			usedMask |= 1 << (row[x] & 63)
		}
	}

	// DCS P1=0; P2=0 (fill background with color 0); P3=0 q, 1:1 raster WxH.
	sb.WriteString("\x1bP0;0;0q\"1;1;")
	sb.WriteString(strconv.Itoa(w))
	sb.WriteByte(';')
	sb.WriteString(strconv.Itoa(sh))

	for idx := 0; idx < 64; idx++ {
		if usedMask&(1<<idx) == 0 {
			continue
		}
		c := palette[idx]
		sb.WriteByte('#')
		sb.WriteString(strconv.Itoa(idx))
		sb.WriteString(";2;")
		sb.WriteString(strconv.Itoa(int(c[0]) * 100 / 255))
		sb.WriteByte(';')
		sb.WriteString(strconv.Itoa(int(c[1]) * 100 / 255))
		sb.WriteByte(';')
		sb.WriteString(strconv.Itoa(int(c[2]) * 100 / 255))
	}

	bandCols := make([]byte, w)
	for by := y0; by < y1; by += 6 {
		if by > y0 {
			sb.WriteByte('-')
		}
		var bandMask uint64
		rowsInBand := min(6, y1-by)
		for dy := 0; dy < rowsInBand; dy++ {
			row := pix[(by+dy)*w : (by+dy)*w+w]
			for x := 0; x < w; x++ {
				bandMask |= 1 << (row[x] & 63)
			}
		}

		firstColor := true
		for idx := 0; idx < 64; idx++ {
			if bandMask&(1<<idx) == 0 {
				continue
			}
			if !firstColor {
				sb.WriteByte('$')
			}
			firstColor = false
			sb.WriteByte('#')
			sb.WriteString(strconv.Itoa(idx))

			target := uint8(idx)
			lastNonZero := -1
			for x := 0; x < w; x++ {
				var bits byte
				for dy := 0; dy < rowsInBand; dy++ {
					if (pix[(by+dy)*w+x] & 63) == target {
						bits |= 1 << dy
					}
				}
				bandCols[x] = bits
				if bits != 0 {
					lastNonZero = x
				}
			}
			if lastNonZero < 0 {
				continue
			}
			writeSixelRLE(sb, bandCols[:lastNonZero+1])
		}
	}

	sb.WriteString("\x1b\\")
}

func writeSixelRLE(sb *strings.Builder, cols []byte) {
	n := len(cols)
	i := 0
	for i < n {
		b := cols[i]
		j := i + 1
		for j < n && cols[j] == b {
			j++
		}
		cnt := j - i
		ch := byte('?' + b)
		if cnt > 3 {
			sb.WriteByte('!')
			sb.WriteString(strconv.Itoa(cnt))
			sb.WriteByte(ch)
		} else {
			for k := 0; k < cnt; k++ {
				sb.WriteByte(ch)
			}
		}
		i = j
	}
}

// RasterizeImageCube64 scales img to fit inside (maxPxW, maxPxH) preserving aspect
// ratio and quantizes it to CubePalette64 with 4x4 Bayer dithering.
func RasterizeImageCube64(img image.Image, maxPxW, maxPxH int) (pix []uint8, outW, outH int) {
	if img == nil || maxPxW <= 0 || maxPxH <= 0 {
		return nil, 0, 0
	}
	b := img.Bounds()
	iw, ih := b.Dx(), b.Dy()
	if iw <= 0 || ih <= 0 {
		return nil, 0, 0
	}
	scale := float64(maxPxW) / float64(iw)
	if s := float64(maxPxH) / float64(ih); s < scale {
		scale = s
	}
	outW = max(1, int(float64(iw)*scale))
	outH = max(1, int(float64(ih)*scale))
	pix = make([]uint8, outW*outH)

	for y := 0; y < outH; y++ {
		sy := b.Min.Y + y*ih/outH
		bayerRow := bayer4x4[y&3]
		for x := 0; x < outW; x++ {
			sx := b.Min.X + x*iw/outW
			r8, g8, b8 := rgba8Opaque(img.At(sx, sy))
			d := (bayerRow[x&3] - 8) * 5
			rq := quantize4(int(r8) + d)
			gq := quantize4(int(g8) + d)
			bq := quantize4(int(b8) + d)
			pix[y*outW+x] = uint8((rq << 4) | (gq << 2) | bq)
		}
	}
	return pix, outW, outH
}

func quantize4(v int) int {
	if v < 0 {
		v = 0
	} else if v > 255 {
		v = 255
	}
	return (v*3 + 127) / 255
}

func rgba8Opaque(c color.Color) (uint8, uint8, uint8) {
	r, g, b, a := c.RGBA()
	if a == 0 {
		return 0, 0, 0
	}
	return uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)
}
