package tui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/followup"
	"github.com/sarielhp/feral/related"
	"github.com/sarielhp/feral/when"
)

// Q asks "remind me if no reply by ...?" on a message the user sent and
// records the reminder where `msg followup` and the watcher read
// (package followup). It applies only to sent mail: a reminder chases a
// reply to one's own message, and the watcher that checks it looks for
// a reply from someone else in its thread.

// followupNow is the clock the prompt reads a time against; a variable
// so a test can fix the instant.
var followupNow = time.Now

// followupTarget is what Q captured when the prompt opened: the
// message, its account and what the record shows of it. The list can
// change under an open prompt, so none of this is read again at Enter.
type followupTarget struct {
	id        email.ID
	account   string
	messageID email.HeaderID
	subject   string
	sent      time.Time
}

// beginFollowup opens the prompt for the current message. The refusals
// come first, before anything is asked: --dry-run (checked first, as
// snooze does, since it implies --read-only), --read-only and an
// account that refuses changes (beginEmailAction), and mail the user
// did not send, which gets a status line rather than an error: it is
// not a failure, just mail a reminder cannot chase.
func (m *tuiModel) beginFollowup() (tea.Model, tea.Cmd) {
	if m.refuseInSearchView() {
		return m, nil
	}
	if m.isDryRun() && m.currentEmailID() != "" {
		return m, m.showReadOnlyWould("set a follow-up reminder for", 1, "")
	}
	id, ok, cmd := m.beginEmailAction("set a follow-up reminder for")
	if !ok {
		return m, cmd
	}
	em := m.findEmailByID(id)
	if em == nil {
		return m, nil
	}
	if !sentByOwner(em, m.ownAddresses()) {
		m.saveStatus = "Follow-up reminders only apply to sent mail."
		m.saveStatusTime = time.Now()
		return m, nil
	}
	account := em.Account
	if account == "" {
		acc, _ := m.resolveActiveAccount()
		account = acc.Name
	}
	m.followupTarget = &followupTarget{
		id: id, account: account, messageID: em.MessageID,
		subject: em.Subject, sent: em.EmailDate,
	}
	m.followupQuery = ""
	m.inFollowupPrompt = true
	return m, nil
}

// ownAddresses is the session's own addresses (the config's, whichever
// client or modelled config is live), against which a message's From
// is judged the user's own.
func (m *tuiModel) ownAddresses() map[string]bool {
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	if cfg == nil {
		return nil
	}
	return cfg.OwnAddresses()
}

// sentByOwner reports whether em is mail the user sent: its From is
// one of the account's own addresses.
func sentByOwner(em *email.Email, own map[string]bool) bool {
	sender := related.SenderOf(em)
	if sender == "" {
		return false
	}
	for addr := range own {
		if strings.EqualFold(addr, sender) {
			return true
		}
	}
	return false
}

func (m *tuiModel) kFollowupPrompt(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if text, ok := m.kPromptLine(k, &m.followupQuery, &m.inFollowupPrompt); ok {
		return m.executeFollowup(text)
	}
	if !m.inFollowupPrompt {
		// Esc (or an empty Enter) closed the prompt: its target goes
		// with it, so no state outlives the prompt.
		m.followupTarget = nil
	}
	return m, nil
}

// executeFollowup reads the time first, so a mistyped one records
// nothing, then writes the reminder's record.
func (m *tuiModel) executeFollowup(text string) (tea.Model, tea.Cmd) {
	target := m.followupTarget
	m.followupTarget = nil
	if target == nil {
		return m, nil
	}
	now := followupNow()
	due, err := when.Future(text, now)
	if err != nil {
		m.err = fmt.Errorf("follow-up: %w", err)
		m.showError = true
		return m, nil
	}
	if target.account == "" {
		m.err = errors.New("follow-up: the message's account is not known")
		m.showError = true
		return m, nil
	}
	root := m.downloadRoot()
	if root == "" {
		m.err = errors.New("follow-up: no download directory to keep the record in")
		m.showError = true
		return m, nil
	}
	entry := followup.Entry{
		Account: target.account, ID: target.id, MessageID: target.messageID,
		Subject: target.subject, Sent: target.sent, Due: due, Created: now,
	}
	if err := followup.Put(root, entry); err != nil {
		m.err = fmt.Errorf("follow-up: %w", err)
		m.showError = true
		return m, nil
	}
	m.saveStatus = "Reminder set: no reply by " + due.Local().Format("Mon Jan 2 15:04")
	m.saveStatusTime = now
	return m, nil
}
