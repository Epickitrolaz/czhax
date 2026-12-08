package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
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
	curStyle := lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.Accent)
	barStyle := lipgloss.NewStyle().Foreground(pal.Success)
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
