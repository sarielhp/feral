package tui

import (
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sarielhp/feral/terminal"
)

// lineCursor is the cursor of a one-line field and the text it last cut. The
// cursor is counted in runes back from the end of the text, so its zero value
// is the end: code that replaces the text -- opening the field, a completion,
// a contact picked -- leaves the cursor where typing continues without
// knowing it exists.
type lineCursor struct {
	Back int    // runes between the cursor and the end of the text
	Kill string // what Ctrl+K, Ctrl+U, Ctrl+W or Alt+D last cut, for Ctrl+Y
}

// edit applies k to text the way a shell's line editor does and returns the
// new text and whether k was a line-editing key. The keys are readline's:
// Ctrl+A/E (or Home/End) to the ends, Ctrl+B/F (or arrows) a character,
// Alt+B/F (or Ctrl+arrows) a word, Backspace/Ctrl+H and Delete/Ctrl+D erase,
// Ctrl+K/U cut to the end/start, Ctrl+W/Alt+Backspace and Alt+D cut a word,
// Ctrl+Y puts back what was cut. Typed and pasted text goes in at the cursor.
func (c *lineCursor) edit(text string, k tea.KeyMsg) (string, bool) {
	r := []rune(text)
	pos := max(0, len(r)-min(c.Back, len(r)))
	switch k.String() {
	case "ctrl+a", "home":
		pos = 0
	case "ctrl+e", "end":
		pos = len(r)
	case "ctrl+b", "left":
		pos = max(0, pos-1)
	case "ctrl+f", "right":
		pos = min(len(r), pos+1)
	case "alt+b", "ctrl+left":
		pos = wordStart(r, pos)
	case "alt+f", "ctrl+right":
		pos = wordEnd(r, pos)
	case "backspace", "ctrl+h":
		if pos > 0 {
			r, pos = append(r[:pos-1:pos-1], r[pos:]...), pos-1
		}
	case "delete", "ctrl+d":
		if pos < len(r) {
			r = append(r[:pos:pos], r[pos+1:]...)
		}
	case "ctrl+k":
		r = c.cut(r, pos, len(r))
	case "ctrl+u":
		r, pos = c.cut(r, 0, pos), 0
	case "ctrl+w", "alt+backspace":
		start := wordStart(r, pos)
		r, pos = c.cut(r, start, pos), start
	case "alt+d":
		r = c.cut(r, pos, wordEnd(r, pos))
	case "ctrl+y":
		r, pos = insertRunes(r, pos, []rune(c.Kill))
	default:
		if k.Alt || (k.Type != tea.KeyRunes && k.Type != tea.KeySpace) {
			return text, false
		}
		in := k.Runes
		if k.Type == tea.KeySpace {
			in = []rune{' '}
		}
		r, pos = insertRunes(r, pos, singleLine(in))
	}
	c.Back = len(r) - pos
	return string(r), true
}

// cut removes r[from:to], keeping it for Ctrl+Y unless it is empty.
func (c *lineCursor) cut(r []rune, from, to int) []rune {
	if from >= to {
		return r
	}
	c.Kill = string(r[from:to])
	return append(r[:from:from], r[to:]...)
}

// split is the text before and after the cursor, for drawing it.
func (c lineCursor) split(text string) (before, after string) {
	r := []rune(text)
	pos := max(0, len(r)-min(c.Back, len(r)))
	return string(r[:pos]), string(r[pos:])
}

func insertRunes(r []rune, pos int, in []rune) ([]rune, int) {
	out := make([]rune, 0, len(r)+len(in))
	out = append(append(append(out, r[:pos]...), in...), r[pos:]...)
	return out, pos + len(in)
}

// singleLine keeps pasted text on one line: a header field that took a
// newline would end the header there. A line break -- LF, CR (what a
// terminal sends for a pasted newline) or CRLF -- or a tab becomes one
// space; every other control character is dropped.
func singleLine(in []rune) []rune {
	out := make([]rune, 0, len(in))
	for i, ch := range in {
		switch {
		case ch == '\r' && i+1 < len(in) && in[i+1] == '\n':
		case ch == '\n' || ch == '\r' || ch == '\t':
			out = append(out, ' ')
		case unicode.IsControl(ch):
		default:
			out = append(out, ch)
		}
	}
	return out
}

func isWordRune(ch rune) bool { return unicode.IsLetter(ch) || unicode.IsDigit(ch) }

// wordStart is where the word before pos starts, past any separators first.
func wordStart(r []rune, pos int) int {
	for pos > 0 && !isWordRune(r[pos-1]) {
		pos--
	}
	for pos > 0 && isWordRune(r[pos-1]) {
		pos--
	}
	return pos
}

// wordEnd is where the word after pos ends, past any separators first.
func wordEnd(r []rune, pos int) int {
	for pos < len(r) && !isWordRune(r[pos]) {
		pos++
	}
	for pos < len(r) && isWordRune(r[pos]) {
		pos++
	}
	return pos
}

// renderField draws text in style with the cursor where c puts it: the
// character under it in reverse video, or a block past the end.
func renderField(text string, c lineCursor, style lipgloss.Style) string {
	before, after := c.split(text)
	if after == "" {
		return style.Render(before + "█")
	}
	under, size := utf8.DecodeRuneInString(after)
	return style.Render(before) + style.Reverse(true).Render(string(under)) + style.Render(after[size:])
}

// renderFieldWithin is renderField cut to width cells around the cursor, so
// that what is being typed stays on screen in a field longer than its row; an
// ellipsis marks each side that goes on. A width of zero or less is no limit.
func renderFieldWithin(text string, c lineCursor, style lipgloss.Style, width int) string {
	if width <= 0 || terminal.Cells(text)+1 <= width {
		return renderField(text, c, style)
	}
	before, after := c.split(text)
	afterRoom := min(terminal.Cells(after), width/3)
	beforeRoom := max(1, width-afterRoom-1)
	if terminal.Cells(before) > beforeRoom {
		_, tail := terminal.CutLeft(before, max(0, beforeRoom-1))
		before = terminal.Ellipsis + tail
	}
	after = terminal.Truncate(after, max(0, width-terminal.Cells(before)))
	return renderField(before+after, lineCursor{Back: utf8.RuneCountInString(after)}, style)
}
