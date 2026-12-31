package tui

import (
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/calendar"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/llm"

	tea "github.com/charmbracelet/bubbletea"
)

// indexLines is how many rows of the message list the screen shows.
func (m *tuiModel) indexLines() int {
	availH := m.height - 1 - m.bannerLines()
	numLines := availH
	if m.splitPreview && len(m.emails) > 0 {
		numLines = max(3, (availH-1)/2)
	}
	return max(1, numLines)
}

func (m *tuiModel) adjustScrollOffset() {
	numLines := m.indexLines()
	oldStart := m.indexStart
	m.indexStart = max(0, min(m.indexStart, len(m.emails)-numLines))
	if m.eIdx < m.indexStart {
		m.indexStart = m.eIdx
	} else if m.eIdx >= m.indexStart+numLines {
		m.indexStart = m.eIdx - numLines + 1
	}
	_ = oldStart
}

func (m *tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	prevMode := m.mode
	model, cmd := m.updateInner(msg)
	if tm, ok := model.(*tuiModel); ok {
		tm.adjustScrollOffset()
		if prevMode == modeDetail && tm.mode == modeIndex {
			if cmd == nil {
				cmd = tea.ClearScreen
			} else {
				cmd = tea.Batch(cmd, tea.ClearScreen)
			}
		}
		cmd = tm.retakeMouse(msg, cmd)
	}
	return model, cmd
}

func (m *tuiModel) handleWindowSize(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	m.width = msg.Width
	m.height = msg.Height
	m.detailVpDirty = true
	m.resizePrimaryViewports()
	m.resizeModalViewports(msg)
	return m, nil
}

func (m *tuiModel) resizePrimaryViewports() {
	if m.mode == modeDetail {
		m.vp.Width = max(20, m.width-2)
		m.vp.Height = max(5, m.height-2)
	} else {
		m.vp.Width = max(20, m.width-2)
		m.vp.Height = max(5, m.height-1)
	}
	if m.compose != nil {
		boxW := max(40, m.width)
		m.compose.Vp.Width = boxW - 2
		m.compose.Vp.Height = max(4, m.height-14)
		m.compose.Vp.SetContent(m.compose.Body)
	}
	m.diagVp.Width = max(20, m.width)
	m.diagVp.Height = max(5, m.height-1)
}

func (m *tuiModel) resizeModalViewports(msg tea.WindowSizeMsg) {
	if m.fileBrowserOpen {
		m.fileBrowser.Width = msg.Width
		m.fileBrowser.Height = msg.Height
	}
	if m.showSummary {
		m.setupSummaryViewport()
	}
	if m.icsModalOpen {
		m.syncIcsViewport()
	}
	if m.attModalOpen {
		m.syncAttachmentModalViewport()
	}
	if m.attachmentViewerOpen {
		m.syncAttachmentViewerViewport()
	}
	if m.showHelp {
		if m.helpSection < 0 {
			m.followHelpCursor()
		} else {
			m.helpScroll = min(m.helpScroll, helpScrollBound(m))
			m.followHelpLine()
		}
	}
}

