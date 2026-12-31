package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// The bulk done messages carry the ids the servers accepted and the joined
// error of everything they did not, so a partial failure is neither hidden
// nor counted as done.
type bulkArchiveDoneMsg struct {
	ids  []email.ID
	err  error
	undo []undoBatch
	// attempted is every id the action was asked to act on, so the handler
	// clears the pending mark of the refused ones as well as the accepted.
	attempted []email.ID
}
type bulkDeleteDoneMsg struct {
	ids       []email.ID
	err       error
	undo      []undoBatch
	attempted []email.ID
}
type bulkMarkReadDoneMsg struct {
	ids  []email.ID
	read bool
	err  error
}
type bulkSpamDoneMsg struct {
	ids       []email.ID
	err       error
	undo      []undoBatch
	attempted []email.ID
}

func (m *tuiModel) isTagged(id email.ID) bool {
	return m.taggedIDs != nil && m.taggedIDs[id]
}

func (m *tuiModel) countTagged() int {
	return len(m.taggedIDs)
}

func (m *tuiModel) getTaggedIDs() []email.ID {
	if len(m.taggedIDs) == 0 {
		return nil
	}
	ids := make([]email.ID, 0, len(m.taggedIDs))
	for id, tagged := range m.taggedIDs {
		if tagged {
			ids = append(ids, id)
		}
	}
	return ids
}

func (m *tuiModel) toggleTag(id email.ID) {
	id = m.scopedSelection(id)
	if id == "" {
		return
	}
	if m.taggedIDs == nil {
		m.taggedIDs = make(map[email.ID]bool)
	}
	if m.taggedIDs[id] {
		delete(m.taggedIDs, id)
		return
	}
	m.taggedIDs[id] = true
}

func (m *tuiModel) toggleTagAndAdvance() (tea.Model, tea.Cmd) {
	id := m.currentEmailID()
	if id == "" {
		return m, nil
	}
	m.toggleTag(id)
	if m.eIdx < len(m.emails)-1 {
		m.eIdx++
		m.selectedID = m.emails[m.eIdx].ID
	}
	return m, nil
}

func (m *tuiModel) tagAllVisible() (tea.Model, tea.Cmd) {
	if m.taggedIDs == nil {
		m.taggedIDs = make(map[email.ID]bool)
	}
	for _, em := range m.emails {
		m.taggedIDs[m.rowKey(em)] = true
	}
	return m, nil
}

// setCurrentFolder names the folder on screen: the one place that does. Tags
// end with the folder they were made in, because a bulk action takes its
// source from the folder on screen: kept, messages tagged in the inbox were
// "archived" out of the folder opened next.
func (m *tuiModel) setCurrentFolder(folder string) {
	if folder != m.currentF {
		m.taggedIDs = nil
	}
	m.currentF = folder
}

func (m *tuiModel) clearTags() (tea.Model, tea.Cmd) {
	m.taggedIDs = nil
	m.inTagPrefix = false
	return m, nil
}

func (m *tuiModel) tagByPattern(pattern string) {
	if pattern == "" {
		return
	}
	lower := strings.ToLower(pattern)
	if m.taggedIDs == nil {
		m.taggedIDs = make(map[email.ID]bool)
	}
	for _, em := range m.emails {
		if strings.Contains(strings.ToLower(em.Subject), lower) ||
			strings.Contains(strings.ToLower(em.FromRaw), lower) ||
			strings.Contains(strings.ToLower(em.FromEmail), lower) {
			m.taggedIDs[m.rowKey(em)] = true
		}
	}
}

func (m *tuiModel) kTagPattern(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if query, ok := m.kPromptLine(k, &m.tagPatternQuery, &m.inTagPatternPrompt); ok {
		m.tagByPattern(query)
	}
	return m, nil
}

func (m *tuiModel) kTagPrefix(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.inTagPrefix = false
	s := k.String()
	if m.countTagged() == 0 && len(s) == 1 && strings.ContainsRune("EdsamMSvx", rune(s[0])) {
		return m, m.showNotice("Tag messages with t first, then ;" + s)
	}
	switch s {
	case "E":
		return m.bulkArchiveTagged()
	case "d":
		return m.confirmBulkTagged(pendingDelete)
	case "s":
		return m.promptBulkMoveToFolder()
	case "a":
		return m.beginAccountMove()
	case "m":
		return m.bulkMarkReadTagged(true)
	case "M":
		return m.bulkMarkReadTagged(false)
	case "S":
		return m.confirmBulkTagged(pendingSpam)
	case "n":
		return m.openScreener()
	case "v":
		return m.beginSaveName(saveNameVirtualFolder)
	case "x":
		return m.beginSaveName(saveNameMbox)
	case "esc":
		return m, nil
	default:
		return m, nil
	}
}

