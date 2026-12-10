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

// RenderInfoBadge renders a compact non-status metadata badge (counts, version,
// hardware tag) for PaneHeader.
func RenderInfoBadge(text string, pal theme.Palette) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return styleMuted(pal).Render(text)
}

// DrillTitle prefixes a sub-screen header title with the canonical back glyph.
func DrillTitle(title string, ascii bool) string {
	arrow := "◂ "
	if ascii {
		arrow = "< "
	}
	return arrow + title
}

// SelectionMarker returns the canonical 2-cell leading marker for list/form rows.
func SelectionMarker(selected, ascii bool) string {
	if !selected {
		return "  "
	}
	if ascii {
		return "> "
	}
	return "▸ "
}

// PaneHeader is the standard content header: an accent title on the left and a
// semantic badge on the right, fitted to exactly w cells without clipping the badge.
func PaneHeader(title, badge string, w int, pal theme.Palette) string {
	return PaneHeaderMarquee(title, badge, w, pal, Marquee{})
}

// PaneHeaderMarquee renders PaneHeader with optional marquee scrolling on an
// overflowing title while always preserving the right-hand badge.
func PaneHeaderMarquee(title, badge string, w int, pal theme.Palette, mq Marquee) string {
	if w <= 0 {
		return ""
	}
	badgeW := lipgloss.Width(badge)
	if badgeW == 0 {
		return styleAccent(pal).Render(mq.FitLine(title, w))
	}
	if badgeW >= w {
		return Truncate(badge, w)
	}
	titleMax := max(1, w-badgeW-1)
	left := styleAccent(pal).Render(mq.Truncate(title, titleMax))
	gap := max(1, w-lipgloss.Width(left)-badgeW)
	return left + strings.Repeat(" ", gap) + badge
}

// PaneRow renders the canonical "label value" row used by detail panes.
func PaneRow(label, value string, labelW, w int, pal theme.Palette) string {
	if labelW < 1 {
		labelW = 8
	}
	valW := max(1, w-labelW-2)
	return PaneRowStyled(label, styleText(pal).Render(Truncate(value, valW)), labelW, w, pal)
}

