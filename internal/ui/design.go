package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/czhax/czhax/internal/theme"
)

// CZHax design language primitives.
//
// The palette roles are the only colors a view may use. These helpers keep the
// same role mapping in every tab so a new screen cannot drift into a different
// accent/muted/danger style.
func styleAccent(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(pal.Accent)
}

func styleAccentPlain(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(pal.Accent)
}

func styleAccentUnderline(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Underline(true).Foreground(pal.Accent)
}

func styleSecondary(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(pal.Secondary)
}

func styleSecondaryBold(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(pal.Secondary)
}

func styleText(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(pal.Text)
}

func styleTextBold(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(pal.Text)
}

func styleMuted(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(pal.Muted)
}

func styleMutedBold(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(pal.Muted)
}

func styleBorder(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(pal.Border)
}

func styleSuccess(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(pal.Success)
}

func styleSuccessBold(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(pal.Success)
}

func styleWarning(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(pal.Warning)
}

func styleWarningBold(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(pal.Warning)
}

func styleDanger(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(pal.Danger)
}

func styleDangerBold(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(pal.Danger)
}

func styleSelected(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.SelectBg)
}

func styleSelectedPlain(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(pal.SelectFg).Background(pal.SelectBg)
}

func styleCursor(pal theme.Palette) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(pal.SelectFg).Background(pal.Accent)
}

// Badge names the only semantic status tokens a view header may show.
type Badge string

const (
	BadgeRun   Badge = "RUN"
	BadgeReady Badge = "RDY"
	BadgeErr   Badge = "ERR"
	BadgeIdle  Badge = "IDLE"
	BadgeOn    Badge = "ON"
	BadgeOff   Badge = "OFF"
)

// RenderBadge renders a semantic status token with the palette role reserved
// for it. Unknown tokens are muted.
func RenderBadge(b Badge, pal theme.Palette) string {
	switch b {
	case BadgeRun:
		return styleWarningBold(pal).Render(string(b))
	case BadgeReady, BadgeOn:
		return styleSuccessBold(pal).Render(string(b))
	case BadgeErr:
		return styleDangerBold(pal).Render(string(b))
	default:
		return styleMuted(pal).Render(string(b))
	}
}

// PaneHeader is the standard content header: an accent title on the left and a
// semantic badge on the right, fitted to exactly w cells.
func PaneHeader(title, badge string, w int, pal theme.Palette) string {
	left := styleAccent(pal).Render(title)
	gap := max(1, w-lipgloss.Width(left)-lipgloss.Width(badge))
	return left + strings.Repeat(" ", gap) + badge
}

// PaneRow renders the canonical "label value" row used by detail panes.
func PaneRow(label, value string, labelW, w int, pal theme.Palette) string {
	if labelW < 1 {
		labelW = 9
	}
	return styleSecondary(pal).Render(" "+FitLine(label, labelW)+" ") +
		styleText(pal).Render(Truncate(value, max(1, w-labelW-2)))
}

// SelectableRow is the only selection treatment in the UI: inverse video when
// the list is focused, accent text when the pane is passive, plain text
// otherwise. Callers pass the row text including its leading marker.
func SelectableRow(text string, selected, focused bool, w int, pal theme.Palette) string {
	switch {
	case selected && focused:
		return styleSelected(pal).Render(FitLine(text, w))
	case selected:
		return styleAccent(pal).Render(FitLine(text, w))
	default:
		return styleText(pal).Render(FitLine(text, w))
	}
}
