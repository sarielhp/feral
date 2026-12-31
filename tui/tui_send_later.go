package tui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/outbox"
	"github.com/sarielhp/feral/when"
)

// Ctrl+Y in compose asks "send when?" and queues the message for that time
// through the outbox's scheduled path (format 2, outbox/scheduled/), exactly
// what `feral msg send --at` does: the message is built now, dated when it is
// due, and written by outbox.EnqueueEntry, the one writer runner's queueing
// also uses. Ctrl+Y is free on the compose review screen -- its only other
// meaning is readline's yank, inside a header field being edited, which is
// reached first there.
//
// sendLaterNow is the clock the prompt reads a time against; a variable so a
// test can fix the instant a form like "+2h" is read at.
var sendLaterNow = time.Now

// beginSendLater opens the prompt. The refusals come first, before anything
// is asked: queueing now would be undone by the next run without the flag.
func (m *tuiModel) beginSendLater() (tea.Model, tea.Cmd) {
	if refusal := m.sendLaterRefusal(); refusal != "" {
		m.err = errors.New(refusal)
		m.showError = true
		return m, nil
	}
	m.inSendLaterPrompt = true
	m.sendLaterQuery = ""
	m.sendLaterErr = ""
	// The prompt is this send's confirmation: an empty subject is filled as y
	// fills it, and the prompt shows it (sendLaterSubjectNote).
	if strings.TrimSpace(m.compose.Subject) == "" {
		return m, m.autoSubject()
	}
	return m, nil
}

// sendLaterSubjectNote is what the prompt says of a message whose subject the
// user has not read, or that would go out with something missing.
func sendLaterSubjectNote(c *composeState) string {
	if c == nil {
		return ""
	}
	noSubject := strings.TrimSpace(c.Subject) == ""
	if reason := emptyFieldsReason(noSubject, strings.TrimSpace(c.Body) == ""); reason != "" {
		return reason
	}
	if c.SubjectGenerated {
		return sendConfirmSubjectLine(c)
	}
	return ""
}

// sendLaterRefusal is why this message may not be queued to send later, or
// "" when it may. --dry-run is checked first, as snooze does: it implies
// --read-only in a real run, whose refusal would not say what a dry run
// would have done. The read-only and account wordings are the ones
// `send --queue`/`send --at` give (runner.refuseQueueReadOnly).
func (m *tuiModel) sendLaterRefusal() string {
	if m.isDryRun() {
		return "--dry-run: would queue this message to send later; nothing queued"
	}
	if m.sessionReadOnly() {
		return "queueing refused under --read-only: the next run without it would send the message"
	}
	if name, refuses := m.sendLaterAccountRefused(); refuses {
		return fmt.Sprintf("queueing refused: account %s is read-only", name)
	}
	if err := m.composeSendAddressRefusal(); err != nil {
		return err.Error()
	}
	return ""
}

// sessionReadOnly reports whether the run as a whole is read-only, as
// opposed to one account being so.
func (m *tuiModel) sessionReadOnly() bool {
	if m.cfg != nil && m.cfg.ReadOnly {
		return true
	}
	if c := m.Config(); c != nil && c.ReadOnly {
		return true
	}
	return false
}

// sendLaterAccountRefused reports whether the account this compose session
// sends from refuses changes: the account itself (its read_only, or a type
// read-only by construction), the session around it, or the client it would
// send through. The name is that account's, for the refusal.
func (m *tuiModel) sendLaterAccountRefused() (string, bool) {
	name := m.sendLaterAccountName()
	if m.accountRefusesChanges(name) {
		return name, true
	}
	if client := m.composeClient(); client != nil && mailclient.Refuses(client) {
		return name, true
	}
	return "", false
}

// sendLaterAccountName is the sending account of the open session: the name
// it carries, then the account at its index, then the client's selection.
func (m *tuiModel) sendLaterAccountName() string {
	if m.compose != nil {
		if m.compose.AccountName != "" {
			return m.compose.AccountName
		}
		accounts := m.getAccounts()
		if m.compose.AccountIndex >= 0 && m.compose.AccountIndex < len(accounts) {
			return accounts[m.compose.AccountIndex].Name
		}
	}
	if c := m.Config(); c != nil && c.SelectedAccount != "" {
		return string(c.SelectedAccount)
	}
	accounts := m.getAccounts()
	if idx := m.currentAccountIndex(); idx >= 0 && idx < len(accounts) {
		return accounts[idx].Name
	}
	return ""
}

// closeSendLaterPrompt returns to the compose screen as it was: the typed
// time and its error are gone, the message untouched.
func (m *tuiModel) closeSendLaterPrompt() {
	m.inSendLaterPrompt = false
	m.sendLaterQuery = ""
	m.sendLaterErr = ""
}

