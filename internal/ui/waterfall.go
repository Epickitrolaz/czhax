package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/czhax/czhax/internal/theme"
)

type waterfallCanvasOpts struct {
	Width     int
	CanvasH   int
	Bins      []float64
	History   [][]float64
	DefaultDB float64
	LoDB      float64
	HiDB      float64
	Gamma     float64
	CursorCol int
	CursorPx  int
	Caps      TermCaps
	SixelRow1 int
	SixelCol1 int
	ASCII     bool
	Pal       theme.Palette
}

func waterfallNormFunc(loDB, hiDB, gamma float64) func(float64) float64 {
	return func(db float64) float64 {
		norm := (db - loDB) / (hiDB - loDB)
		if norm < 0 {
			norm = 0
		}
		if norm > 1 {
			norm = 1
		}
		if gamma != 1 {
			norm = math.Pow(norm, gamma)
		}
		return norm
	}
}

// renderWaterfallCanvas renders either a Sixel pixel canvas (returning canvasH
// placeholder rows with a trailing WrapSixelAt DCS) or a cell-based waterfall
// (24-bit half-block or shaded blocks) plus its cursor marker row.
func renderWaterfallCanvas(opts waterfallCanvasOpts) (rows []string, usedSixel bool) {
	w := max(1, opts.Width)
	canvasH := max(2, opts.CanvasH)
	normOf := waterfallNormFunc(opts.LoDB, opts.HiDB, opts.Gamma)
	marker := clampIndex(opts.CursorCol, w)

	if opts.Caps.Sixel && opts.SixelRow1 > 0 && opts.SixelCol1 > 0 {
		cellW := max(3, opts.Caps.CellW)
		cellH := max(6, opts.Caps.CellH)
		pxW := w * cellW
		pxH := canvasH * cellH
		pix := rasterizeWaterfallPixels(opts, pxW, pxH, normOf)

		rows = make([]string, 0, canvasH)
		for r := 0; r < canvasH; r++ {
			rows = append(rows, strings.Repeat(" ", w))
		}
		seq := EncodeSixelIndexed(pix, pxW, pxH, WaterfallPalette)
		rows[len(rows)-1] += WrapSixelAt(opts.SixelRow1, opts.SixelCol1, seq)
		return rows, true
	}

	history := opts.History
	if len(history) == 0 && len(opts.Bins) > 0 {
		history = [][]float64{opts.Bins}
	}
	floorDB := opts.DefaultDB
	if floorDB == 0 {
		floorDB = -70
	}

	rows = make([]string, 0, canvasH+1)
	if opts.Caps.TrueColor && !opts.ASCII {
		for r := 0; r < canvasH; r++ {
			var topRow, botRow []float64
			if r*2 < len(history) {
				topRow = resampleBinsWithFloor(history[r*2], w, floorDB)
			}
			if r*2+1 < len(history) {
				botRow = resampleBinsWithFloor(history[r*2+1], w, floorDB)
			}
			var sb strings.Builder
			for c := 0; c < w; c++ {
				var c0, c1 [3]uint8
				if topRow != nil {
					idx := clampIndex(int(normOf(topRow[c])*62+0.5), 63)
					c0 = WaterfallPalette[idx]
				}
				if botRow != nil {
					idx := clampIndex(int(normOf(botRow[c])*62+0.5), 63)
					c1 = WaterfallPalette[idx]
				}
				if c == marker && r%2 == 0 {
					c0 = WaterfallPalette[63]
				}
				sb.WriteString(fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", c0[0], c0[1], c0[2], c1[0], c1[1], c1[2]))
			}
			sb.WriteString("\x1b[0m")
			rows = append(rows, sb.String())
		}
	} else {
		shades := []string{" ", "░", "▒", "▓", "█"}
		curCh := "│"
		if opts.ASCII {
			shades = []string{" ", ".", ":", "+", "#"}
			curCh = "|"
		}
		for r := 0; r < canvasH; r++ {
			var sb strings.Builder
			var rowBins []float64
			if r < len(history) {
				rowBins = resampleBinsWithFloor(history[r], w, floorDB)
			}
			for c := 0; c < w; c++ {
				if c == marker {
					sb.WriteString(curCh)
					continue
				}
				if rowBins == nil {
					sb.WriteByte(' ')
					continue
				}
				idx := clampIndex(int(normOf(rowBins[c])*float64(len(shades)-1)+0.5), len(shades))
				sb.WriteString(shades[idx])
			}
			rows = append(rows, sb.String())
		}
	}

	markChar := "▲"
	if opts.ASCII {
		markChar = "^"
	}
	rows = append(rows, FitLine(strings.Repeat(" ", marker)+styleAccent(opts.Pal).Render(markChar), w))
	return rows, false
}

func rasterizeWaterfallPixels(opts waterfallCanvasOpts, pxW, pxH int, normOf func(float64) float64) []uint8 {
	pix := make([]uint8, pxW*pxH)
	if pxW <= 0 || pxH <= 0 {
		return pix
	}
	cursorPx := clampIndex(opts.CursorPx, pxW)
	floorDB := opts.DefaultDB
	if floorDB == 0 {
		floorDB = -70
	}

	// Top ~25% shows live spectrum trace; remaining rows scroll waterfall history.
	specH := pxH / 4
	if specH < 16 {
		specH = min(pxH/2, 16)
	}
	if specH > 40 {
		specH = 40
	}
	wfallY0 := specH + 1

	liveBins := resampleBinsWithFloor(opts.Bins, pxW, floorDB)
	if specH > 1 && len(liveBins) == pxW {
		for x := 0; x < pxW; x++ {
			hPx := int(normOf(liveBins[x])*float64(specH-1) + 0.5)
			if hPx < 0 {
				hPx = 0
			}
			if hPx >= specH {
				hPx = specH - 1
			}
			topY := specH - 1 - hPx
			for y := topY + 1; y < specH; y++ {
				rel := float64(specH-1-y) / float64(max(1, specH-1))
				cIdx := uint8(8 + int(rel*38))
				pix[y*pxW+x] = cIdx
			}
			pix[topY*pxW+x] = 56
		}
	}
	if specH < pxH {
		for x := 0; x < pxW; x++ {
			pix[specH*pxW+x] = 8
		}
	}

	history := opts.History
	if len(history) == 0 && len(opts.Bins) > 0 {
		history = [][]float64{opts.Bins}
	}
	wfallRows := pxH - wfallY0
	for wy := 0; wy < wfallRows && wy < len(history); wy++ {
		bins := resampleBinsWithFloor(history[wy], pxW, floorDB)
		py := wfallY0 + wy
		rowOff := py * pxW
		for x := 0; x < pxW; x++ {
			idx := uint8(1 + int(normOf(bins[x])*61+0.5))
			if idx > 62 {
				idx = 62
			}
			pix[rowOff+x] = idx
		}
	}

	// 1px tuning cursor crosshair (solid in spectrum, dashed in waterfall so peaks stay readable).
	for y := 0; y < pxH; y++ {
		if y < specH || y%3 == 0 {
			pix[y*pxW+cursorPx] = 63
		}
	}
	return pix
}

func resampleBinsWithFloor(bins []float64, w int, floorDB float64) []float64 {
	if w <= 0 {
		return nil
	}
	if len(bins) == w {
		return bins
	}
	if len(bins) == 0 {
		out := make([]float64, w)
		for i := range out {
			out[i] = floorDB
		}
		return out
	}
	out := make([]float64, w)
	for i := 0; i < w; i++ {
		s := (i * len(bins)) / w
		e := ((i + 1) * len(bins)) / w
		if e <= s {
			e = s + 1
		}
		if e > len(bins) {
			e = len(bins)
		}
		peak := bins[s]
		for k := s + 1; k < e; k++ {
			if bins[k] > peak {
				peak = bins[k]
			}
		}
		out[i] = peak
	}
	return out
}
