package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/snooze"
	"github.com/sarielhp/feral/when"
)

// H (hide until) snoozes the message under the cursor, or the open one: a prompt asks
// until when, read as `msg snooze --until` reads it, and the message moves to
// its account's Snoozed folder under a busy notice, through the same
// snooze.Snooze the command line uses. The watcher this TUI runs brings it
// back to the inbox, unread, when the time comes.

const loadSnoozing = "Snoozing..."

// snoozeNow is the clock the snooze prompt reads and its example is built
// from; a variable so a test can fix the instant.
var snoozeNow = time.Now

// snoozeTarget is what H captured when the prompt opened: the message, the
// plan that says which account and folder it is in, and what the record
// shows of it. The list can change under an open prompt, so none of this is
// read again at Enter.
type snoozeTarget struct {
	id      email.ID
	plan    actionPlan
	subject string
	from    string
}

// snoozeDoneMsg reports a snooze from the prompt. stayed is true when the
// message was already in the Snoozed folder, so only its time changed and its
// row stays where it is.
type snoozeDoneMsg struct {
	id     email.ID
	until  time.Time
	stayed bool
	undo   *undoBatch
	err    error
}

// beginSnooze opens the prompt for the current message. --dry-run is checked
// first: it implies --read-only, whose refusal would not say what a dry run
// would have done.
func (m *tuiModel) beginSnooze() (tea.Model, tea.Cmd) {
	if m.refuseInSearchView() {
		return m, nil
	}
	if m.isDryRun() && m.currentEmailID() != "" {
		return m, m.showReadOnlyWould("snooze", 1, "")
	}
	id, ok, cmd := m.beginEmailAction("snooze")
	if !ok {
		return m, cmd
	}
	target := &snoozeTarget{id: id, plan: m.planAction([]email.ID{id}, m.currentF)}
	if em := m.findEmailByID(id); em != nil {
		target.subject, target.from = em.Subject, email.FormatSenderVerbose(em.FromRaw)
	}
	m.snoozeTarget = target
	m.snoozeQuery = ""
	m.inSnoozePrompt = true
	return m, nil
}

func (m *tuiModel) kSnoozePrompt(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	text, ok := m.kPromptLine(k, &m.snoozeQuery, &m.inSnoozePrompt)
	if !m.inSnoozePrompt && !ok {
		m.snoozeTarget = nil
	}
	if !ok {
		return m, nil
	}
	return m.executeSnooze(text)
}

// executeSnooze reads the time first, so a mistyped one leaves the message
// where it is, then moves it under a busy notice.
func (m *tuiModel) executeSnooze(text string) (tea.Model, tea.Cmd) {
	target := m.snoozeTarget
	m.snoozeTarget = nil
	if target == nil {
		return m, nil
	}
	now := snoozeNow()
	until, err := when.Future(text, now)
	if err != nil {
		m.err = fmt.Errorf("snooze: %w", err)
		m.showError = true
		return m, nil
	}
	if m.triageOpen {
		// Snooze removes at its done message, not here; triage advances
		// there, and a failure keeps the current message (tui_triage.go).
		// Set only once the command below is dispatched, so a mistyped
		// time never freezes triage's keys on a decision in flight.
		m.triagePendingID = target.id
	}
	root := m.snoozeRoot()
	m.showList()
	m.showLoad = loadSnoozing
	m.loadEscNoted = false
	return m, func() tea.Msg { return m.runSnooze(target, root, until, now) }
}

// snoozeRoot is the download directory snooze.json lives in.
func (m *tuiModel) snoozeRoot() string { return m.downloadRoot() }

// downloadRoot is the root config's download directory, as the drafts
// directory is, so a record kept there is the one its other readers find
// whichever account a message is in.
func (m *tuiModel) downloadRoot() string {
	if m.cfg != nil && m.cfg.CacheRoot != "" {
		return m.cfg.CacheRoot
	}
	if c := m.Config(); c != nil {
		return c.CacheRoot
	}
	return ""
}

// runSnooze snoozes the target on its own account. Off the Update goroutine.
func (m *tuiModel) runSnooze(t *snoozeTarget, root string, until, now time.Time) snoozeDoneMsg {
	done := snoozeDoneMsg{id: t.id, until: until}
	client, folder, err := m.target(t.plan, t.id)
	if err != nil {
		done.err = err
		return done
	}
	account := ""
	if client.Config() != nil {
		account = string(client.Config().SelectedAccount)
	}
	entries, err := snooze.Snooze(client, snooze.Request{Root: root, Account: account, Until: until, Now: now},
		[]snooze.Item{{ID: t.id, Folder: folder, Subject: t.subject, From: t.from}})
	done.err = err
	if err != nil || len(entries) != 1 {
		return done
	}
	// Already in Snoozed: snooze.Snooze changed the time and moved nothing.
	done.stayed = strings.EqualFold(folder, entries[0].Folder)
	if done.stayed {
		return done
	}
	batch := newUndoBatch(client, label.FromServer(entries[0].Folder), label.FromServer(folder), []email.ID{t.id})
	batch.snoozeRoot = root
	done.undo = &batch
	return done
}

func (m *tuiModel) handleSnoozeDone(msg snoozeDoneMsg) (tea.Model, tea.Cmd) {
	m.showLoad = ""
	m.loadEscNoted = false
	if msg.err != nil {
		m.reportActionOutcome(msg.err, "snooze", "")
		if m.triagePendingID == msg.id {
			m.triagePendingID = ""
		}
		return m, nil
	}
	note := ""
	if !msg.stayed {
		// Drop it from every row list, as the other moves do: leaving
		// it in rawEmails would resurrect it at the next rebuild.
		m.removeEmailsByID([]email.ID{msg.id})
		m.dropFromSavedSet([]email.ID{msg.id})
		m.removePending(msg.id)
		if msg.undo != nil {
			note = m.recordUndo(undoEntry{verb: "Snoozed", batches: []undoBatch{*msg.undo}})
		} else {
			// A snooze with no batch recorded still moved the message:
			// an older entry no longer knows where it is.
			m.forgetUndo([]email.ID{msg.id})
		}
	}
	m.reportActionOutcome(nil, "", "Snoozed until "+msg.until.Local().Format("Mon Jan 2 15:04")+note)
	if msg.stayed {
		// The row stayed (only its time changed), so triage's next is
		// the following message, not this one again.
		if m.triageOpen && m.triagePendingID == msg.id {
			m.triagePendingID = ""
			return m, m.triageMove(1)
		}
		return m, nil
	}
	return m, m.withFolderRefresh(m.triageAdvanceAfterDone(msg.id))
}
