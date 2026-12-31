package tui

import (
	"fmt"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"log/slog"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/mailclient"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *tuiModel) kIndexOpenDetail(_ tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.eIdx >= 0 && m.eIdx < len(m.emails) {
		em := m.emails[m.eIdx]
		if em.ThreadHasReplies && !m.expandedThreads[threadKeyOf(&em)] {
			m.expandRecursively(em.ID)
			m.rebuildVisibleEmails()
			for i, e := range m.emails {
				if e.ID == m.selectedID {
					m.eIdx = i
					break
				}
			}
			return m, nil
		}
		m.mode = modeDetail
		m.openAccount = em.Account
		m.selectedID = em.ID
		m.detailSplitOpen = false
		m.rightPaneFocus = false
		var cmds []tea.Cmd
		if cmd := m.markReadOnOpen(m.eIdx); cmd != nil {
			cmds = append(cmds, cmd)
		}
		h := 20
		if m.height > 0 {
			h = max(5, m.height-2)
		}
		if m.width > 0 {
			m.vp.Width = max(20, m.width-2)
			m.vp.Height = h
		}
		m.vp.SetContent("")
		m.clearDetailHeaders()
		m.detailCrypto = nil
		m.detail = "(Loading message...)"
		cmds = append(cmds, m.loadDetailCmd(m.selectedID))
		return m, tea.Batch(cmds...)
	}
	return m, nil
}

// markReadOnOpen marks the row at index i read when its message is shown,
// lowering the folder's unread count locally and returning the server mark
// command, if any.
func (m *tuiModel) markReadOnOpen(i int) tea.Cmd {
	if i < 0 || i >= len(m.emails) || m.emails[i].IsRead {
		return nil
	}
	id := m.emails[i].ID
	m.emails[i].IsRead = true
	m.noteRead(id, true)
	m.adjustFolderUnread(m.currentF, -1)
	return m.markAsReadCmd(id)
}

func (m *tuiModel) markAsReadCmd(msgID email.ID) tea.Cmd {
	return m.markReadStateCmd(msgID, true)
}

func (m *tuiModel) markAsUnreadCmd(msgID email.ID) tea.Cmd {
	return m.markReadStateCmd(msgID, false)
}

// Capture the selected account before starting the asynchronous request.
func (m *tuiModel) markReadStateCmd(msgID email.ID, read bool) tea.Cmd {
	if m.messageRefusesChanges(msgID) || m.client == nil || m.client.Config() == nil {
		return nil
	}
	ids := []email.ID{msgID}
	plan := m.planAction(ids, m.currentF)
	return func() tea.Msg {
		client, err := m.targetClient(plan, msgID)
		if err != nil {
			slog.Error("cannot resolve account for read mark", slog.String("msgID", string(msgID)), slog.Any("error", err))
			return nil
		}
		if mailclient.Refuses(client) {
			return nil
		}
		if markErr := setReadOnServer(accountBatch{client: client, ids: ids}, read, true); markErr != nil {
			slog.Error("failed to set read mark", slog.String("msgID", string(msgID)), slog.Any("error", markErr))
		}
		return nil
	}
}

// toggleReadCurrentEmail flips the current message between read and unread.
func (m *tuiModel) toggleReadCurrentEmail() (tea.Model, tea.Cmd) {
	targetID := m.currentEmailID()
	if targetID == "" {
		return m, nil
	}
	if m.isReadOnly() {
		verb := "mark read"
		if em := m.findEmailByID(targetID); em != nil && em.IsRead {
			verb = "mark unread"
		}
		return m, m.showReadOnlyWould(verb, 1, "")
	}
	wasRead := m.isRead[targetID]
	if row := m.findEmailByID(targetID); row != nil {
		wasRead = row.IsRead
	}
	m.noteRead(targetID, !wasRead)
	if wasRead {
		m.adjustFolderUnread(m.currentF, 1)
		return m, m.markAsUnreadCmd(targetID)
	}
	m.adjustFolderUnread(m.currentF, -1)
	return m, m.markAsReadCmd(targetID)
}

