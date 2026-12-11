package tui

import (
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// A read-only refusal is not an error: nothing went wrong, the action was
// only simulated. It is shown as a notice naming what would have happened
// ("Simulated: would archive 12 messages — nothing changed"), never as
// the red error banner with its retry offer.

// readOnlyWouldError carries that text from a command run off the Update
// goroutine back to it, where it becomes a notice. It is
// mailclient.ErrReadOnlyOperationBlocked, so a caller asking whether the
// account refused still gets the answer it always did.
type readOnlyWouldError struct{ text string }

func (e readOnlyWouldError) Error() string { return e.text }

func (e readOnlyWouldError) Is(target error) bool {
	return target == mailclient.ErrReadOnlyOperationBlocked
}

// readOnlyWouldText is the notice text for a simulated action: the verb
// phrase the action knows, how many messages it would have acted on, and
// for a move the destination it was asked for.
func readOnlyWouldText(verb string, count int, dest string) string {
	if dest = strings.TrimSpace(email.SanitizeLine(dest)); dest != "" {
		return fmt.Sprintf("Simulated: would %s %d to %s — nothing changed", verb, count, dest)
	}
	noun := "messages"
	if count == 1 {
		noun = "message"
	}
	return fmt.Sprintf("Simulated: would %s %d %s — nothing changed", verb, count, noun)
}

// readOnlyWould is readOnlyWouldText as an error, for a command's result.
func readOnlyWould(verb string, count int, dest string) error {
	return readOnlyWouldError{readOnlyWouldText(verb, count, dest)}
}

// showReadOnlyWould puts the would-have-happened notice up, clearing any
// error banner it replaces, and returns the tick that redraws when it
// expires.
func (m *tuiModel) showReadOnlyWould(verb string, count int, dest string) tea.Cmd {
	return m.noteReadOnlyWouldText(readOnlyWouldText(verb, count, dest))
}

// noteReadOnlyWouldText puts a would-have-happened text up as the notice
// and returns the tick that redraws when it expires.
func (m *tuiModel) noteReadOnlyWouldText(text string) tea.Cmd {
	m.err, m.showError = nil, false
	return m.showNoticeKind(text, noticeSimulated)
}

// readOnlyWouldTextOf is the notice text err carries, if it is one.
func readOnlyWouldTextOf(err error) (string, bool) {
	var w readOnlyWouldError
	if errors.As(err, &w) {
		return w.text, true
	}
	return "", false
}

// noticeReadOnlyWould turns a readOnlyWouldError a handler received into
// the notice it names, reports whether err was one, and returns the tick
// that redraws when the notice expires for the caller to return.
func (m *tuiModel) noticeReadOnlyWould(err error) (bool, tea.Cmd) {
	text, ok := readOnlyWouldTextOf(err)
	if !ok {
		return false, nil
	}
	return true, m.noteReadOnlyWouldText(text)
}

// pendingVerb is the verb a pending move's notice names.
func pendingVerb(p pendingOpType) string {
	switch p {
	case pendingArchive:
		return "archive"
	case pendingDelete:
		return "delete"
	case pendingSpam:
		return "mark as spam"
	case pendingUnspam:
		return "unspam"
	default:
		return "act on"
	}
}
