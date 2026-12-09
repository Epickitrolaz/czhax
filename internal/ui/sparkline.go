package ui

import (
	"strings"

	"github.com/czhax/czhax/internal/theme"
)

// renderSparkline downsamples a 0..100 value series into a fixed-width bar
// chart with an inverse cursor column.
func renderSparkline(vals []int, cols int, curIdx int, ascii bool, pal theme.Palette) string {
	if len(vals) == 0 || cols <= 0 {
		return ""
	}
	blocks := []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	if ascii {
		blocks = []rune{'.', '_', '-', '=', '+', '*', '#', '@'}
	}
	curCol := curIdx * cols / len(vals)
	if curCol >= cols {
		curCol = cols - 1
	}
	curStyle := styleCursor(pal)
	barStyle := styleSuccess(pal)
	var b strings.Builder
	for c := 0; c < cols; c++ {
		start := c * len(vals) / cols
		end := (c + 1) * len(vals) / cols
		if end <= start {
			end = start + 1
		}
		if end > len(vals) {
			end = len(vals)
		}
		mx := 0
		for i := start; i < end; i++ {
			if vals[i] > mx {
				mx = vals[i]
			}
		}
		idx := mx * (len(blocks) - 1) / 100
		if idx < 0 {
			idx = 0
		}
		if idx >= len(blocks) {
			idx = len(blocks) - 1
		}
		ch := string(blocks[idx])
		if c == curCol {
			b.WriteString(curStyle.Render(ch))
		} else {
			b.WriteString(barStyle.Render(ch))
		}
	}
	return b.String()
}

// renderSpectrumBars draws a multi-row 0..100 bar chart with an accent cursor
// column. It is used by the 2.4 GHz and Sub-GHz spectrum tabs so both get the
// full height of the content pane instead of a single sparkline row.
func renderSpectrumBars(vals []int, cols, rows, curIdx int, ascii bool, pal theme.Palette) []string {
	if cols <= 0 || rows <= 0 || len(vals) == 0 {
		return nil
	}
	blocks := []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	fillCh := "█"
	if ascii {
		blocks = nil
		fillCh = "#"
	}
	barStyle := styleSuccess(pal)
	curStyle := styleAccent(pal)

	colVals := make([]int, cols)
	for c := 0; c < cols; c++ {
		start := c * len(vals) / cols
		end := (c + 1) * len(vals) / cols
		if end <= start {
			end = start + 1
		}
		if end > len(vals) {
			end = len(vals)
		}
		mx := 0
		for i := start; i < end; i++ {
			if vals[i] > mx {
				mx = vals[i]
			}
		}
		if mx < 0 {
			mx = 0
		}
		if mx > 100 {
			mx = 100
		}
		colVals[c] = mx
	}
	curCol := curIdx * cols / len(vals)
	if curCol < 0 {
		curCol = 0
	}
	if curCol >= cols {
		curCol = cols - 1
	}

	out := make([]string, 0, rows)
	for r := 0; r < rows; r++ {
		base := (rows - 1 - r) * 8
		var sb strings.Builder
		for c := 0; c < cols; c++ {
			filled := colVals[c]*rows*8/100 - base
			ch := " "
			if filled >= 8 {
				ch = fillCh
			} else if filled > 0 && blocks != nil {
				idx := filled - 1
				if idx < 0 {
					idx = 0
				}
				if idx >= len(blocks) {
					idx = len(blocks) - 1
				}
				ch = string(blocks[idx])
			} else if filled > 0 {
				ch = "#"
			}
			if c == curCol {
				if ch == " " {
					if ascii {
						ch = "|"
					} else {
						ch = "│"
					}
				}
				sb.WriteString(curStyle.Render(ch))
			} else if ch != " " {
				sb.WriteString(barStyle.Render(ch))
			} else {
				sb.WriteByte(' ')
			}
		}
		out = append(out, sb.String())
	}
	return out
}

// spectrumCursorStep moves the cursor by at least one visible chart column so
// a 315-bin sweep does not need seven key presses to move one cell.
func spectrumCursorStep(bins, cols int) int {
	if bins <= 0 || cols <= 0 {
		return 1
	}
	step := (bins + cols - 1) / cols
	if step < 1 {
		step = 1
	}
	return step
}