// markFolderRead marks every unread message in the current view read, on the
// server and in the local read cache. The messages that are already read are
// left out, so the count is what changed and no backend is asked to redo work.
func (m *tuiModel) markFolderRead() (tea.Model, tea.Cmd) {
	if m.isReadOnly() {
		count := 0
		for i := range m.emails {
			if !m.emails[i].IsRead {
				count++
			}
		}
		return m, m.showReadOnlyWould("mark read", count, "")
	}
	ids := make([]email.ID, 0, len(m.emails))
	for i := range m.emails {
		if m.emails[i].IsRead {
			continue
		}
		m.emails[i].IsRead = true
		key := m.rowKey(m.emails[i])
		m.noteRead(key, true)
		ids = append(ids, key)
	}
	if len(ids) == 0 {
		m.saveStatus = "Every message in this view is already read."
		m.saveStatusTime = time.Now()
		return m, nil
	}
	m.adjustFolderUnread(m.currentF, -int64(len(ids)))
	plan := m.planAction(ids, m.currentF)
	return m, func() tea.Msg {
		o := m.dispatchBulkMarkRead(plan, ids, true)
		return bulkMarkReadDoneMsg{ids: o.done, read: true, err: o.err}
	}
}

// kIndexActions runs the list action a key is bound to (tui_keymap.go). An
// Alt chord bound to an action runs it -- the view actions by default --
// and any other Alt chord opens the menu.
func (m *tuiModel) kIndexActions(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.Alt || k.String() == "alt" {
		if run := keyHandlers[groupList][m.keyAction(groupList, k)]; run != nil {
			return run(m)
		}
		return m.openMenu()
	}
	return m.runKeyAction(groupList, k)
}

// openMenu opens the menu bar on its first menu and first item.
func (m *tuiModel) openMenu() (tea.Model, tea.Cmd) {
	m.menuOpen = true
	m.menuIndex = 0
	m.menuCursor = 0
	return m, nil
}

// openPipePrompt asks for a command to pipe the message to.
func (m *tuiModel) openPipePrompt() (tea.Model, tea.Cmd) {
	m.inPipePrompt = true
	m.pipeCommand = ""
	return m, nil
}

// openRemoteSearch asks for a query to run on the server.
func (m *tuiModel) openRemoteSearch() (tea.Model, tea.Cmd) {
	m.inRemoteSearch = true
	m.remoteSearchQuery = ""
	return m, nil
}

// openTagPatternPrompt asks for a pattern to tag the messages it matches.
func (m *tuiModel) openTagPatternPrompt() (tea.Model, tea.Cmd) {
	m.inTagPatternPrompt = true
	m.tagPatternQuery = ""
	return m, nil
}

// openTagPrefix waits for the key that says what to do with the tagged set.
func (m *tuiModel) openTagPrefix() (tea.Model, tea.Cmd) {
	m.inTagPrefix = true
	return m, nil
}

// openSavedSearches opens the saved result sets.
func (m *tuiModel) openSavedSearches() (tea.Model, tea.Cmd) {
	m.openVirtualBrowser()
	return m, nil
}

// composeNew starts a new message.
func (m *tuiModel) composeNew() (tea.Model, tea.Cmd) {
	return m, m.composeCmd("")
}

// startListSearch opens the list's filter, ending one already in place.
func (m *tuiModel) startListSearch() (tea.Model, tea.Cmd) {
	m.endListFilter()
	m.inSearch = true
	return m, nil
}

func (m *tuiModel) startFuzzyAll() (tea.Model, tea.Cmd) {
	m.startFuzzySearch(true)
	return m, nil
}

func (m *tuiModel) startFuzzyFolder() (tea.Model, tea.Cmd) {
	m.startFuzzySearch(false)
	return m, nil
}

// loadMoreKey fetches the next page of a server search; elsewhere it says
// that is what the key is for.
func (m *tuiModel) loadMoreKey() (tea.Model, tea.Cmd) {
	if !isSearchView(m.currentF) {
		return m, m.showNotice("+ only works in search results")
	}
	return m.loadMoreSearchResults()
}

// listTarget is the message under the list's cursor, if there is one.
func (m *tuiModel) listTarget() (email.ID, bool) {
	if m.eIdx < 0 || m.eIdx >= len(m.emails) {
		return "", false
	}
	return m.emails[m.eIdx].ID, true
}

