package tui

import (
	"sort"
	"time"

	"github.com/sarielhp/feral/email"
)

const detachedSettleIdle = 30 * time.Second

func (m *tuiModel) detachUnreadEnabled() bool {
	if cfg := m.Config(); cfg != nil {
		return cfg.DetachUnread
	}
	if m.cfg != nil {
		return m.cfg.DetachUnread
	}
	return false
}

func (m *tuiModel) resetDetachedState() {
	m.detachedIDs = make(map[email.ID]bool)
	m.attachedIDs = make(map[email.ID]bool)
	m.detachedThreadRoot = make(map[email.ID]threadKey)
}

func (m *tuiModel) ensureDetachedMaps() {
	if m.detachedIDs == nil {
		m.detachedIDs = make(map[email.ID]bool)
	}
	if m.attachedIDs == nil {
		m.attachedIDs = make(map[email.ID]bool)
	}
	if m.detachedThreadRoot == nil {
		m.detachedThreadRoot = make(map[email.ID]threadKey)
	}
}

func (m *tuiModel) syncDetachedIDs() {
	m.ensureDetachedMaps()
	present := make(map[email.ID]bool, len(m.rawEmails))
	for _, em := range m.rawEmails {
		present[em.ID] = true
		if !em.IsRead && !m.attachedIDs[em.ID] {
			m.detachedIDs[em.ID] = true
		}
	}
	for id := range m.detachedIDs {
		if !present[id] {
			delete(m.detachedIDs, id)
		}
	}
	for id := range m.attachedIDs {
		if !present[id] {
			delete(m.attachedIDs, id)
		}
	}
}

func threadMembership(roots []*email.ThreadNode) (map[email.ID]bool, map[email.ID]threadKey) {
	inThread := make(map[email.ID]bool)
	rootOf := make(map[email.ID]threadKey)
	for _, root := range roots {
		if len(root.Children) == 0 {
			continue
		}
		rk := threadNodeKey(root)
		var mark func(n *email.ThreadNode)
		mark = func(n *email.ThreadNode) {
			inThread[n.Email.ID] = true
			rootOf[n.Email.ID] = rk
			for _, c := range n.Children {
				mark(c)
			}
		}
		mark(root)
	}
	return inThread, rootOf
}

func (m *tuiModel) sortDetachedEmails(rows []email.Email) {
	sort.SliceStable(rows, func(i, j int) bool {
		return compareThreadOrder(
			isBadEmail(&rows[i]),
			isBadEmail(&rows[j]),
			rows[i].EmailDate,
			rows[j].EmailDate,
			rows[i].ID,
			rows[j].ID,
			m.sortReverse,
		)
	})
}

func clearDetachedThreadFields(em *email.Email, inMultiThread bool) {
	em.ThreadDepth = 0
	em.ThreadPrefix = ""
	em.ThreadHasReplies = false
	em.ThreadRepliesCount = 0
	em.ThreadCollapsed = false
	em.ThreadHiddenUnread = false
	em.ThreadSenderSummary = ""
	em.ThreadCCSummary = ""
	em.ThreadDetached = inMultiThread
}

func (m *tuiModel) rebuildDetachedThreadedEmails() {
	m.syncDetachedIDs()
	inThread, rootOf := threadMembership(email.BuildThreadTree(m.rawEmails))
	m.detachedThreadRoot = rootOf

	var threadedRaw, detachedRaw []email.Email
	for _, em := range m.rawEmails {
		if m.detachedIDs[em.ID] {
			detachedRaw = append(detachedRaw, em)
			continue
		}
		threadedRaw = append(threadedRaw, em)
	}

	threadedVisible := m.flattenThreadRoots(email.BuildThreadTree(threadedRaw))
	m.sortDetachedEmails(detachedRaw)
	for i := range detachedRaw {
		clearDetachedThreadFields(&detachedRaw[i], inThread[detachedRaw[i].ID])
	}

	visible := m.mergeThreadAndDetachedSections(threadedVisible, detachedRaw, len(threadedRaw))
	m.emails = m.filterRows(visible)
}

func (m *tuiModel) mergeThreadAndDetachedSections(threaded, detached []email.Email, threadedCount int) []email.Email {
	if m.sortReverse {
		for i := range detached {
			detached[i].ThreadIndex = i + 1
		}
		for i := range threaded {
			threaded[i].ThreadIndex += len(detached)
		}
		return append(detached, threaded...)
	}
	for i := range detached {
		detached[i].ThreadIndex = threadedCount + i + 1
	}
	return append(threaded, detached...)
}