// PaneRowStyled renders a detail row whose value already carries semantic styling.
func PaneRowStyled(label, styledVal string, labelW, w int, pal theme.Palette) string {
	if labelW < 1 {
		labelW = 8
	}
	_ = w
	return styleSecondary(pal).Render(" "+FitLine(label, labelW)+" ") + styledVal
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

// MenuRow renders a canonical selectable menu item with an optional right-aligned tag.
func MenuRow(label, tag string, selected, focused, ascii bool, tagStyle lipgloss.Style, w int, pal theme.Palette) string {
	pfx := SelectionMarker(selected, ascii)
	if tag == "" {
		return SelectableRow(pfx+label, selected, focused, w, pal)
	}
	tagW := lipgloss.Width(tag)
	labelW := max(4, w-2-tagW-1)
	fittedLabel := FitLine(label, labelW)
	if selected && focused {
		return styleSelected(pal).Render(FitLine(pfx+fittedLabel+" "+tag, w))
	}
	pfxView := pfx
	lblStyle := styleText(pal)
	if selected {
		pfxView = styleAccent(pal).Render(pfx)
		lblStyle = styleAccent(pal)
	}
	return pfxView + lblStyle.Render(fittedLabel) + " " + tagStyle.Render(tag)
}

// FormRow renders a canonical settings/setup row ("▸ Label    Value").
func FormRow(label, value string, labelW int, selected, focused, ascii bool, valStyle lipgloss.Style, w int, pal theme.Palette) string {
	if labelW < 1 {
		labelW = 8
	}
	pfx := SelectionMarker(selected, ascii)
	valW := max(4, w-2-labelW-1)
	lblFitted := FitLine(label, labelW)
	valTrunc := Truncate(value, valW)
	if selected && focused {
		return styleSelected(pal).Render(FitLine(pfx+lblFitted+" "+valTrunc, w))
	}
	pfxView := pfx
	lblStyle := styleSecondary(pal)
	if selected {
		pfxView = styleAccent(pal).Render(pfx)
		lblStyle = styleAccent(pal)
	}
	return pfxView + lblStyle.Render(lblFitted) + " " + valStyle.Render(valTrunc)
}

// RenderInputBox renders the canonical single-line text input field. The
// caret is placed at the end of the value.
func RenderInputBox(buf string, w int, pal theme.Palette, focused bool) string {
	return RenderInputBoxAt(buf, -1, w, pal, focused)
}

// RenderInputBoxAt renders a single-line field with the caret at cursor
// (rune index; -1 means the end). The visible window follows the caret.
func RenderInputBoxAt(buf string, cursor, w int, pal theme.Palette, focused bool) string {
	txt := styleTextBold(pal)
	mut := styleMuted(pal)
	if focused {
		txt = styleSelected(pal)
	}
	fieldW := max(6, w-4)
	runes := []rune(buf)
	if cursor < 0 || cursor > len(runes) {
		cursor = len(runes)
	}
	disp := make([]rune, 0, len(runes)+1)
	disp = append(disp, runes[:cursor]...)
	disp = append(disp, '▏')
	disp = append(disp, runes[cursor:]...)
	start := 0
	if len(disp) > fieldW {
		switch cursor {
		case 0:
			start = 0
		case len(runes):
			start = len(disp) - fieldW
		default:
			start = cursor - fieldW/2
		}
		if start < 0 {
			start = 0
		}
		if start+fieldW > len(disp) {
			start = len(disp) - fieldW
		}
	}
	end := min(len(disp), start+fieldW)
	return mut.Render("> ") + txt.Render(FitLine(string(disp[start:end]), fieldW))
}

// PromptOpts configures RenderPrompt for single-line text input modals.
type PromptOpts struct {
	Title     string
	Badge     string
	Subtitle  string
	Value     string
	Cursor    int
	CursorSet bool
	Extra     string
	Err       string
	Focused   bool
}

// RenderPrompt renders the canonical text-input prompt screen inside w x h.
func RenderPrompt(opts PromptOpts, w, h int, pal theme.Palette, mq Marquee) []string {
	badge := opts.Badge
	if badge == "" {
		badge = RenderInfoBadge("EDIT", pal)
	}
	lines := []string{
		PaneHeaderMarquee(opts.Title, badge, w, pal, mq),
	}
	if opts.Subtitle != "" {
		lines = append(lines, styleSecondary(pal).Render(" "+mq.Truncate(opts.Subtitle, max(4, w-1))))
	}
	cursor := -1
	if opts.CursorSet {
		cursor = opts.Cursor
	}
	lines = append(lines, RenderInputBoxAt(opts.Value, cursor, w, pal, opts.Focused))
	if opts.Extra != "" {
		lines = append(lines, styleMuted(pal).Render(" "+mq.Truncate(opts.Extra, max(4, w-1))))
	}
	if opts.Err != "" {
		lines = append(lines, styleDangerBold(pal).Render(" "+mq.Truncate(opts.Err, max(4, w-1))))
	}
	return mq.SplitLinesPadded(lines, w, h)
}

// ConfirmOpts configures RenderConfirm for destructive or transmit confirmations.
type ConfirmOpts struct {
	Title   string
	Warning string
	Detail  string
	Safety  string
	Verb    string
	Focused bool
	ASCII   bool
}

// RenderConfirm renders the canonical two-step confirmation screen inside w x h.
func RenderConfirm(opts ConfirmOpts, w, h int, pal theme.Palette, mq Marquee) []string {
	verb := opts.Verb
	if verb == "" {
		verb = "Confirm"
	}
	lines := []string{
		PaneHeaderMarquee(opts.Title, styleWarningBold(pal).Render("CONFIRM"), w, pal, mq),
	}
	if opts.Warning != "" {
		lines = append(lines, styleWarningBold(pal).Render(mq.Truncate("! "+opts.Warning, w)))
	}
	if opts.Detail != "" {
		lines = append(lines, styleText(pal).Render(mq.Truncate(opts.Detail, w)))
	}
	if opts.Safety != "" {
		lines = append(lines, styleMuted(pal).Render(mq.Truncate(opts.Safety, w)))
	}
	action := SelectionMarker(true, opts.ASCII) + "[y/Enter] " + verb + "   [n/Esc] Cancel"
	lines = append(lines, SelectableRow(action, true, opts.Focused, w, pal))
	return mq.SplitLinesPadded(lines, w, h)
}