func (m *tuiModel) replyFromList() (tea.Model, tea.Cmd)     { return m.replyToListTarget(replyToSender) }
func (m *tuiModel) replyAllFromList() (tea.Model, tea.Cmd)  { return m.replyToListTarget(replyToAll) }
func (m *tuiModel) replyListFromList() (tea.Model, tea.Cmd) { return m.replyToListTarget(replyToList) }

func (m *tuiModel) replyToListTarget(mode replyMode) (tea.Model, tea.Cmd) {
	id, ok := m.listTarget()
	if !ok {
		return m, nil
	}
	return m, m.replyCmd(id, mode)
}

func (m *tuiModel) forwardFromList() (tea.Model, tea.Cmd) {
	id, ok := m.listTarget()
	if !ok {
		return m, nil
	}
	return m, m.forwardCmd(id)
}

func (m *tuiModel) openAliasesFromList() (tea.Model, tea.Cmd) {
	return m.openAliasBrowser(false, "", "")
}

// startFuzzySearch opens the in-list fuzzy filter over the folder on screen, or
// over the whole cache when global is set. It is the shared body of the "~"
// and "!" keys, which differ only in that scope. A filter already in place is
// ended first, so a second "~" does not save the whole cache as the folder.
func (m *tuiModel) startFuzzySearch(global bool) {
	m.endListFilter()
	if global {
		m.loadAllCachedEmails()
	}
	m.fuzzySearch = true
	m.fuzzyGlobal = global
	m.inSearch = true
	m.searchQuery = ""
	m.rebuildVisibleEmails()
	if len(m.emails) > 0 {
		m.eIdx = 0
		m.selectedID = m.emails[0].ID
	}
}

func (m *tuiModel) currentEmailID() email.ID {
	if m.mode == modeIndex && m.eIdx >= 0 && m.eIdx < len(m.emails) {
		return m.emails[m.eIdx].ID
	}
	if m.mode == modeDetail && m.openID != "" {
		return m.openID
	}
	return m.selectedID
}

// refuseGone refuses an action on the open message once a reload no longer
// lists it: another program moved it, so the folder on screen is not where it
// is, and its text stays only to be read.
func (m *tuiModel) refuseGone(id email.ID) bool {
	if id == "" || id != m.openGone {
		return false
	}
	m.saveStatus = "This message is no longer in " + folderDisplayName(m.currentF) + "; go back to the list"
	m.saveStatusTime = time.Now()
	return true
}

// listsMessage reports whether the folder's rows, filtered or not, hold id.
func (m *tuiModel) listsMessage(id email.ID) bool {
	for i := range m.rawEmails {
		if m.rawEmails[i].ID == id && (!isUnifiedInbox(m.currentF) || m.openAccount == "" || m.rawEmails[i].Account == m.openAccount) {
			return true
		}
	}
	return false
}

// noteOpenAfterReload keeps the reader true to its message after a reload:
// wasListed says whether the rows held it before. A message that left is
// marked gone, and said to be.
func (m *tuiModel) noteOpenAfterReload(wasListed bool) {
	if m.mode != modeDetail || m.openID == "" {
		return
	}
	if m.listsMessage(m.openID) {
		m.openGone = ""
		return
	}
	if _, pending := m.pendingEmails[m.openID]; wasListed && !pending {
		m.openGone = m.openID
		m.refuseGone(m.openID)
	}
}

// beginEmailAction resolves the current email and refuses to act in read-only
// mode, reporting what the verb would have done. ok is false when there is
// nothing to act on or the session forbids it; cmd is then the notice's
// expiry tick for the caller to return, or nil when there is none.
func (m *tuiModel) beginEmailAction(verb string) (email.ID, bool, tea.Cmd) {
	targetID := m.currentEmailID()
	if targetID == "" || m.refuseGone(targetID) {
		return "", false, nil
	}
	if m.messageRefusesChanges(targetID) {
		return "", false, m.showReadOnlyWould(verb, 1, "")
	}
	if refused, cmd := m.refuseReadOnly(verb, 1, ""); refused {
		return "", false, cmd
	}
	return targetID, true, nil
}

// refuseReadOnly reports the would-have-happened notice and reports true
// under --read-only, for an action that would change the server or record
// a change that did not happen; cmd is the notice's expiry tick.
func (m *tuiModel) refuseReadOnly(verb string, count int, dest string) (bool, tea.Cmd) {
	if !m.isReadOnly() {
		return false, nil
	}
	return true, m.showReadOnlyWould(verb, count, dest)
}

