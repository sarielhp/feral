package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/email"
)

// removeConfirmation is the dialog that d and S (and ;d and ;S on the tagged
// messages) open before a message goes to Trash or Spam: one stray key used
// to file it away at once. The dialog names what it will act on when it
// opens; y/Y does it, n/N/Esc/Enter keeps the message, and any other key
// leaves the question open.
type removeConfirmation struct {
	pending pendingOpType // pendingDelete or pendingSpam
	target  email.ID      // the message; empty for the tagged messages
	count   int           // how many messages the dialog names
	subject string        // the message's subject, as the dialog shows it
	sender  string        // the message's sender, above the subject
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
	subject, sender := "(no subject)", "(unknown sender)"
	if em := m.findEmailByID(targetID); em != nil {
		if strings.TrimSpace(em.Subject) != "" {
			subject = em.Subject
		}
		if s := confirmSenderText(em); s != "" {
			sender = s
		}
	}
	m.removeConfirm = &removeConfirmation{pending: pending, target: targetID, count: 1, subject: subject, sender: sender}
	return m, nil
}

// confirmSenderText is a message's From header as a dialog shows it, or "".
func confirmSenderText(em *email.Email) string {
	sender := email.FormatSenderVerbose(em.FromRaw)
	if strings.TrimSpace(sender) == "" {
		sender = em.FromEmail
	}
	return strings.TrimSpace(sender)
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

// kRemoveConfirm owns the keys while the dialog is open: y/Y acts, n/N/Esc/
// Enter cancels, and every other key is swallowed so the question stays.
func (m *tuiModel) kRemoveConfirm(s string) (tea.Model, tea.Cmd) {
	c := m.removeConfirm
	if c == nil {
		return m, nil
	}
	switch confirmAnswerString(s) {
	case confirmKeyNone:
		return m, nil
	case confirmKeyNo:
		m.removeConfirm = nil
		return m, nil
	}
	m.removeConfirm = nil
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
	format, verb, severity := "Delete %s?", "Delete", confirmDestructive
	if c.pending == pendingSpam {
		format, verb, severity = "Mark %s as spam?", "Mark spam", confirmWarning
	}
	d := confirmDialog{title: fmt.Sprintf(format, confirmTargetName(c)), verb: verb, severity: severity}
	if c.target != "" {
		d.body = []confirmBodyLine{
			{text: "From: " + confirmCleanLine(c.sender), bidi: true},
			{text: confirmCleanLine(c.subject), bidi: true},
		}
	}
	return d.render(m.width, m.height)
}

// confirmTargetName is what the dialog calls its target: "this message", or
// the tagged count.
func confirmTargetName(c *removeConfirmation) string {
	switch {
	case c.target != "":
		return "this message"
	case c.count == 1:
		return "1 tagged message"
	default:
		return fmt.Sprintf("%d tagged messages", c.count)
	}
}

// confirmCleanLine collapses a sender-controlled line to one safe line:
// terminal escapes removed and whitespace folded, ready for BidiDisplay and
// wrapping by the shared dialog.
func confirmCleanLine(s string) string {
	return strings.Join(strings.Fields(email.StripEscapeSequences(s)), " ")
}
