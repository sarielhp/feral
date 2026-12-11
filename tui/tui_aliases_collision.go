package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/email"
)

// The naming stage's collision warning: while the typed nickname already
// names another contact, the prompt says so, who holds it, and the _old
// name Ctrl+O would rename theirs to -- splitting the alias browser's
// naming stage (tui_aliases.go) along that seam.

// aliasHolderDisplay names a contact for a status or warning line: its
// display name, else its address, with sender-derived controls stripped.
func aliasHolderDisplay(c contacts.Contact) string {
	name := email.SanitizeLine(strings.TrimSpace(c.Name))
	if name == "" {
		name = email.SanitizeLine(c.PrimaryEmail())
	}
	return name
}

// aliasCollision is the contact, other than the one being named, that the
// typed nickname already names on the loaded book, or nil.
func aliasCollision(b *aliasBrowser) *contacts.Contact {
	nick := strings.TrimSpace(b.nickname)
	if nick == "" || b.book == nil {
		return nil
	}
	return contacts.AliasHolder(b.book, nick, b.picked.PrimaryEmail())
}

// aliasCollisionWarning is the naming stage's warning line while the typed
// nickname collides, or "" when it does not. The other holder is named and
// the _old name displacing it would pick is shown.
func aliasCollisionWarning(b *aliasBrowser) string {
	holder := aliasCollision(b)
	if holder == nil {
		return ""
	}
	nick := email.SanitizeLine(strings.TrimSpace(b.nickname))
	renamedTo := contacts.OldAliasName(b.book, strings.TrimSpace(b.nickname))
	return fmt.Sprintf("⚠ %q already names %s · Enter: keep editing · Ctrl+O: rename theirs to %s and save",
		nick, aliasHolderDisplay(*holder), email.SanitizeLine(renamedTo))
}

// renderAliasNickStage is the naming prompt: the person's name and their
// alias, both editable, the focused field carrying the cursor and a group's
// name shown read-only from its source. The collision warning sits under
// the fields while the typed alias already names another contact. Every
// line is sanitized and cut to the dialog's inner width with the terminal
// truncator the rest of the browser uses, so a long name in any script
// fits the smallest dialog.
func renderAliasNickStage(b aliasBrowser, head, fg, dim lipgloss.Style, inner int) []string {
	b.ensureNameField()
	title := "ALIASES  ▸  name it"
	if b.renaming != "" {
		title = "ALIASES  ▸  edit alias and name"
	}
	lines := []string{
		head.Render(title),
		"",
		fg.Render(truncateTo("  For:    "+aliasTargetLine(b.picked), inner)),
	}
	if b.renaming != "" {
		lines = append(lines, dim.Render(truncateTo("  Was:    "+b.renaming, inner)))
	}
	lines = append(lines, aliasFieldLine("Name:", b.displayName, b.focusedName(), b.nameReadOnly(), inner))
	lines = append(lines, aliasFieldLine("Alias:", b.nickname, !b.focusedName(), false, inner))
	if warning := aliasCollisionWarning(&b); warning != "" {
		lines = append(lines, head.Render(truncateTo("  "+warning, inner)))
	}
	return lines
}

// aliasFieldLine is one field of the naming stage: its label padded to the
// shared column, its value sanitized and cut to the room the dialog leaves
// it, and the cursor when the field is focused. A read-only field -- a
// group's name -- says where its text comes from instead of taking keys.
func aliasFieldLine(label, value string, focused, readOnly bool, inner int) string {
	prefix := "  " + fitTo(label, 6) + "  "
	room := max(1, inner-10)
	value = email.SanitizeLine(value)
	if readOnly {
		suffix := " (from its source)"
		return prefix + truncateTo(value, max(1, room-len(suffix))) + suffix
	}
	cursor := ""
	if focused {
		cursor = "▏"
		room = max(1, room-1)
	}
	return prefix + truncateTo(value, room) + cursor
}