// stageEmailRemoval ghosts a message for an action that moves it out of the
// folder: it expands the thread, drops the row and marks it pending.
func (m *tuiModel) stageEmailRemoval(targetID email.ID, pending pendingOpType) {
	if m.triageOpen {
		// The message triage is showing is leaving; its done message
		// advances triage to the next one (tui_triage.go).
		m.triagePendingID = targetID
	}
	key := m.scopedSelection(targetID)
	m.expandThreadForRemoval(targetID)
	m.removeEmailByID(key)
	m.addPending(key, pending)
	m.showList()
}

// removeCurrentEmail carries out an action that moves the current email out of
// the folder: it resolves the target, refuses in read-only mode, ghosts the row
// and returns the command that performs the move.
func (m *tuiModel) removeCurrentEmail(pending pendingOpType, cmd func(email.ID, actionPlan) tea.Cmd) (tea.Model, tea.Cmd) {
	if m.refuseInSearchView() {
		return m, nil
	}
	targetID, ok, noticeCmd := m.beginEmailAction(pendingVerb(pending))
	if !ok {
		return m, noticeCmd
	}
	return m.removeEmail(targetID, pending, cmd)
}

// removeEmail ghosts targetID and returns the command that moves it out of
// the folder; the caller has already refused what must be refused.
func (m *tuiModel) removeEmail(targetID email.ID, pending pendingOpType, cmd func(email.ID, actionPlan) tea.Cmd) (tea.Model, tea.Cmd) {
	// The plan is taken before the row goes: afterwards nothing says which
	// account a unified-inbox message belongs to.
	plan := m.planAction([]email.ID{targetID}, m.currentF)
	m.stageEmailRemoval(targetID, pending)
	return m, cmd(targetID, plan)
}

func (m *tuiModel) archiveCurrentEmail() (tea.Model, tea.Cmd) {
	// m.currentF is captured here, on the Update goroutine, not inside the command.
	return m.removeCurrentEmail(pendingArchive, m.cmdArchive)
}

func (m *tuiModel) spamCurrentEmail() (tea.Model, tea.Cmd) {
	targetID, ok, cmd := m.beginEmailAction("mark as spam")
	if !ok {
		return m, cmd
	}
	return m.spamEmail(targetID)
}

// spamEmail marks targetID as spam, with the short undo banner; the caller
// has already refused what must be refused.
func (m *tuiModel) spamEmail(targetID email.ID) (tea.Model, tea.Cmd) {
	m.lastSpammedTime = time.Now()
	m.undoSpamBanner = "Marked as spam — " + m.keyHint(groupList, "undo") + " to undo"

	plan := m.planAction([]email.ID{targetID}, m.currentF)
	m.stageEmailRemoval(targetID, pendingSpam)

	var cmds []tea.Cmd
	cmds = append(cmds, m.cmdSpam(targetID, plan))
	cmds = append(cmds, tea.Tick(undoSpamTTL, func(t time.Time) tea.Msg {
		return clearSpamUndoMsg{time: t}
	}))
	return m, tea.Batch(cmds...)
}

func (m *tuiModel) unspamCurrentEmail() (tea.Model, tea.Cmd) {
	if m.refuseGone(m.currentEmailID()) {
		return m, nil
	}
	return m.unspamEmailByID(m.currentEmailID())
}

func (m *tuiModel) unspamEmailByID(targetID email.ID) (tea.Model, tea.Cmd) {
	if targetID == "" {
		return m, nil
	}
	if m.isReadOnly() {
		return m, m.showReadOnlyWould("unspam", 1, "")
	}
	// The plan is taken before the row goes, as every other action's is:
	// afterwards nothing says which account a unified-inbox message is in.
	plan := m.planAction([]email.ID{targetID}, m.currentF)
	if !strings.EqualFold(m.currentF, "inbox") {
		m.expandThreadForRemoval(targetID)
		m.removeEmailByID(targetID)
	}
	m.addPending(plan.key(targetID), pendingUnspam)
	m.showList()
	m.showLoad = loadUnspamming
	m.loadEscNoted = false
	return m, m.cmdUnspam(targetID, plan)
}