func (m *tuiModel) handleFoldersLoaded(msg foldersLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.gen != 0 && msg.gen != m.foldersFetchGen {
		return m, nil
	}
	var next tea.Cmd
	m.foldersFetching = false
	if m.foldersFetchPending {
		m.foldersFetchPending = false
		next = m.refreshFoldersCmd()
	}
	if msg.err != nil {
		if len(m.folders) > 0 {
			// Every move refreshes the counts behind its own status: a
			// refresh that failed leaves the tree as it was, and must not
			// put an error over "Archived", which happened.
			slog.Warn("folder list refresh failed; keeping the one shown", slog.Any("error", msg.err))
			return m, next
		}
		m.endFetchLoad()
		m.err = msg.err
		m.showError = true
		return m, next
	}
	if len(msg.folders) == 0 {
		return m, next
	}
	cursorFolder := ""
	if m.cursor >= 0 && m.cursor < len(m.entries) && m.entries[m.cursor].Node != nil {
		cursorFolder = m.entries[m.cursor].Node.FullName
	}
	folders := msg.folders
	// The synthetic views -- All Inboxes, and Flagged beside it --
	// belong in the tree the folder pane shows (the global one);
	// offered only in m.folders, they could not be opened.
	synthetic := append(m.unifiedInboxItems(), m.flaggedFolderItems()...)
	gFolders := append(append([]label.Item(nil), synthetic...), folders...)
	sort.Slice(gFolders, func(i, j int) bool {
		return strings.ToLower(gFolders[i].FullName) < strings.ToLower(gFolders[j].FullName)
	})
	m.globalFolders = gFolders
	newGlobalTree := label.BuildLabelTree(gFolders)
	transferExpandedStates(m.globalTree, newGlobalTree)
	m.globalTree = newGlobalTree
	if m.lpr != "" {
		lower := strings.ToLower(m.lpr)
		var filtered []label.Item
		for _, f := range folders {
			if strings.Contains(strings.ToLower(f.FullName), lower) {
				filtered = append(filtered, f)
			}
		}
		folders = filtered
		m.lpr = ""
	}
	folders = append(append([]label.Item(nil), synthetic...), folders...)
	sort.Slice(folders, func(i, j int) bool {
		return strings.ToLower(folders[i].FullName) < strings.ToLower(folders[j].FullName)
	})
	m.folders = folders
	newTree := label.BuildLabelTree(folders)
	transferExpandedStates(m.tree, newTree)
	m.tree = newTree
	m.buildEntries()
	if cursorFolder != "" {
		for i, e := range m.entries {
			if e.Node != nil && e.Node.FullName == cursorFolder {
				m.cursor = i
				break
			}
		}
	}
	targetFolder := "INBOX"
	if m.client != nil {
		targetFolder = m.client.InboxFolder().String()
	}
	resolved := m.currentF
	if !isSearchView(m.currentF) && !isVirtualView(m.currentF) {
		resolved = label.ResolveFolder(folders, m.currentF, targetFolder)
		if isUnifiedInbox(m.currentF) {
			resolved = UnifiedInboxFolder
		}
		if isFlaggedTreeFolder(resolved) && !isFlaggedTreeFolder(m.currentF) {
			// The tree's Flagged entry is a view, never the folder a
			// load lands on: resolve again over the server's folders.
			resolved = label.ResolveFolder(msg.folders, targetFolder, "INBOX")
		}
	}
	slog.Info("Update foldersLoadedMsg alignment", slog.String("oldCurrentF", m.currentF), slog.String("resolved", resolved), slog.String("targetFolder", targetFolder))
	if resolved != m.currentF {
		m.setCurrentFolder(resolved)
		m.clearFolderRows()
		m.loadCachedEmailsForFolder(m.currentF)
		if !m.loadIsMutation() {
			m.showLoad = ""
			if len(m.emails) == 0 {
				m.showLoad = "Downloading..."
			}
		}
		cmd := m.loadEmailsCmd(m.currentF)
		if next != nil {
			cmd = tea.Batch(cmd, next)
		}
		return m, cmd
	}
	return m, next
}

func (m *tuiModel) updateSelectionAfterEmailsLoaded() {
	if len(m.emails) == 0 {
		m.folderJustChanged = false
		m.eIdx = 0
		m.selectedID = ""
		m.indexStart = 0
		return
	}
	found := false
	justChanged := m.folderJustChanged
	if !justChanged && m.selectedID != "" {
		for i, e := range m.emails {
			if e.ID == m.selectedID {
				m.eIdx = i
				found = true
				break
			}
		}
	}
	m.folderJustChanged = false
	if !found {
		// From the reader, the next message is the one after the row that
		// left, not the end of the list.
		if m.mode == modeDetail && !justChanged {
			m.eIdx = min(max(0, m.eIdx), len(m.emails)-1)
		} else {
			m.eIdx = len(m.emails) - 1
		}
		if justChanged {
			m.eIdx = m.openingIndex()
		}
		m.selectedID = m.emails[m.eIdx].ID
		m.adjustScrollOffset()
		return
	}
	m.indexStart = max(0, min(m.indexStart, len(m.emails)-1))
}

