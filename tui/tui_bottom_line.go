package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/keymap"
	"github.com/sarielhp/feral/terminal"
)

// The bottom line of the message list: the key hints, or while one is open
// the tagged-set menu or the ;a destination prompt in its place. It is one
// row, counted by bannerLines, so the list loses exactly that row. It is
// drawn only by the list screens: not in the message view, and not under
// a dialog drawn over the list (see bottomLineVisible).

// keyHintsEnabled reports the tui_key_hints preference. The session config
// (m.cfg) is the one the loader filled from config.json, the client's
// per-account config may not carry presentation prefs at all, so either
// saying yes turns the line on; explicit false in the file leaves both
// clear and the line off.
func (m *tuiModel) keyHintsEnabled() bool {
	if m.cfg != nil && m.cfg.TuiKeyHints {
		return true
	}
	return m.Config() != nil && m.Config().TuiKeyHints
}

// reservedKeyHint is the display form of the first reserved key (in
// reservedHelpOrder) with the given meaning: "f" for the folder tree, "h"
// for help. Those keys cannot be remapped, so this is not a literal key
// string of our own but the table's, in the order it is listed.
func (m *tuiModel) reservedKeyHint(what string) string {
	reserved := reservedKeys()
	fallback := ""
	for _, k := range reservedHelpOrder {
		if reserved[k] != what {
			continue
		}
		if fallback == "" {
			fallback = k
		}
		// The one-letter key is the hint a person looks for ("h", not
		// F1, for help); longer keys are only the fallback.
		if len([]rune(k)) == 1 {
			return keymap.Display(k)
		}
	}
	return keymap.Display(fallback)
}

// listHintParts are the hint line's entries, each "<key> <label>" with the
// key the action is bound to now, so a remapped key shows its own key. The
// exit hints -- help and the folder tree -- come first, so dropping whole
// entries from the end at a narrow width keeps them longest.
func (m *tuiModel) listHintParts() []string {
	var parts []string
	if k := m.reservedKeyHint("help"); k != "" {
		parts = append(parts, fmt.Sprintf("%s help", k))
	}
	if k := m.reservedKeyHint("the folder tree"); k != "" {
		parts = append(parts, fmt.Sprintf("%s folders", k))
	}
	for _, item := range []struct{ action, label string }{
		{"archive", "archive"},
		{"snooze", "snooze"},
		{"triage", "triage"},
		{"tag_pattern", "tag"},
		{"search", "filter"},
	} {
		if k := m.keyHint(groupList, item.action); k != "" {
			parts = append(parts, fmt.Sprintf("%s %s", k, item.label))
		}
	}
	return parts
}

// listPositionText is the cursor position on the list, "12/30".
func (m *tuiModel) listPositionText() string {
	total := len(m.emails)
	if total == 0 {
		return "0/0"
	}
	pos := max(0, min(m.eIdx, total-1)) + 1
	return fmt.Sprintf("%d/%d", pos, total)
}

// fitHintParts lays prefix and parts out on one line of at most width
// cells, dropping whole parts from the end until it fits: a hint cut
// mid-word cannot be read.
func fitHintParts(prefix string, parts []string, width int) string {
	for len(parts) > 0 && terminal.Cells(prefix+strings.Join(parts, " · ")) > width {
		parts = parts[:len(parts)-1]
	}
	return prefix + strings.Join(parts, " · ")
}

// listHintLine is the key hints with the cursor position right-aligned in
// width cells, fitted on plain text before any styling.
func (m *tuiModel) listHintLine(width int) string {
	pos := m.listPositionText()
	if terminal.Cells(pos) >= width {
		return terminal.Truncate(pos, width)
	}
	left := fitHintParts(" ", m.listHintParts(), width-terminal.Cells(pos)-1)
	return left + strings.Repeat(" ", max(0, width-terminal.Cells(left)-terminal.Cells(pos))) + pos
}

// tagPrefixLine is the tagged-set menu on the bottom line, whole entries
// only: what fits is shown, the rest waits for a wider terminal (and F1).
func (m *tuiModel) tagPrefixLine(width int) string {
	parts := []string{"E:archive", "d:delete", "s:move", "a:to account", "m:read",
		"M:unread", "S:spam", "v:save", "x:mbox", "n:screener"}
	return fitHintParts(" ; ", parts, width)
}

// movePromptLine is the ;a destination prompt on the bottom line. The
// typed destination always shows its tail, scrolled left past the label
// when it is longer than the line, with the cursor after it.
func (m *tuiModel) movePromptLine(width int) string {
	prefix := fmt.Sprintf(" Move %d to [account:]folder: ", m.countTagged())
	typed := email.SanitizeLine(m.moveQuery)
	full := prefix + typed + "█"
	if terminal.Cells(prefix)+1 > width {
		return terminal.TruncateLeft(full, width)
	}
	_, visible := terminal.CutLeft(typed, width-terminal.Cells(prefix)-1)
	return prefix + visible + "█"
}

// bottomLinePlain is the bottom line's text for the state on screen, or
// "" when there is none. Caller has checked bottomLineVisible.
func (m *tuiModel) bottomLinePlain(width int) string {
	if width < 1 {
		return ""
	}
	switch {
	case m.inTagPrefix:
		return m.tagPrefixLine(width)
	case m.inMovePrompt:
		return m.movePromptLine(width)
	default:
		return m.listHintLine(width)
	}
}

// bottomLineVisible reports whether the bottom line is drawn now: in the
// message list (the ; menu and move prompt replace the hints while open),
// and not in the message view, triage, or under a dialog.
func (m *tuiModel) bottomLineVisible() bool {
	if m.mode != modeIndex || m.triageOpen {
		return false
	}
	if m.inTagPrefix || m.inMovePrompt {
		return true
	}
	if !m.keyHintsEnabled() {
		return false
	}
	if m.overlayBase {
		return true
	}
	switch m.drawnLayer().id {
	case scrList, scrListSearch:
		return true
	}
	return false
}

// renderBottomLine draws bottomLinePlain styled, padded to the full
// width: dim for the hints, the prompt colours for the ; menu and the
// move prompt it replaces.
func (m *tuiModel) renderBottomLine() string {
	plain := m.bottomLinePlain(m.width)
	if plain == "" {
		return ""
	}
	style := lipgloss.NewStyle().Width(m.width).MaxWidth(m.width).MaxHeight(1).
		Foreground(lipgloss.Color("#888888"))
	if m.inTagPrefix || m.inMovePrompt {
		style = lipgloss.NewStyle().Width(m.width).MaxWidth(m.width).MaxHeight(1).
			Foreground(lipgloss.Color("#ffd700")).Background(lipgloss.Color("#331133")).Bold(true)
	}
	return style.Render(plain)
}