// kSendLaterPrompt takes the keys while the prompt is open. Enter reads the
// time with when.Future, the forms `msg send --at` reads; one it cannot read
// -- or one already past -- is shown in the prompt and the prompt stays open
// with its text, so the time can be fixed rather than retyped. Esc leaves
// the compose session unchanged.
func (m *tuiModel) kSendLaterPrompt(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.compose == nil {
		m.closeSendLaterPrompt()
		m.showList()
		return m, nil
	}
	s := k.String()
	switch {
	case k.Type == tea.KeyEsc || s == "esc":
		m.closeSendLaterPrompt()
		return m, nil
	case k.Type == tea.KeyEnter || s == "enter":
		return m.submitSendLater()
	case k.Type == tea.KeyBackspace || s == "backspace" || s == "ctrl+h":
		runes := []rune(m.sendLaterQuery)
		if len(runes) > 0 {
			m.sendLaterQuery = string(runes[:len(runes)-1])
		}
		m.sendLaterErr = ""
	case k.Type == tea.KeySpace:
		m.sendLaterQuery += " "
		m.sendLaterErr = ""
	default:
		if len(k.Runes) > 0 {
			m.sendLaterQuery += string(singleLine(k.Runes))
			m.sendLaterErr = ""
		}
	}
	return m, nil
}

// submitSendLater reads the typed time. An unreadable one keeps the prompt
// open with the error in it; a readable one closes it and queues.
func (m *tuiModel) submitSendLater() (tea.Model, tea.Cmd) {
	due, err := when.Future(m.sendLaterQuery, sendLaterNow())
	if err != nil {
		m.sendLaterErr = err.Error()
		return m, nil
	}
	m.closeSendLaterPrompt()
	return m.executeSendLater(due)
}

// executeSendLater builds the message exactly as an immediate send builds it
// -- the same ComposeMessage.Build (the signature is already in the body the
// template signed), the same PGP protection, the same account -- dated when
// it is due, as `send --at` dates a built message, and queues it through
// outbox.EnqueueEntry. The session then closes as after a successful send:
// the local draft is retired, the server copy with it, and nothing is
// recorded as sent -- no replied mark, no recorded recipients -- because
// nothing has been sent yet.
func (m *tuiModel) executeSendLater(due time.Time) (tea.Model, tea.Cmd) {
	if m.compose == nil {
		return m, nil
	}
	if refusal := m.sendLaterRefusal(); refusal != "" {
		m.err = errors.New(refusal)
		m.showError = true
		return m, nil
	}
	raw, err := m.buildComposeRFC822At(due)
	if err != nil {
		m.err = fmt.Errorf("failed to compose email: %w", err)
		m.showError = true
		return m, nil
	}
	acc, err := cfg_g.Lookup(m.getAccounts(), m.sendLaterAccountName())
	if err != nil {
		m.err, m.showError = err, true
		return m, nil
	}
	entry := outbox.Entry{
		Sender: outbox.SenderFor(*acc),

		Account:   m.sendLaterAccountName(),
		To:        recipientAddresses(m.compose.To),
		Subject:   m.compose.Subject,
		SendAfter: due,
	}
	if _, err := outbox.EnqueueEntry(outbox.Dir(m.sendLaterRoot()), entry, raw); err != nil {
		m.err = fmt.Errorf("queueing email to outbox: %w", err)
		m.showError = true
		return m, nil
	}
	return m.retireAfterScheduling(due)
}

// retireAfterScheduling closes the session as after a successful send, with
// the status saying when the queued message is due.
func (m *tuiModel) retireAfterScheduling(due time.Time) (tea.Model, tea.Cmd) {
	session := m.composeSession()
	draftPath := m.compose.DraftPath
	_ = cleanupLocalDraft(draftPath, m.compose.draftRevision)
	req := syncRequest{kind: syncRetire, client: m.composeClient(), encrypted: m.compose.Encrypt}
	standalone := m.standaloneCompose
	m.showList()
	m.compose = nil
	m.saveStatus = "Scheduled for " + due.Local().Format("Mon 2006-01-02 15:04 MST")
	m.saveStatusTime = time.Now()
	if standalone {
		return m, m.requestQuitAfterSync(session, req)
	}
	return m, m.requestSync(session, req)
}

// sendLaterRoot is the download directory the outbox lives in: the root
// config's, whichever account the message sends from, as the drafts and the
// snooze record are.
func (m *tuiModel) sendLaterRoot() string { return m.downloadRoot() }