func (m *tuiModel) handleEmailsLoaded(msg emailsLoadedMsg) (tea.Model, tea.Cmd) {
	m.bgCheckingMail = false
	if msg.client != nil && m.client != nil && !sameAccount(msg.client, m.client) {
		return m, nil
	}
	if msg.folder != "" && msg.folder != m.currentF {
		return m, nil
	}
	shownKey := m.scopedSelection(m.selectedID)
	shownID := m.selectedID // the message triage's body shows, before the reload moves the cursor
	slog.Info("emailsLoadedMsg replacing rawEmails", slog.Int("incomingEmails", len(msg.emails)), slog.Int("prevRawEmails", len(m.rawEmails)))
	if msg.mergeFlags {
		m.isRead = mergeFlags(m.isRead, msg.isRead)
		m.isReplied = mergeFlags(m.isReplied, msg.isReplied)
	} else {
		if msg.isRead != nil {
			m.isRead = msg.isRead
		}
		if msg.isReplied != nil {
			m.isReplied = msg.isReplied
		}
	}
	m.reapplyFlagEdits(msg.flagGen)
	var filtered []email.Email
	for _, e := range msg.emails {
		if _, pending := m.pendingEmails[m.rowKey(e)]; !pending {
			filtered = append(filtered, e)
		}
	}
	if m.fuzzyGlobal && m.savedRawEmails != nil {
		// "~" has the whole cache on screen: the refresh is the folder's,
		// so it replaces the rows Esc will put back, not the ones shown.
		m.savedRawEmails = filtered
	} else {
		wasListed := m.listsMessage(m.openID)
		m.rawEmails = filtered
		m.rebuildVisibleEmails()
		justChanged := m.folderJustChanged
		m.updateSelectionAfterEmailsLoaded()
		if !justChanged && isUnifiedInbox(m.currentF) {
			for i, row := range m.emails {
				if m.rowKey(row) == shownKey {
					m.eIdx, m.selectedID = i, row.ID
					m.adjustScrollOffset()
					break
				}
			}
		}
		m.noteOpenAfterReload(wasListed)
	}
	m.endFetchLoad()
	slog.Info("emailsLoadedMsg DONE", slog.String("currentF", m.currentF), slog.Int("visibleEmails", len(m.emails)))

	var cmds []tea.Cmd
	if cmd := m.triageAfterReload(shownID); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if m.splitPreview && m.mode == modeIndex && !m.triageOpen && shownID != "" && m.selectedID != "" && m.scopedSelection(m.selectedID) != shownKey {
		// The previewed message left the folder: preview the row the keys
		// now act on.
		cmds = append(cmds, m.openPreviewCurrentEmail())
	}
	if len(msg.classifyIDs) > 0 {
		cmds = append(cmds, m.bgClassifyCmd(msg.classifyIDs))
	}
	if bgCmd := m.startBackgroundSummaryQueue(); bgCmd != nil {
		cmds = append(cmds, bgCmd)
	}
	if len(cmds) > 0 {
		return m, tea.Batch(cmds...)
	}
	return m, nil
}

func (m *tuiModel) handleDetailLoaded(msg detailMsg) (tea.Model, tea.Cmd) {
	// A load that lands after the cursor moved on is stale: the body on
	// screen is the message a decision key acts on, so the previous
	// message's body must not be shown over the new selection. The
	// guard applies when the selection names a listed row, which is
	// every load the UI dispatches; a load applied with no listed
	// selection (a harness driving the pane directly) still applies.
	if msg.owner != "" && msg.owner != m.ownerKey(m.currentEmailID()) {
		return m, nil
	}
	if msg.id != "" && m.findEmailByID(m.currentEmailID()) != nil && msg.id != m.currentEmailID() {
		return m, nil
	}
	if m.mode == modeDetail && msg.id != "" && m.openID != "" && msg.id != m.openID {
		return m, nil
	}
	m.detailID = msg.id
	m.detailH = msg.headers
	m.detailFields = msg.fields
	m.detail = msg.body
	m.detailCrypto = msg.crypto
	m.attachmentOwner, m.attachmentOriginal = msg.owner, msg.original
	m.attachments = msg.attachments
	m.attachmentKeys = nil
	if len(m.attachments) > 0 && msg.owner != "" {
		if account, err := m.attachmentCache(); err == nil {
			m.attachments = m.visibleParts(account, msg.attachments)
		}
	}

	m.rightVpAttFilename = ""
	m.attachmentDrawer = false
	m.detailSplitOpen = false
	m.rightPaneFocus = false
	m.attCursor = 0
	m.saveStatus = ""
	m.detailVpDirty = true
	m.icsModalOpen = false
	m.icsInCalendar = false
	m.icsCheckStatus = icsStatusChecking
	m.icsEvents = nil
	m.icsEvent = nil
	m.hideRightPane = false

	var cmds []tea.Cmd
	for _, a := range msg.attachments {
		if !email.IsICSAttachment(a) {
			continue
		}
		if events, err := calendar.ParseAllICSEventsData(a.Data); err == nil && len(events) > 0 {
			m.icsEvents = events
			m.icsEvent = events[0]
		}
		cmds = append(cmds, m.cmdCheckICSCalendar(a.Data))
		break
	}
	if len(cmds) > 0 {
		return m, tea.Batch(cmds...)
	}
	return m, nil
}

