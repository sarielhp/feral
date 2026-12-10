package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// keyOf turns a key name, as k.String() spells it, into the KeyMsg a
// terminal produces; anything else is typed text.
func keyOf(name string) tea.KeyMsg {
	named := map[string]tea.KeyMsg{
		"ctrl+a": {Type: tea.KeyCtrlA}, "ctrl+e": {Type: tea.KeyCtrlE}, "ctrl+b": {Type: tea.KeyCtrlB},
		"ctrl+f": {Type: tea.KeyCtrlF}, "ctrl+d": {Type: tea.KeyCtrlD}, "ctrl+h": {Type: tea.KeyCtrlH},
		"ctrl+k": {Type: tea.KeyCtrlK}, "ctrl+u": {Type: tea.KeyCtrlU}, "ctrl+w": {Type: tea.KeyCtrlW},
		"ctrl+y": {Type: tea.KeyCtrlY}, "left": {Type: tea.KeyLeft}, "right": {Type: tea.KeyRight},
		"home": {Type: tea.KeyHome}, "end": {Type: tea.KeyEnd}, "backspace": {Type: tea.KeyBackspace},
		"delete": {Type: tea.KeyDelete}, "ctrl+left": {Type: tea.KeyCtrlLeft}, "ctrl+right": {Type: tea.KeyCtrlRight},
		"alt+b": {Type: tea.KeyRunes, Runes: []rune{'b'}, Alt: true}, "alt+f": {Type: tea.KeyRunes, Runes: []rune{'f'}, Alt: true},
		"alt+d": {Type: tea.KeyRunes, Runes: []rune{'d'}, Alt: true}, "alt+backspace": {Type: tea.KeyBackspace, Alt: true},
		"space": {Type: tea.KeySpace, Runes: []rune{' '}},
	}
	if k, ok := named[name]; ok {
		return k
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
}

func TestLineCursorEdit(t *testing.T) {
	tests := []struct {
		name, start string
		keys        []string
		want        string // the text with | at the cursor
	}{
		{"typing appends", "ab", []string{"c"}, "abc|"},
		{"ctrl+a then type", "world", []string{"ctrl+a", "hello", "space"}, "hello |world"},
		{"home and end", "abc", []string{"home", "x", "end", "y"}, "xabcy|"},
		{"ctrl+e after moving", "abc", []string{"ctrl+a", "ctrl+e", "!"}, "abc!|"},
		{"arrows and ctrl+b/f", "abcd", []string{"left", "left", "ctrl+b", "ctrl+f", "X"}, "abX|cd"},
		{"left stops at start", "ab", []string{"left", "left", "left", "_"}, "_|ab"},
		{"backspace mid-line", "abcd", []string{"left", "backspace"}, "ab|d"},
		{"backspace a whole Hebrew letter", "שלום", []string{"backspace"}, "שלו|"},
		{"ctrl+h is backspace", "ab", []string{"ctrl+h"}, "a|"},
		{"delete and ctrl+d", "abcd", []string{"home", "delete", "ctrl+d"}, "|cd"},
		{"ctrl+k cuts to end, ctrl+y puts back", "hello world", []string{"ctrl+a", "alt+f", "ctrl+k", "home", "ctrl+y"}, " world|hello"},
		{"ctrl+u cuts to start", "hello world", []string{"alt+b", "ctrl+u"}, "|world"},
		{"ctrl+w cuts the word before", "a@b.com, carol", []string{"ctrl+w"}, "a@b.com, |"},
		{"alt+backspace is ctrl+w", "one two", []string{"alt+backspace"}, "one |"},
		{"alt+d cuts the word after", "one two three", []string{"ctrl+a", "alt+f", "alt+d"}, "one| three"},
		{"alt+b/f by word", "re: the plan", []string{"alt+b", "alt+b", "X", "alt+f", "Y"}, "re: XtheY| plan"},
		{"ctrl+arrows by word", "one two", []string{"ctrl+left", "ctrl+left", "ctrl+right", "!"}, "one!| two"},
		{"paste inserts at cursor on one line", "ab", []string{"left", "x\ny\tz\rw\r\nv\x07"}, "ax y z w v|b"},
		{"unbound alt letter types nothing", "ab", []string{"alt+q"}, "ab|"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var c lineCursor
			text := tc.start
			for _, name := range tc.keys {
				k := keyOf(name)
				if name == "alt+q" {
					k = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}, Alt: true}
				}
				text, _ = c.edit(text, k)
			}
			before, after := c.split(text)
			if got := before + "|" + after; got != tc.want {
				t.Errorf("after %v: %q; want %q", tc.keys, got, tc.want)
			}
		})
	}
}

func TestLineCursorLeavesOtherKeys(t *testing.T) {
	var c lineCursor
	for _, k := range []tea.KeyMsg{{Type: tea.KeyEnter}, {Type: tea.KeyEsc}, {Type: tea.KeyTab}, {Type: tea.KeyF5}} {
		if text, ok := c.edit("ab", k); ok || text != "ab" {
			t.Errorf("%s: edit = %q, %v; want it left to the caller", k, text, ok)
		}
	}
}

// The subject field takes readline keys through the compose screen, draws its
// cursor where it is, and Enter stores the edited text.
func TestComposeFieldLineEditing(t *testing.T) {
	m, _, _ := setupTestComposeModel(t, false)
	m.mode = modeCompose
	m.width, m.height = 120, 40
	m.compose = &composeState{AccountName: "Personal", From: "user@personal.com", Subject: "plan"}

	press(m, "s")
	for _, name := range []string{"ctrl+a", "the", "space", "ctrl+e", "!"} {
		_, _ = m.Update(keyOf(name))
	}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("new\n"), Paste: true})
	_, _ = m.Update(keyOf("alt+b"))
	if m.compose.FieldInput != "the plan!new " {
		t.Fatalf("field = %q; want %q", m.compose.FieldInput, "the plan!new ")
	}
	if screen := ansi.Strip(m.View()); !strings.Contains(screen, "the plan!new ") || strings.Contains(screen, "new █") {
		t.Errorf("cursor not drawn on the word it is on; screen:\n%s", screen)
	}
	_, _ = m.Update(keyOf("ctrl+k"))
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.compose.Subject != "the plan!" || m.compose.FieldCursor.Back != 0 {
		t.Errorf("subject = %q, cursor back %d; want %q at the end", m.compose.Subject, m.compose.FieldCursor.Back, "the plan!")
	}
}
