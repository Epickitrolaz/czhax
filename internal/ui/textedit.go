package ui

import tea "github.com/charmbracelet/bubbletea"

// TextEdit tracks a rune cursor inside a single-line text field so arrow keys
// can move within a value instead of only appending/deleting at the end.
// Cursor is a rune index in [0, len([]rune(value))].
type TextEdit struct {
	Cursor int
	active bool
}

// End places the cursor after the last rune (used when opening a field).
func (e *TextEdit) End(value string) {
	e.Cursor = len([]rune(value))
	e.active = true
}

// Clamp keeps the cursor inside the current value.
func (e *TextEdit) Clamp(value string) {
	n := len([]rune(value))
	if e.Cursor < 0 {
		e.Cursor = 0
	}
	if e.Cursor > n {
		e.Cursor = n
	}
}

// Insert writes runes at the cursor and advances it.
func (e *TextEdit) Insert(value string, rs []rune) string {
	if len(rs) == 0 {
		return value
	}
	runes := []rune(value)
	e.Clamp(value)
	out := make([]rune, 0, len(runes)+len(rs))
	out = append(out, runes[:e.Cursor]...)
	out = append(out, rs...)
	out = append(out, runes[e.Cursor:]...)
	e.Cursor += len(rs)
	return string(out)
}

// Backspace removes the rune before the cursor.
func (e *TextEdit) Backspace(value string) string {
	runes := []rune(value)
	e.Clamp(value)
	if e.Cursor == 0 || len(runes) == 0 {
		return value
	}
	out := append([]rune(nil), runes[:e.Cursor-1]...)
	out = append(out, runes[e.Cursor:]...)
	e.Cursor--
	return string(out)
}

// Delete removes the rune under the cursor.
func (e *TextEdit) Delete(value string) string {
	runes := []rune(value)
	e.Clamp(value)
	if e.Cursor >= len(runes) {
		return value
	}
	out := append([]rune(nil), runes[:e.Cursor]...)
	out = append(out, runes[e.Cursor+1:]...)
	return string(out)
}

// Move steps the cursor left/right.
func (e *TextEdit) Move(value string, delta int) {
	e.Cursor += delta
	e.Clamp(value)
}

// Home moves the cursor to the start.
func (e *TextEdit) Home() { e.Cursor = 0 }

// Display inserts a visible caret at the cursor for rendering.
func (e *TextEdit) Display(value string) string {
	runes := []rune(value)
	e.Clamp(value)
	out := make([]rune, 0, len(runes)+1)
	out = append(out, runes[:e.Cursor]...)
	out = append(out, '▏')
	out = append(out, runes[e.Cursor:]...)
	return string(out)
}

// HandleKey applies the shared single-line editing keys. accept filters typed
// runes (nil accepts every printable rune). It returns true when the key was
// consumed by the editor.
func (e *TextEdit) HandleKey(value *string, msg tea.KeyMsg, accept func(rune) bool) bool {
	if !e.active {
		// Fields populated by code without an explicit Begin call start with
		// the caret at the end.
		e.End(*value)
	}
	switch msg.Type {
	case tea.KeyLeft:
		e.Move(*value, -1)
		return true
	case tea.KeyRight:
		e.Move(*value, 1)
		return true
	case tea.KeyHome, tea.KeyCtrlA:
		e.Home()
		return true
	case tea.KeyEnd, tea.KeyCtrlE:
		e.End(*value)
		return true
	case tea.KeyBackspace:
		*value = e.Backspace(*value)
		return true
	case tea.KeyDelete:
		*value = e.Delete(*value)
		return true
	case tea.KeyCtrlU:
		*value = ""
		e.Cursor = 0
		return true
	case tea.KeySpace:
		*value = e.Insert(*value, []rune{' '})
		return true
	case tea.KeyRunes:
		if len(msg.Runes) == 0 {
			return false
		}
		rs := make([]rune, 0, len(msg.Runes))
		for _, r := range msg.Runes {
			if r < ' ' || (accept != nil && !accept(r)) {
				continue
			}
			rs = append(rs, r)
		}
		if len(rs) == 0 {
			return true
		}
		*value = e.Insert(*value, rs)
		return true
	}
	return false
}