// removeEmailFromList drops a message from the list after an action that filed
// it elsewhere. In a saved set the list *is* the set, so the set stops listing
// it too: otherwise a refresh would bring back the row the user just moved.
func (m *tuiModel) removeEmailFromList(id email.ID) {
	owner, _ := splitScope(id)
	if owner == "" {
		m.dropFromSavedSet([]email.ID{id})
	}
	for i, e := range m.emails {
		if m.rowKey(e) == id {
			m.emails = append(m.emails[:i], m.emails[i+1:]...)
			break
		}
	}
	m.removePending(id)
	if len(m.emails) > 0 {
		m.eIdx = min(m.eIdx, len(m.emails)-1)
		m.selectedID = m.emails[m.eIdx].ID
	} else {
		m.selectedID = ""
	}
}

func (m *tuiModel) handleDoneMsg(msg doneMsg) (tea.Model, tea.Cmd) {
	m.showLoad = ""
	m.removeEmailFromList(msg.id)
	m.restoreThreadExpansion(msg.id)
	return m, m.withFolderRefresh(m.loadEmailsCmd(m.currentF))
}

func (m *tuiModel) handleSpamDone(msg spamDoneMsg) (tea.Model, tea.Cmd) {
	return m.handleRemoveDone(msg.id, "Marked as spam", msg.undo)
}

// handleRemoveDone is the shared done side of the three actions that file
// the current message elsewhere: drop it from the list, record undo from
// what moved, and advance triage if it was triage's message.
func (m *tuiModel) handleRemoveDone(id email.ID, verb string, undo *undoBatch) (tea.Model, tea.Cmd) {
	m.showLoad = ""
	m.removeEmailFromList(id)
	_, backendID := splitScope(id)
	m.restoreThreadExpansion(backendID)
	m.reportUndoable(verb, undo)
	return m, m.withFolderRefresh(m.triageAdvanceAfterDone(backendID))
}

// handleMarkedSpamDone drops the moved messages from the index: the server
// accepted each move, so they no longer belong in this folder.
func (m *tuiModel) handleMarkedSpamDone(msg markedSpamDoneMsg) (tea.Model, tea.Cmd) {
	m.showLoad = ""
	var movedIDs []email.ID
	for _, id := range msg.ids {
		if msg.failed[id] != nil {
			continue
		}
		m.removePending(id)
		movedIDs = append(movedIDs, id)
	}
	m.removeEmailsByID(movedIDs)
	m.dropFromSavedSet(movedIDs)
	moved := len(movedIDs)
	m.saveStatus = fmt.Sprintf("Moved %d [SPAM] message(s) to Spam", moved) + m.recordFinal("Moved [SPAM] to Spam", "the spam menu's move is not undone", movedIDs, moved)
	if n := len(msg.failed); n > 0 {
		m.saveStatus = fmt.Sprintf("Moved %d of %d [SPAM] message(s); %d failed", moved, len(msg.ids), n)
		m.err = fmt.Errorf("%d message(s) could not be moved to Spam: %w", n, firstError(msg.failed, msg.ids))
		m.showError = true
	}
	m.saveStatusTime = time.Now()
	if moved > 0 {
		return m, m.withFolderRefresh(nil)
	}
	return m, nil
}

// firstError returns the failure of the earliest id in list order, so the
// reason shown to the user is deterministic.
func firstError(failed map[email.ID]error, ids []email.ID) error {
	for _, id := range ids {
		if err := failed[id]; err != nil {
			return err
		}
	}
	return nil
}

// handleSpamClassified confirms the badge after the trainer records the
// message as spam. The badge is set optimistically, so a failure rolls it back
// and surfaces the error; success only reports the outcome.
func (m *tuiModel) handleSpamClassified(msg spamClassifiedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.setSpamBadge(msg.id, false)
		m.err = fmt.Errorf("could not learn message as spam: %w", msg.err)
		m.showError = true
		m.saveStatus = ""
		return m, nil
	}
	m.saveStatus = "Learned as spam; marked [SPAM]"
	m.saveStatusTime = time.Now()
	return m, nil
}