func (m *tuiModel) deleteCurrentEmail() (tea.Model, tea.Cmd) {
	return m.removeCurrentEmail(pendingDelete, m.cmdDelete)
}

// kDetail gives a key to the open message: the attachment pane or drawer
// when one has the focus, else the fixed navigation, else the message action
// the key is bound to (tui_keymap.go).
func (m *tuiModel) kDetail(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.rightPaneFocus {
		return m.kRightPane(k)
	}
	if m.attachmentDrawer {
		return m.kAttachmentDrawer(k)
	}
	s := k.String()
	a := m.keyAction(groupMessage, k)
	switch {
	case s == "tab" || a == actFocusPane:
		if m.resolveViewableAttachment() != nil && m.width >= 100 {
			m.rightPaneFocus = true
		}
	case a == actHidePane:
		if m.resolveViewableAttachment() != nil || m.hideRightPane {
			m.hideRightPane = !m.hideRightPane
			m.rightPaneFocus = false
			m.detailVpDirty = true
		}
	case m.scrollDetail(k, a):
		m.updateAttachmentFocusOnScroll()
	case k.Type == tea.KeyLeft || s == "left":
		return m.navigateDetailEmail(-1)
	case k.Type == tea.KeyRight || s == "right":
		return m.navigateDetailEmail(1)
	case k.Alt || s == "alt":
		if run := keyHandlers[groupMessage][a]; run != nil {
			return run(m)
		}
		return m.openMenu()
	default:
		return m.runKeyAction(groupMessage, k)
	}
	return m, nil
}

// scrollDetail scrolls the message for a scrolling key, a the action it is
// bound to, and reports whether it was one.
func (m *tuiModel) scrollDetail(k tea.KeyMsg, a string) bool {
	s := k.String()
	switch {
	case k.Type == tea.KeyUp || a == actScrollUp:
		m.vp.ScrollUp(1)
	case k.Type == tea.KeyDown || a == actScrollDown:
		m.vp.ScrollDown(1)
	case s == "pageup" || s == "pgup":
		m.vp.ScrollUp(m.vp.Height)
	case s == "pagedown" || s == "pgdown" || s == "pgdn":
		m.vp.ScrollDown(m.vp.Height)
	case s == "home":
		m.vp.GotoTop()
	case s == "end":
		m.vp.GotoBottom()
	default:
		return false
	}
	return true
}

func (m *tuiModel) startDetailSearch() (tea.Model, tea.Cmd) {
	m.inDetailSearch = true
	m.detailSearch = ""
	return m, nil
}

func (m *tuiModel) replyFromMessage() (tea.Model, tea.Cmd) {
	return m, m.replyCmd(m.currentEmailID(), replyToSender)
}

func (m *tuiModel) replyAllFromMessage() (tea.Model, tea.Cmd) {
	return m, m.replyCmd(m.currentEmailID(), replyToAll)
}

func (m *tuiModel) replyListFromMessage() (tea.Model, tea.Cmd) {
	return m, m.replyCmd(m.currentEmailID(), replyToList)
}

func (m *tuiModel) forwardFromMessage() (tea.Model, tea.Cmd) {
	return m, m.forwardCmd(m.currentEmailID())
}

func (m *tuiModel) openAliasesFromMessage() (tea.Model, tea.Cmd) {
	addr, name := m.currentSender()
	return m.openAliasBrowser(false, addr, name)
}

func (m *tuiModel) navigateDetailEmail(delta int) (tea.Model, tea.Cmd) {
	if len(m.emails) == 0 {
		return m, nil
	}
	if delta > 0 && m.openGone != "" && m.eIdx < len(m.emails)-1 {
		delta-- // the row that left was replaced by the next one
	}
	m.eIdx += delta
	if m.eIdx < 0 {
		m.eIdx = 0
	}
	if m.eIdx >= len(m.emails) {
		m.eIdx = len(m.emails) - 1
	}
	m.selectedID = m.emails[m.eIdx].ID
	var cmds []tea.Cmd
	if cmd := m.markReadOnOpen(m.eIdx); cmd != nil {
		cmds = append(cmds, cmd)
	}
	m.vp.GotoTop()
	m.vp.SetContent("")
	m.clearDetailHeaders()
	m.detailCrypto = nil
	m.detail = "(Loading message...)"
	cmds = append(cmds, m.loadDetailCmd(m.selectedID))
	return m, tea.Batch(cmds...)
}

