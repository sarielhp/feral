package tui

import (
	"fmt"
	"strings"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/keymap"
	"github.com/sarielhp/feral/terminal"

	tea "github.com/charmbracelet/bubbletea"
)

// Running an action from help: Enter on an entry that acts on the
// selected message does not run it at once. It shows a one-line
// confirm naming the key, the action and the message it would act
// on, and only `y` runs it -- any other key cancels the confirm and
// stays in help, so a search for "snooze" cannot hide the message
// under the cursor on a stray Enter. Entries that need no message --
// opening a view, a prompt, navigation, the help's own entries --
// run at once, as they did before.

// helpConfirmState is a pending help-confirm: the entry Enter chose.
type helpConfirmState struct {
	entry helpEntry
}

// helpConfirmActions are the named actions that act on the selected
// message (or the tagged set it heads): the ones Enter confirms.
// Everything else in the index -- opening a view or a prompt,
// navigation, compose, undo, a folder-wide mark -- needs no message
// to name in the confirm and runs without one.
var helpConfirmActions = map[string]bool{
	"archive": true, "delete": true, "spam": true, actUnspam: true,
	"snooze": true, "mute": true, "flag": true, "toggle_read": true,
	"reply": true, "reply_all": true, "reply_list": true, "forward": true,
	"conversation": true, "thread_summary": true, "browser": true,
	actAttachments: true, "alias_sender": true, "save_to_folder": true,
	"pipe": true, "block": true, "unsubscribe": true,
	"followup": true, "rule_from_message": true, "meeting_ics": true,
	"filter_list": true, "tag": true,
}

// helpEntryNeedsConfirm reports whether running e from help asks first.
func helpEntryNeedsConfirm(e helpEntry) bool {
	return e.view == "" && helpConfirmActions[e.action]
}

// helpConfirmHint is the shared y/no hint a one-line confirmation shows.
const helpConfirmHint = "  y: yes · n/Esc: no"

// helpConfirmText is the confirm line for e: its key and description,
// the subject it would act on fitted to what the line leaves, and the
// shared hint text. The full form needs the subject's room; where the
// line cannot hold it (60 columns leaves little for
// "H = Hide (snooze) until a time -- y to run on: "), the description
// shortens to its first word and then gives way altogether, so the
// subject and hint stay on the line at every width.
func (m *tuiModel) helpConfirmText(e helpEntry) string {
	key := ""
	if len(e.keys) > 0 {
		key = keymap.Display(e.keys[0])
	}
	// The frame indents the notice line by two cells (see
	// helpAssemble), so the confirm itself gets the rest.
	inner := helpInnerWidth(m) - 2
	subject := helpConfirmSubject(m)
	shortDesc := e.desc
	if fields := strings.Fields(e.desc); len(fields) > 0 {
		shortDesc = fields[0]
	}
	const suffix = helpConfirmHint
	tiers := []struct {
		prefix  string
		minRoom int
	}{
		{fmt.Sprintf("%s = %s -- y to run on: ", key, e.desc), 4},
		{fmt.Sprintf("%s = %s -- y to run on: ", key, shortDesc), 4},
		{key + " -- y to run on: ", 0},
	}
	for _, tier := range tiers {
		room := inner - terminal.Cells(tier.prefix) - terminal.Cells(suffix)
		if room >= tier.minRoom {
			// Cut in reading order, then reorder, as removeConfirmBox does.
			return tier.prefix + email.BidiDisplay(terminal.Truncate(subject, max(0, room))) + suffix
		}
	}
	return tiers[len(tiers)-1].prefix + suffix
}

// helpConfirmSubject is the subject of the message a confirmed
// action would act on, stripped of anything a terminal would take
// as an instruction, or a plain word when there is none.
func helpConfirmSubject(m *tuiModel) string {
	em := m.findEmailByID(m.currentEmailID())
	if em == nil && m.eIdx >= 0 && m.eIdx < len(m.emails) {
		em = &m.emails[m.eIdx]
	}
	if em == nil || strings.TrimSpace(em.Subject) == "" {
		return "(no message selected)"
	}
	return email.SanitizeLine(email.StripEscapeSequences(em.Subject))
}

// kHelpConfirm gives a key to a pending confirm: y/Y runs the entry it
// chose, through the same dispatch its key takes. Unlike the shared boxed
// dialogs, any other key -- Enter and Esc included -- cancels it and is
// spent: this is the one exception, so typing continues in help search
// instead of being swallowed by a confirm that stays open.
func (m *tuiModel) kHelpConfirm(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	pending := m.helpConfirm
	m.helpConfirm = nil
	m.helpNotice = ""
	if pending == nil || confirmAnswer(k) != confirmKeyYes {
		return m, nil
	}
	return m.runHelpEntry(pending.entry)
}

// runHelpEntry runs a help entry the user has confirmed (or one that
// needs no confirm): a view entry opens its view, a named action
// runs through its key, exactly as pressing that key would.
func (m *tuiModel) runHelpEntry(e helpEntry) (tea.Model, tea.Cmd) {
	if e.view != "" {
		m.closeHelp()
		if e.view == flaggedViewName {
			return m.openFlaggedView()
		}
		return m, nil
	}
	key := keyMsgFor(e.keys[0])
	m.closeHelp()
	m.closeLayersBelowHelp()
	return m.handleKey(key)
}

// closeLayersBelowHelp closes every layer still open under help before a
// confirmed entry's key is re-dispatched, through that layer's own key
// handler: Esc is each screen's way out, and closing through it keeps each
// screen's own cleanup (closeTree, closeRuleForm and the searches' end
// helpers run inside their handlers). Without it the key went to whatever
// overlay help had opened over -- "d" to the sort menu under help sorted
// by date instead of opening Delete's confirm. The list, the message,
// triage (whose keys are the list's decisions), the busy notice (which
// blocks action keys itself), compose (no entry runs from help over it),
// and the prompt, quit and exiting layers above help are left standing.
func (m *tuiModel) closeLayersBelowHelp() {
	for range len(screenLayers) + 2 {
		_, top := m.topLayer(0)
		switch top.id {
		case scrList, scrMessage, scrTriage, scrLoading, scrCompose, scrExiting:
			return
		}
		if top.group == groupPrompt || top.group == groupQuit || top.group == groupHelp {
			return
		}
		top.key(m, tea.KeyMsg{Type: tea.KeyEsc})
	}
}