func (m *tuiModel) handleUnspamDone(msg unspamDoneMsg) (tea.Model, tea.Cmd) {
	m.showLoad = ""
	m.forgetUndo([]email.ID{msg.id})
	for i, e := range m.rawEmails {
		if m.rowKey(e) == msg.id {
			m.rawEmails[i].IsSpam = false
			m.rawEmails[i].IsPolitical = false
			m.rawEmails[i].IsBlacklisted = false
		}
	}
	for i, e := range m.emails {
		if m.rowKey(e) == msg.id {
			m.emails[i].IsSpam = false
			m.emails[i].IsPolitical = false
			m.emails[i].IsBlacklisted = false
		}
	}
	if !strings.EqualFold(m.currentF, "inbox") {
		for i, e := range m.emails {
			if m.rowKey(e) == msg.id {
				m.emails = append(m.emails[:i], m.emails[i+1:]...)
				break
			}
		}
	}
	m.removePending(msg.id)
	if len(m.emails) > 0 {
		m.eIdx = min(m.eIdx, len(m.emails)-1)
		m.selectedID = m.emails[m.eIdx].ID
	} else {
		m.selectedID = ""
	}
	m.restoreThreadExpansion(msg.id)
	m.saveStatus = "Unspammed; moved to Inbox"
	m.saveStatusTime = time.Now()
	return m, m.withFolderRefresh(nil)
}

func (m *tuiModel) handleArchiveDone(msg archiveDoneMsg) (tea.Model, tea.Cmd) {
	return m.handleRemoveDone(msg.id, "Archived", msg.undo)
}

func (m *tuiModel) handleDeleteDone(msg deleteDoneMsg) (tea.Model, tea.Cmd) {
	return m.handleRemoveDone(msg.id, "Deleted", msg.undo)
}

func (m *tuiModel) handleBlockDone(msg blockDoneMsg) (tea.Model, tea.Cmd) {
	m.showLoad = ""
	if msg.err != nil && !msg.moved {
		// As every refused action: the row comes back, and the status set at
		// the key does not go on claiming a block.
		m.saveStatus = ""
		return m.handleErrMsg(errMsg{id: msg.id, err: msg.err})
	}
	m.removeEmailFromList(msg.id)
	m.restoreThreadExpansion(msg.id)
	m.screenerDropIDs([]email.ID{msg.id})
	m.saveStatus = "Blocked " + msg.senderEmail + m.recordFinal("Blocked a sender", "blocking is a rule change", []email.ID{msg.id}, 1)
	m.saveStatusTime = time.Now()
	if msg.err != nil { // the message was filed, but the server's rule was not set
		m.err = msg.err
		m.showError = true
	}
	return m, m.withFolderRefresh(nil)
}

func (m *tuiModel) handleSaveEmailDone(msg saveEmailDoneMsg) (tea.Model, tea.Cmd) {
	m.dropFromSavedSet(msg.moved)
	if len(msg.moved) > 0 {
		m.saveStatus = fmt.Sprintf("Moved %d message(s) to %s", len(msg.moved), msg.folder) + m.recordUndo(undoEntry{verb: "Moved", batches: msg.undo})
		m.saveStatusTime = time.Now()
		// A partly accepted move still reports its refusal, beside the
		// count of what moved.
		if msg.err != nil {
			m.err = msg.err
			m.showError = true
		}
		return m, m.withFolderRefresh(nil)
	}
	m.reportActionOutcome(msg.err,
		fmt.Sprintf("failed to save message to %s", msg.folder),
		fmt.Sprintf("Saved message to %s", msg.folder))
	if msg.err == nil {
		return m, m.withFolderRefresh(nil)
	}
	return m, nil
}

func (m *tuiModel) handleErrMsg(msg errMsg) (tea.Model, tea.Cmd) {
	m.bgCheckingMail = false
	m.showLoad = ""
	if m.attFinderBusy() {
		m.cancelAttFinderScan()
	}
	// A failed single-message action is over: its pending mark comes off,
	// or every later reload filters the message out of the folder the
	// server still holds it in.
	if msg.id != "" {
		m.removePending(msg.id)
		m.restoreThreadExpansion(msg.id)
	}
	// A failed load brings no restored message back to step onto.
	m.triageRestoreID = ""
	// A simulated action is not a failure: the cleanup above still
	// holds (the ghosted row comes back below), but what is shown
	// is the notice, never the error banner.
	would, noticeCmd := m.noticeReadOnlyWould(msg.err)
	if !would {
		m.err = msg.err
		m.showError = true
	}
	if m.triageOpen && m.triagePendingID != "" {
		// A triage decision failed after the list had already staged
		// its removal, as it does on the list: the row is gone there
		// too, so triage shows the message the cursor now names and
		// the error above it, rather than a body for a row that left.
		m.triagePendingID = ""
		return m, tea.Batch(noticeCmd, m.triageShowCurrent())
	}
	if msg.id != "" && m.currentF != "" && !isSearchView(m.currentF) && !isVirtualView(m.currentF) {
		// The row was dropped at the key and the server refused, so the
		// message is still in this folder: reload it back into the list.
		return m, tea.Batch(noticeCmd, m.loadEmailsCmd(m.currentF))
	}
	return m, noticeCmd
}