func (m *tuiModel) updateAttachmentFocusOnScroll() {
	if len(m.attachments) == 0 || m.attachmentLineOffset <= 0 {
		return
	}
	middleLine := m.vp.YOffset + (m.vp.Height / 2)
	attStart := m.attachmentLineOffset
	attEnd := m.attachmentLineOffset + len(m.attachments)
	if middleLine >= attStart && middleLine < attEnd {
		idx := middleLine - attStart
		m.detailSplitOpen = true
		if !m.attachmentDrawer || m.attCursor != idx {
			m.attachmentDrawer = true
			m.attCursor = idx
			m.detailVpDirty = true
		}
	} else if m.attachmentDrawer {
		m.attachmentDrawer = false
		m.detailVpDirty = true
	}
}

func (m *tuiModel) toggleFolderLock() (tea.Model, tea.Cmd) {
	if m.lockedFolders == nil {
		m.lockedFolders = make(map[string]bool)
	}
	key := strings.ToLower(m.currentF)
	m.lockedFolders[key] = !m.lockedFolders[key]
	if m.lockedFolders[key] {
		return m, m.showNotice(fmt.Sprintf("🔒 Folder %q locked as read-only", folderDisplayName(m.currentF)))
	}
	return m, m.showNotice(fmt.Sprintf("🔓 Folder %q unlocked", folderDisplayName(m.currentF)))
}

type saveEmailDoneMsg struct {
	id     email.ID
	folder string
	err    error
	// moved is the ids a bulk move filed elsewhere, which a saved set must stop
	// listing. A copy leaves it empty: the message stays where it was.
	moved []email.ID
	// undo is what the move took where, to move it back.
	undo []undoBatch
}

func (m *tuiModel) promptSaveMessageToFolder() (tea.Model, tea.Cmd) {
	if m.refuseGone(m.currentEmailID()) {
		return m, nil
	}
	return m.promptSaveMessageToFolderWithID(m.currentEmailID())
}

func (m *tuiModel) isMessageInFolder(targetID email.ID, folder string) bool {
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	if cfg == nil || cfg.AccountCache.IsZero() {
		return false
	}
	ids, err := folderindex.IDs(cfg.AccountCache, folder)
	if err != nil {
		return false
	}
	for _, id := range ids {
		if id == targetID {
			return true
		}
	}
	return false
}

func (m *tuiModel) saveEmailToFolder(targetID email.ID, srcFolder, destFolder string) (tea.Model, tea.Cmd) {
	if targetID == "" || destFolder == "" {
		return m, nil
	}
	// The row's own account decides, not the active one: in the
	// unified inbox a writable active account must not copy a
	// read-only account's message through its own client.
	if m.messageRefusesChanges(targetID) {
		return m, m.showReadOnlyWould("copy", 1, destFolder)
	}
	if m.client == nil {
		m.err = fmt.Errorf("mail client not configured")
		m.showError = true
		return m, nil
	}
	if !isUnifiedInbox(m.currentF) && m.isMessageInFolder(targetID, destFolder) {
		m.saveStatus = fmt.Sprintf("Message already in %s", destFolder)
		m.saveStatusTime = time.Now()
		return m, nil
	}

	m.saveStatus = fmt.Sprintf("Saving to %s...", destFolder)
	m.saveStatusTime = time.Now()

	plan := m.planAction([]email.ID{targetID}, m.currentF)
	return m, func() tea.Msg {
		client, err := m.targetClient(plan, targetID)
		if err != nil {
			return saveEmailDoneMsg{id: targetID, folder: destFolder, err: err}
		}
		if mailclient.Refuses(client) {
			return saveEmailDoneMsg{id: targetID, folder: destFolder, err: readOnlyWould("copy", 1, destFolder)}
		}
		if plan.unified() {
			srcFolder = client.InboxFolder().String()
		}
		err = client.CopyEmail([]email.ID{targetID}, label.FromServer(srcFolder), label.FromServer(destFolder))
		return saveEmailDoneMsg{id: targetID, folder: destFolder, err: err}
	}
}