func (m *tuiModel) settleDetachedReads(now time.Time) bool {
	if !m.detachUnreadEnabled() || len(m.detachedIDs) == 0 || m.mode != modeIndex {
		return false
	}
	if m.inSearch || m.treeOpen || m.accountOverlayOpen || m.menuOpen || m.spamMenuOpen || m.blockModalOpen || m.removeConfirm != nil || m.showLoad != "" {
		return false
	}
	if m.lastActivityTime.IsZero() || now.Sub(m.lastActivityTime) < detachedSettleIdle {
		return false
	}

	readByID := make(map[email.ID]bool, len(m.rawEmails))
	for _, em := range m.rawEmails {
		isRead := em.IsRead
		if v, ok := m.isRead[em.ID]; ok {
			isRead = v
		}
		readByID[em.ID] = isRead
	}

	selID := m.currentEmailID()
	changed := false
	for id := range m.detachedIDs {
		if id == selID || !readByID[id] {
			continue
		}
		delete(m.detachedIDs, id)
		changed = true
	}
	if !changed {
		return false
	}

	m.rebuildVisibleEmails()
	m.restoreSelectionByID(selID)
	m.adjustScrollOffset()
	return true
}

func (m *tuiModel) restoreSelectionByID(id email.ID) {
	if id == "" {
		return
	}
	for i, em := range m.emails {
		if em.ID == id {
			m.eIdx = i
			m.selectedID = id
			return
		}
	}
	if len(m.emails) > 0 {
		m.eIdx = min(m.eIdx, len(m.emails)-1)
		m.selectedID = m.emails[m.eIdx].ID
		return
	}
	m.eIdx = 0
	m.selectedID = ""
}

// detachAttachedSubtree puts the messages under root that Tab attached
// out of the detached rows back among them, so folding a thread also
// restores the order those messages were detached in. A message since
// read stays in its thread: syncDetachedIDs would not detach it.
func (m *tuiModel) detachAttachedSubtree(root *email.ThreadNode) {
	if root == nil || !m.detachUnreadEnabled() {
		return
	}
	m.ensureDetachedMaps()
	stack := []*email.ThreadNode{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		stack = append(stack, n.Children...)
		if n.Email == nil || !m.attachedIDs[n.Email.ID] {
			continue
		}
		if _, wasDetached := m.detachedThreadRoot[n.Email.ID]; !wasDetached {
			continue
		}
		read := n.Email.IsRead
		if v, known := m.isRead[n.Email.ID]; known {
			read = v
		}
		if read {
			continue
		}
		delete(m.attachedIDs, n.Email.ID)
		m.detachedIDs[n.Email.ID] = true
	}
}

// detachAttachedAgain is the second Tab on a message the first Tab
// attached: its thread folds back to the root and the attached
// messages return to the detached rows, restoring the order Tab
// found. It reports whether it handled the key.
func (m *tuiModel) detachAttachedAgain(emailID email.ID) bool {
	if !m.detachUnreadEnabled() || !m.attachedIDs[emailID] {
		return false
	}
	if _, ok := m.detachedThreadRoot[emailID]; !ok {
		return false
	}
	roots := email.BuildThreadTree(m.rawEmails)
	target := findThreadNode(roots, emailID)
	if target == nil || !threadIsUnfolded(target, m.expandedThreads) {
		return false
	}
	root := target
	for root.Parent != nil {
		root = root.Parent
	}
	collapseThreadSubtree(root, m.expandedThreads)
	m.detachAttachedSubtree(root)
	m.rebuildVisibleEmails()
	m.restoreSelectionByID(emailID)
	m.adjustScrollOffset()
	return true
}

func (m *tuiModel) attachDetachedToThread(emailID email.ID) bool {
	if !m.detachUnreadEnabled() || !m.detachedIDs[emailID] {
		return false
	}
	if _, ok := m.detachedThreadRoot[emailID]; !ok {
		return false
	}
	m.ensureDetachedMaps()
	delete(m.detachedIDs, emailID)
	m.attachedIDs[emailID] = true

	fullRoots := email.BuildThreadTree(m.rawEmails)
	if target := findThreadNode(fullRoots, emailID); target != nil {
		for p := target.Parent; p != nil; p = p.Parent {
			m.expandedThreads[threadNodeKey(p)] = true
		}
		if len(target.Children) > 0 {
			m.expandedThreads[threadNodeKey(target)] = true
		}
	}

	m.rebuildVisibleEmails()
	m.restoreSelectionByID(emailID)
	m.adjustScrollOffset()
	m.revealThreadBelow()
	return true
}