// cacheSummary records a generated summary and its parsed form.
//
// The parsed classification is shown in the summary pane as the model's
// opinion and nothing more. It used to be written into the message's cached
// spam and political verdict, which the scan then trusts: a small local model
// routinely echoes the prompt's "Marketing / Political" choice for seminar
// announcements and the user's own replies, and those labels stuck to every
// message the TUI summarized, Sent included.
func (m *tuiModel) cacheSummary(msg summaryLoadedMsg) {
	m.summaryCache[msg.id] = msg.summary
	if m.summaryParsedCache == nil {
		m.summaryParsedCache = make(map[email.ID]llm.ParsedSummary)
	}
	m.summaryParsedCache[msg.id] = llm.ParseSummary(msg.summary)
}

func (m *tuiModel) handleSummaryLoaded(msg summaryLoadedMsg) (tea.Model, tea.Cmd) {
	m.summaryInFlight = false
	m.currentSummarizingID = ""
	if m.summaryCache == nil {
		m.summaryCache = make(map[email.ID]string)
	}
	if msg.err == nil && msg.summary != "" {
		m.cacheSummary(msg)
	}

	if m.waitingUserSummaryID == msg.id {
		m.showLoad = ""
		m.waitingUserSummaryID = ""
		if msg.err != nil {
			m.err = msg.err
			m.showError = true
		} else {
			m.showSummary = true
			m.summaryContent = email.SanitizeText(msg.summary)
			m.summaryEmailID = msg.id
			m.summaryFrom = msg.from
			m.summarySubject = msg.subject
			m.summaryDate = msg.date
			m.setupSummaryViewport()
		}
	}

	if nextCmd := m.processNextSummaryQueueItem(); nextCmd != nil {
		return m, nextCmd
	}
	return m, nil
}

func (m *tuiModel) handleEmailSent(msg emailSentMsg) (tea.Model, tea.Cmd) {
	m.showLoad = ""
	sameSession := m.compose != nil && m.compose.MessageID == msg.session
	if msg.err != nil {
		return m.handleSendFailed(msg, sameSession)
	}
	m.err = nil
	m.showError = false
	var cmd, toast tea.Cmd
	if sameSession {
		quit := m.standaloneCompose || m.compose.quitAfterSend
		encrypted, client := m.compose.Encrypt, m.composeClient()
		m.showList()
		m.compose = nil
		m.saveStatus = "Email sent successfully!" + m.recordFinal("Sent a message", "a sent message cannot be recalled", nil, 1)
		m.saveStatusTime = time.Now()
		toast = m.showSentToast()
		// The server copy is now a draft of a sent message: retire it,
		// after any upload still in flight has landed.
		req := syncRequest{kind: syncRetire, client: client, encrypted: encrypted}
		if quit {
			cmd = m.requestQuitAfterSync(msg.session, req)
		} else {
			cmd = m.requestSync(msg.session, req)
		}
	}
	m.markReplied(msg.targetID, msg.repliedCache)
	return m, tea.Batch(cmd, toast)
}

// handleSendFailed keeps the session open for another try; a Ctrl+C that
// waited on the send now saves the draft and exits.
func (m *tuiModel) handleSendFailed(msg emailSentMsg, sameSession bool) (tea.Model, tea.Cmd) {
	m.err = msg.err
	m.showError = true
	if !sameSession {
		return m, nil
	}
	m.compose.sending = false
	if !m.compose.quitAfterSend {
		return m, nil
	}
	model, cmd := m.saveDraftAndLeave(true)
	m.saveStatus = joinStatus("Send failed: "+msg.err.Error(), m.saveStatus)
	if m.done {
		m.exitNotice = m.saveStatus
	}
	return model, cmd
}

// markReplied records targetID as replied in the cache of the account that
// holds it, and on the rows on screen.
func (m *tuiModel) markReplied(targetID email.ID, acct cachedir.Account) {
	if targetID == "" {
		return
	}
	m.noteReplied(targetID)
	if !acct.IsZero() {
		_ = cache.MarkIDsReplied(acct, []email.ID{targetID}, nil)
	}
	for i := range m.rawEmails {
		if m.rawEmails[i].ID == targetID {
			m.rawEmails[i].IsReplied = true
		}
	}
	for i := range m.emails {
		if m.emails[i].ID == targetID {
			m.emails[i].IsReplied = true
		}
	}
}

