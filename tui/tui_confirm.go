package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
)

// removeConfirmation is the dialog that d and S (and ;d and ;S on the tagged
// messages) open before a message goes to Trash or Spam: one stray key used
// to file it away at once. The dialog names what it will act on when it
// opens; y or Enter does it, any other key keeps the message.
type removeConfirmation struct {
	pending pendingOpType // pendingDelete or pendingSpam
	target  email.ID      // the message; empty for the tagged messages
	count   int           // how many messages the dialog names
	subject string        // the message's subject, as the dialog shows it
}

// confirmDeleteCurrent is d: it asks before deleting the current message.
func (m *tuiModel) confirmDeleteCurrent() (tea.Model, tea.Cmd) {
	if m.refuseInSearchView() {
		return m, nil
	}
	return m.openRemoveConfirm(pendingDelete)
}

// confirmSpamCurrent is S: it asks before marking the current message spam.
func (m *tuiModel) confirmSpamCurrent() (tea.Model, tea.Cmd) {
	if m.refuseInSearchView() {
		return m, nil
	}
	return m.openRemoveConfirm(pendingSpam)
}

// openRemoveConfirm opens the dialog for the current message. What would be
// refused -- no message, --read-only -- is refused now, not after asking.
func (m *tuiModel) openRemoveConfirm(pending pendingOpType) (tea.Model, tea.Cmd) {
	targetID, ok, cmd := m.beginEmailAction(pendingVerb(pending))
	if !ok {
		return m, cmd
	}
	subject := "(no subject)"
	if em := m.findEmailByID(targetID); em != nil && strings.TrimSpace(em.Subject) != "" {
		subject = em.Subject
	}
	m.removeConfirm = &removeConfirmation{pending: pending, target: targetID, count: 1, subject: subject}
	return m, nil
}

// confirmBulkTagged opens the dialog for the tagged messages. With nothing
// tagged, or a refusal due, the bulk action itself says so.
func (m *tuiModel) confirmBulkTagged(pending pendingOpType) (tea.Model, tea.Cmd) {
	n := m.countTagged()
	if n == 0 || m.isReadOnly() || isSearchView(m.currentF) {
		return m.runBulkRemoval(pending)
	}
	m.removeConfirm = &removeConfirmation{pending: pending, count: n}
	return m, nil
}

// runBulkRemoval performs the confirmed action on the tagged messages.
func (m *tuiModel) runBulkRemoval(pending pendingOpType) (tea.Model, tea.Cmd) {
	if pending == pendingSpam {
		return m.bulkSpamTagged()
	}
	return m.bulkDeleteTagged()
}

// kRemoveConfirm owns the keys while the dialog is open.
func (m *tuiModel) kRemoveConfirm(s string) (tea.Model, tea.Cmd) {
	c := m.removeConfirm
	m.removeConfirm = nil
	if c == nil || (s != "y" && s != "Y" && s != "enter") {
		return m, nil
	}
	if c.target == "" {
		return m.runBulkRemoval(c.pending)
	}
	// The dialog keeps the list from reloading, but the message is checked
	// again: acting on whatever row now sits under the cursor would be worse
	// than doing nothing.
	if m.findEmailByID(c.target) == nil {
		m.err = fmt.Errorf("the message is no longer in the list; nothing was changed")
		m.showError = true
		return m, nil
	}
	if c.pending == pendingSpam {
		return m.spamEmail(c.target)
	}
	return m.removeEmail(c.target, pendingDelete, m.cmdDelete)
}

// removeConfirmBox is the dialog, drawn over the dimmed screen.
func removeConfirmBox(m *tuiModel) string {
	c := m.removeConfirm
	if c == nil {
		return ""
	}
	// format names the messages: "this message" or "2 tagged messages".
	format, color := "Delete %s?", "#ff5555"
	if c.pending == pendingSpam {
		format, color = "Mark %s as spam?", "#ffaa00"
	}
	width := min(60, max(24, m.width-8))
	var what string
	switch {
	case c.target == "" && c.count == 1:
		what = fmt.Sprintf(format, "1 tagged message")
	case c.target == "":
		what = fmt.Sprintf(format, fmt.Sprintf("%d tagged messages", c.count))
	default:
		subject := terminal.Truncate(strings.Join(strings.Fields(email.StripEscapeSequences(c.subject)), " "), width-6)
		what = fmt.Sprintf(format, "this message") + "\n\n" + email.BidiDisplay(subject)
	}
	hints := markHints("[y/Enter] Yes     [any other key] No",
		hint{"[y/Enter] Yes", "y"}, hint{"[any other key] No", "esc"})
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(color)).Padding(1, 3).
		Background(lipgloss.Color("#2b2b2b")).
		Render(strings.Join([]string{
			lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(color)).Render(what),
			"",
			hints,
		}, "\n"))
}