// beginBulkTagged resolves the tagged ids, refuses in read-only mode, plans
// where each one lives, ghosts each message with pending and clears the
// selection. The plan is taken before the rows go: afterwards there is nothing
// left to say which account a unified-inbox message belongs to. ok is false
// when there is nothing to act on; cmd is then a refusal notice's expiry
// tick for the caller to return, or nil when there is none.
func (m *tuiModel) beginBulkTagged(pending pendingOpType) ([]email.ID, actionPlan, bool, tea.Cmd) {
	ids := m.getTaggedIDs()
	if len(ids) == 0 {
		return nil, actionPlan{}, false, nil
	}
	if m.isReadOnly() {
		cmd := m.showReadOnlyWould(pendingVerb(pending), len(ids), "")
		return nil, actionPlan{}, false, cmd
	}
	if m.refuseInSearchView() {
		return nil, actionPlan{}, false, nil
	}
	plan := m.planAction(ids, m.currentF)
	for _, id := range ids {
		m.removeEmailByID(id)
		m.addPending(id, pending)
	}
	m.taggedIDs = nil
	return ids, plan, true, nil
}

// bulkDispatch performs a bulk action against the servers the plan names.
type bulkDispatch func(actionPlan, []email.ID) bulkOutcome

// bulkActTagged runs dispatch on the tagged messages and reports its outcome
// as the done message of the pending operation.
func (m *tuiModel) bulkActTagged(pending pendingOpType, dispatch bulkDispatch) (tea.Model, tea.Cmd) {
	ids, plan, ok, cmd := m.beginBulkTagged(pending)
	if !ok {
		return m, cmd
	}
	return m, func() tea.Msg {
		return bulkDoneMsg(pending, dispatch(plan, ids))
	}
}

// bulkDoneMsg reports a bulk move's outcome as its operation's message.
func bulkDoneMsg(pending pendingOpType, o bulkOutcome) tea.Msg {
	switch pending {
	case pendingArchive:
		return bulkArchiveDoneMsg{ids: o.done, err: o.err, undo: o.undo, attempted: o.attempted}
	case pendingDelete:
		return bulkDeleteDoneMsg{ids: o.done, err: o.err, undo: o.undo, attempted: o.attempted}
	default:
		return bulkSpamDoneMsg{ids: o.done, err: o.err, undo: o.undo, attempted: o.attempted}
	}
}

func (m *tuiModel) bulkArchiveTagged() (tea.Model, tea.Cmd) {
	return m.bulkActTagged(pendingArchive, m.dispatchBulkArchive)
}

func (m *tuiModel) bulkDeleteTagged() (tea.Model, tea.Cmd) {
	return m.bulkActTagged(pendingDelete, m.dispatchBulkDelete)
}

// bulkMarkReadTagged marks the tagged messages read or unread, on their
// servers and in the local read cache.
func (m *tuiModel) bulkMarkReadTagged(read bool) (tea.Model, tea.Cmd) {
	ids := m.getTaggedIDs()
	if len(ids) == 0 {
		return m, nil
	}

	// Refused as the single-message mark is: it used to simulate and report
	// "Marked N message(s)", a change that never reached the server or disk.
	if m.isReadOnly() {
		verb := "mark read"
		if !read {
			verb = "mark unread"
		}
		return m, m.showReadOnlyWould(verb, len(ids), "")
	}
	for _, id := range ids {
		m.noteRead(id, read)
	}
	plan := m.planAction(ids, m.currentF)
	return m, func() tea.Msg {
		var o bulkOutcome
		if read {
			o = m.dispatchBulkMarkRead(plan, ids, true)
		} else {
			o = m.dispatchBulkMarkUnread(plan, ids, true)
		}
		return bulkMarkReadDoneMsg{ids: o.done, read: read, err: o.err}
	}
}

func (m *tuiModel) bulkSpamTagged() (tea.Model, tea.Cmd) {
	return m.bulkActTagged(pendingSpam, m.dispatchBulkSpam)
}