func (m *tuiModel) handleICSCalCheck(msg icsCalCheckMsg) (tea.Model, tea.Cmd) {
	switch {
	case msg.err != nil:
		m.icsCheckStatus = icsStatusError
		m.icsCheckErr = msg.err.Error()
	case msg.inCalendar:
		if msg.discrepancy != "" {
			m.icsCheckStatus = icsStatusSimilarFound
			m.icsInCalendar = true
			m.icsDiscrepancy = msg.discrepancy
		} else {
			m.icsCheckStatus = icsStatusInCalendar
			m.icsInCalendar = true
			m.icsDiscrepancy = ""
		}
	default:
		m.icsCheckStatus = icsStatusNotInCalendar
		m.icsInCalendar = false
		m.icsDiscrepancy = ""
	}
	if msg.event != nil {
		m.icsEvent = msg.event
	}
	m.detailVpDirty = true
	return m, nil
}

func (m *tuiModel) handleICSCalAdd(msg icsCalAddMsg) (tea.Model, tea.Cmd) {
	switch {
	case msg.err != nil:
		m.icsCheckStatus = icsStatusError
		m.icsCheckErr = msg.err.Error()
		m.icsAddStatus = "Error: " + msg.err.Error()
	case msg.verified && msg.existed:
		m.icsInCalendar = true
		m.icsCheckStatus = icsStatusUpdatedVerified
		m.icsAddStatus = "✓ Event updated and verified in Calendar"
	case msg.verified && msg.noDuplicates:
		m.icsInCalendar = true
		m.icsCheckStatus = icsStatusAddedVerified
		m.icsAddStatus = "✓ Event added and verified in Calendar (no duplicates)"
	case msg.verified:
		m.icsInCalendar = true
		m.icsCheckStatus = icsStatusAddedWithDups
		m.icsAddStatus = "⚠ Event added, but duplicate entries detected in Calendar"
	case msg.existed:
		m.icsCheckStatus = icsStatusInCalendar
		m.icsInCalendar = true
		m.icsAddStatus = "Already present in Google Calendar"
	}
	m.detailVpDirty = true
	return m, nil
}

// handleICSMsg routes an invitation's calendar check and add replies.
func (m *tuiModel) handleICSMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case icsCalCheckMsg:
		return m.handleICSCalCheck(msg)
	case icsCalAddMsg:
		return m.handleICSCalAdd(msg)
	}
	return m, nil
}

// clearSpamUndoBanner drops the "U undoes the spam mark" banner once its three
// seconds are up.
func (m *tuiModel) clearSpamUndoBanner() (tea.Model, tea.Cmd) {
	if !m.undoSpamVisible() {
		m.undoSpamBanner = ""
	}
	return m, nil
}

// handleLLMDoneMsg routes the messages the LLM requests finish
// with: a summary, a thread summary, a drafted reply, a meeting, a
// subject line.
func (m *tuiModel) handleLLMDoneMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case summaryLoadedMsg:
		return m.handleSummaryLoaded(msg)
	case threadSummaryDoneMsg:
		return m.handleThreadSummaryDone(msg)
	case replyDraftDoneMsg:
		return m.handleReplyDraftDone(msg)
	case meetingFoundMsg:
		return m.handleMeetingFound(msg)
	case subjectSuggestedMsg:
		return m.handleSubjectSuggested(msg)
	}
	return m, nil
}

func (m *tuiModel) updateInner(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.handleWindowSize(msg)
	case tea.KeyMsg:
		return m.key(msg)
	case tea.MouseMsg:
		return m.handleMouse(msg)
	case sentToastExpiredMsg:
		return m, nil // the redraw drops the toast
	case foldersLoadedMsg:
		return m.handleFoldersLoaded(msg)
	case emailsLoadedMsg:
		return m.handleEmailsLoaded(msg)
	case classifyDoneMsg:
		slog.Info("classifyDoneMsg: reloading folder display after background classification")
		m.loadCachedEmailsForFolder(m.currentF)
		return m, nil
	case detailMsg:
		return m.handleDetailLoaded(msg)
	case doneMsg:
		return m.handleDoneMsg(msg)
	case spamDoneMsg:
		return m.handleSpamDone(msg)
	case unspamDoneMsg:
		return m.handleUnspamDone(msg)
	case markedSpamDoneMsg:
		return m.handleMarkedSpamDone(msg)
	case spamClassifiedMsg:
		return m.handleSpamClassified(msg)
	case archiveDoneMsg:
		return m.handleArchiveDone(msg)
	case deleteDoneMsg:
		return m.handleDeleteDone(msg)
	case browserOpenedMsg:
		m.reportActionOutcome(msg.err, "failed to open browser", "Opened message in browser")
		return m, nil
	case blockDoneMsg:
		return m.handleBlockDone(msg)
	case unsubPreparedMsg, unsubDoneMsg:
		return m.handleUnsubMsg(msg)
	case saveEmailDoneMsg:
		return m.handleSaveEmailDone(msg)
	case accountMoveDoneMsg, movePickerLoadedMsg:
		return m.handleMoveMsg(msg)
	case accountCopyDoneMsg:
		return m.handleAccountCopyDone(msg)
	case snoozeDoneMsg:
		return m.handleSnoozeDone(msg)
	case screenerLoadedMsg:
		return m.handleScreenerLoaded(msg)
	case screenerApproveDoneMsg:
		return m.handleScreenerApproveDone(msg)
	case ruleLoadDoneMsg, ruleApplyDoneMsg:
		return m.handleRuleMsg(msg)
	case undoDoneMsg:
		return m.handleUndoDone(msg)
	case originalFetchedMsg:
		return m.handleOriginalFetched(msg)
	case composeEditorFinishedMsg:
		return m.handleComposeEditorFinished(msg)
	case draftSyncedMsg:
		return m.handleDraftSynced(msg)
	case clearSpamUndoMsg:
		return m.clearSpamUndoBanner()
	case messageReadyToSaveMsg:
		return m.handleMessageReadyToSave(msg)
	case noticeExpiredMsg:
		return m, nil
	case summaryLoadedMsg, threadSummaryDoneMsg, replyDraftDoneMsg, meetingFoundMsg, subjectSuggestedMsg:
		return m.handleLLMDoneMsg(msg)
	case emailSentMsg:
		return m.handleEmailSent(msg)
	case sendTickMsg:
		return m.handleSendTick(msg)
	case errMsg:
		return m.handleErrMsg(msg)
	case bgCheckDoneMsg:
		m.bgCheckingMail = false
		if msg.foreground {
			m.endFetchLoad()
		}
		return m, nil
	case icsCalCheckMsg, icsCalAddMsg:
		return m.handleICSMsg(msg)
	case ReportMsg:
		return m.handleReport(msg)
	case accountLoginFinishedMsg:
		return m.handleAccountLoginFinished(msg)
	case timeTickMsg:
		return m.handleTimeTick()
	case relayStatusMsg:
		return m.handleRelayStatus(msg)
	case messageReadyForPipeMsg:
		return m.handleMessageReadyForPipe(msg)
	case pipeFinishedMsg:
		m.reportPipeOutcome(msg)
		return m, nil
	case bulkArchiveDoneMsg, bulkDeleteDoneMsg, bulkMarkReadDoneMsg, bulkSpamDoneMsg, bulkFlagDoneMsg:
		return m.handleBulkDone(msg)
	case conversationDoneMsg, remoteSearchDoneMsg, virtualMailboxLoadedMsg, attFinderScanMsg, attFinderFetchedMsg:
		return m.handleOpenedSetMsg(msg)
	case mboxExportDoneMsg:
		return m.handleMboxExportDone(msg)
	default:
		return m, nil
	}
}

// handleOpenedSetMsg runs the replies that open a result set as the
// message list: a conversation (V), a remote search, or a saved set
// opened from the cache.
func (m *tuiModel) handleOpenedSetMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case conversationDoneMsg:
		return m.handleConversationDone(msg)
	case remoteSearchDoneMsg:
		return m.handleRemoteSearchDone(msg)
	case virtualMailboxLoadedMsg:
		return m.handleVirtualMailboxLoaded(msg)
	case attFinderScanMsg, attFinderFetchedMsg:
		return m.handleAttFinderMsg(msg)
	}
	return m, nil
}

// handleAccountLoginFinished switches to the account a sign-in was for, or
// says why the sign-in failed.
func (m *tuiModel) handleAccountLoginFinished(msg accountLoginFinishedMsg) (tea.Model, tea.Cmd) {
	m.accountOverlayOpen = false
	if msg.err != nil {
		m.err = fmt.Errorf("login failed for %q: %w", msg.acc.Name, msg.err)
		m.showError = true
		return m, nil
	}
	return m.switchAccount(msg.acc)
}

// reportActionOutcome records the result of a deferred background action: a
// failure surfaces errPrefix plus the error, a success shows okMsg in the
// status line.
func (m *tuiModel) reportActionOutcome(err error, errPrefix, okMsg string) {
	if err != nil {
		m.err = fmt.Errorf("%s: %w", errPrefix, err)
		m.showError = true
		return
	}
	m.saveStatus = okMsg
	m.saveStatusTime = time.Now()
}