func (m *tuiModel) promptBulkMoveToFolder() (tea.Model, tea.Cmd) {
	if m.countTagged() == 0 {
		return m, nil
	}
	m.bulkMovingToFolder = true
	m.treeOpen = true
	m.folderSearch = ""
	m.inFolderSearch = false
	m.buildEntries()
	m.focusFolderEntry(m.currentF)
	return m, nil
}

func (m *tuiModel) executeBulkMoveToFolder(targetFolder label.Folder) (tea.Model, tea.Cmd) {
	ids := m.getTaggedIDs()
	m.bulkMovingToFolder = false
	if len(ids) == 0 || m.refuseInSearchView() {
		return m, nil
	}
	if refused, cmd := m.refuseReadOnly("move", len(ids), targetFolder.String()); refused {
		return m, cmd
	}
	m.taggedIDs = nil

	plan := m.planAction(ids, m.currentF)
	for _, id := range ids {
		m.removeEmailByID(id)
	}

	return m, func() tea.Msg {
		o := m.dispatchBulkMove(plan, ids, func(mailclient.MailClient) (label.Folder, error) {
			return targetFolder, nil
		})
		// The done message carries what moved and the error together: a
		// partly accepted move's accepted ids are recorded and dropped
		// from a saved set before the refusal is reported.
		var err error
		if o.err != nil {
			err = fmt.Errorf("move to %s: %w", targetFolder, o.err)
		}
		return saveEmailDoneMsg{folder: targetFolder.String(), moved: o.done, undo: o.undo, err: err}
	}
}

// handleBulkDone reports a bulk action: the count is of the ids the servers
// accepted, and any failure is shown as an error beside it. The three moves
// share one reporting shape; only their status words differ.
func (m *tuiModel) handleBulkDone(msg tea.Msg) (tea.Model, tea.Cmd) {
	var err error
	var ids, attempted []email.ID
	var undo []undoBatch
	verb, undoVerb, suffix := "", "", ""
	switch msg := msg.(type) {
	case bulkArchiveDoneMsg:
		ids, attempted, undo, err = msg.ids, msg.attempted, msg.undo, msg.err
		verb, undoVerb = "Archived", "Archived"
	case bulkDeleteDoneMsg:
		ids, attempted, undo, err = msg.ids, msg.attempted, msg.undo, msg.err
		verb, undoVerb = "Deleted", "Deleted"
	case bulkSpamDoneMsg:
		ids, attempted, undo, err = msg.ids, msg.attempted, msg.undo, msg.err
		verb, undoVerb, suffix = "Reported", "Marked as spam", " as spam"
	case bulkMarkReadDoneMsg:
		state := "read"
		if !msg.read {
			state = "unread"
		}
		m.saveStatus = fmt.Sprintf("Marked %d message(s) as %s", len(msg.ids), state)
		err = msg.err
	case bulkFlagDoneMsg:
		// The rows flipped at the key; settle them to what the
		// servers accepted, putting the refused ones back to the
		// state each had before.
		settleFlaggedRows(m.emails, msg)
		settleFlaggedRows(m.rawEmails, msg)
		flagVerb := "Flagged"
		if !msg.flagged {
			flagVerb = "Unflagged"
		}
		m.saveStatus = fmt.Sprintf("%s %d message(s)", flagVerb, len(msg.ids)) +
			m.recordUndo(undoEntry{verb: flagVerb, batches: msg.undo})
		err = msg.err
	}
	if verb != "" {
		// The action is over for every id it attempted, accepted or
		// refused: no pending mark survives it.
		if len(attempted) == 0 {
			attempted = ids
		}
		m.clearPending(attempted)
		if len(attempted) > 0 {
			if owner, _ := splitScope(attempted[0]); owner == "" {
				m.dropFromSavedSet(ids)
			}
		}
		m.saveStatus = fmt.Sprintf("%s %d message(s)%s", verb, len(ids), suffix) +
			m.recordUndo(undoEntry{verb: undoVerb, batches: undo})
	}
	m.saveStatusTime = time.Now()
	if err != nil {
		m.err = fmt.Errorf("bulk action failed: %w", err)
		m.showError = true
	}
	if verb != "" && len(ids) > 0 {
		return m, m.withFolderRefresh(nil)
	}
	return m, nil
}
