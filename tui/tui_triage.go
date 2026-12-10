package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Triage mode (I on the list): one message at a time, full width, each
// decided with the list's own actions. The cursor is the list's -- eIdx and
// selectedID -- so the removals those actions stage already position the
// next message, leaving triage puts the list on the last message seen, and
// there is no second index to keep in step. triagePendingID names the
// message whose decision is in flight: while it is set the displayed body
// is still that message, and the done message, not the key, advances.

// startTriage opens triage on the selected message and loads its body the
// way opening it would (marking it read, through the same command), minus
// the mode change: the list stays underneath, so showList on the way out
// and the actions' own showList calls need no triage case.
func (m *tuiModel) startTriage() (tea.Model, tea.Cmd) {
	if m.triageOpen {
		return m, nil
	}
	m.eIdx = max(0, min(m.eIdx, max(0, len(m.emails)-1)))
	if len(m.emails) == 0 {
		m.saveStatus = "Nothing to triage: this folder is empty."
		m.saveStatusTime = time.Now()
		return m, nil
	}
	m.selectedID = m.emails[m.eIdx].ID
	m.closeTree()
	m.endListFilter()
	m.endDetailFilter()
	m.splitPreview = false
	m.triageOpen = true
	m.triageFolder = m.currentF
	m.triagePendingID = ""
	m.triageRestoreID = ""
	m.triageAtEnd = false
	m.eIdx = max(0, min(m.eIdx, len(m.emails)-1))
	if len(m.emails) > 0 {
		m.selectedID = m.emails[m.eIdx].ID
	}
	return m, m.triageShowCurrent()
}

// leaveTriage ends triage: the list cursor lands on the last message seen
// (the removals and skips already left eIdx and selectedID there), then
// showList puts the list on screen, ending any message-view state with it.
func (m *tuiModel) leaveTriage() {
	m.triageOpen = false
	m.triagePendingID = ""
	m.triageRestoreID = ""
	m.triageAtEnd = false
	if len(m.emails) > 0 {
		m.eIdx = max(0, min(m.eIdx, len(m.emails)-1))
		m.selectedID = m.emails[m.eIdx].ID
	} else {
		m.eIdx = 0
		m.selectedID = ""
	}
	m.adjustScrollOffset()
	m.showList()
}

// triageShowCurrent loads the message at eIdx into the detail viewport the
// triage screen draws, as kIndexOpenDetail loads the open message.
func (m *tuiModel) triageShowCurrent() tea.Cmd {
	if len(m.emails) == 0 {
		m.triageAtEnd = true
		m.selectedID = ""
		m.clearDetailHeaders()
		m.detailCrypto = nil
		m.attachments = nil
		m.detail = "(No messages left in this folder.)"
		m.vp.GotoTop()
		m.vp.SetContent("")
		m.detailVpDirty = true
		return nil
	}
	m.triageAtEnd = false
	m.eIdx = max(0, min(m.eIdx, len(m.emails)-1))
	em := m.emails[m.eIdx]
	m.selectedID = em.ID
	var cmds []tea.Cmd
	if !em.IsRead {
		m.emails[m.eIdx].IsRead = true
		m.noteRead(em.ID, true)
		if cmd := m.markAsReadCmd(em.ID); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	m.vp.GotoTop()
	m.vp.SetContent("")
	m.clearDetailHeaders()
	m.detailCrypto = nil
	m.detail = "(Loading message...)"
	m.detailVpDirty = true
	m.detailSplitOpen = false
	m.rightPaneFocus = false
	m.attachmentDrawer = false
	cmds = append(cmds, m.loadDetailCmd(em.ID))
	return tea.Batch(cmds...)
}

// triageMove shows the message delta places away, clamped to the list.
// Asking to move past the last message stays where it is and says so:
// the header becomes the end of triage, instead of the key doing
// nothing. Moving back clears that; at the first message, back stays.
func (m *tuiModel) triageMove(delta int) tea.Cmd {
	if len(m.emails) == 0 {
		return nil
	}
	next := max(0, min(len(m.emails)-1, m.eIdx+delta))
	if next == m.eIdx {
		if delta > 0 {
			m.triageAtEnd = true
		}
		return nil
	}
	m.triageAtEnd = false
	m.eIdx = next
	m.adjustScrollOffset()
	return m.triageShowCurrent()
}

// triageAdvanceAfterDone is the done side of a triage decision: the action
// staged the removal at its key (archive, delete, spam) or at its done
// message (snooze), so eIdx already names the next message; show it. A
// done message for anything else leaves triage alone.
func (m *tuiModel) triageAdvanceAfterDone(id email.ID) tea.Cmd {
	if !m.triageOpen || m.triagePendingID != id {
		return nil
	}
	m.triagePendingID = ""
	return m.triageShowCurrent()
}

// triageRestoreAfterUndo is the message an undo put back into triage's
// folder, or "": the first message of the first batch undo moved back
// there. A flag batch moves nothing into any folder, so undoing a flag
// change restores no message and triage stays where it is. In the
// unified inbox any folder's return may be on screen; the reload that
// follows is what decides, in triageStepToRestored.
func (m *tuiModel) triageRestoreAfterUndo(batches []undoBatch) email.ID {
	if !m.triageOpen {
		return ""
	}
	folder := m.triageFolder
	if folder == "" {
		folder = m.currentF
	}
	for _, b := range batches {
		restoredHere := isUnifiedInbox(folder) || strings.EqualFold(b.to.String(), folder)
		if len(b.ids) > 0 && len(b.flagged) == 0 && b.to.String() != "" && restoredHere {
			return b.ids[0]
		}
	}
	return ""
}

// triageStepToRestored steps triage back onto the message its undo
// restored, once the folder reload has brought it back into the list,
// and shows it. A restored message the reload does not list -- another
// folder's return, or one the server did not in fact restore -- leaves
// the cursor where the reload put it.
func (m *tuiModel) triageStepToRestored() tea.Cmd {
	id := m.triageRestoreID
	m.triageRestoreID = ""
	if !m.triageOpen || id == "" || m.fuzzyGlobal {
		return nil
	}
	for i, e := range m.emails {
		if e.ID == id {
			m.eIdx = i
			return m.triageShowCurrent()
		}
	}
	return nil
}

// triageAfterReload is what a folder reload shows in triage. A restore
// steps back onto its message; otherwise, when the reload moved the
// cursor off the message whose body is on screen, the cursor's message
// is shown instead -- or triage ends, when nothing is left -- so the
// body a decision key acts on is the body the person read.
func (m *tuiModel) triageAfterReload(shownID email.ID) tea.Cmd {
	if cmd := m.triageStepToRestored(); cmd != nil {
		return cmd
	}
	if m.triageOpen && m.selectedID != shownID {
		return m.triageShowCurrent()
	}
	return nil
}

// triageDecisions are the actions triage runs: the ones a decision needs,
// plus flag and undo. Each runs through runKeyAction in the list's group,
// so keys.json remaps, read-only refusals, confirmations and undo
// recording are the list's own. Flagging stages no removal and sets no
// triagePendingID, so its done message records undo but does not advance:
// the message stays and its marker is what changes. Undo runs the list's
// undo; what it restored into this folder is stepped back onto when the
// reload its done message starts lands (triageStepToRestored).
var triageDecisions = map[string]bool{
	"archive": true,
	"delete":  true,
	"snooze":  true,
	"spam":    true,
	"reply":   true,
	"flag":    true,
	"undo":    true,
}

// kTriage owns the keys while triage is on screen. Esc and q leave (Esc
// dismisses an error banner first, as it does on the list and in a
// message); a decision in flight takes no second decision; the bound
// decision keys run their actions; n and Space skip, p goes back; the
// arrows scroll the message, as they do in the message view.
func (m *tuiModel) kTriage(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	if s == "esc" && m.showError {
		m.showError = false
		m.err = nil
		return m, nil
	}
	switch {
	case s == "esc" || k.Type == tea.KeyEsc || s == "q":
		m.leaveTriage()
		return m, nil
	case m.triagePendingID != "":
		return m, nil
	case triageDecisions[m.keyAction(groupList, k)]:
		return m.runKeyAction(groupList, k)
	case s == "n" || s == " " || s == "space" || k.Type == tea.KeySpace:
		return m, m.triageMove(1)
	case s == "p":
		return m, m.triageMove(-1)
	case m.scrollTriage(k):
		return m, nil
	case s == "h" || s == "?":
		return m.toggleHelp()
	}
	return m, nil
}

// scrollTriage scrolls the message for a scrolling key and reports whether
// it was one. The bound scroll actions are message-group actions; triage
// takes the fixed navigation keys the message view takes them by.
func (m *tuiModel) scrollTriage(k tea.KeyMsg) bool {
	s := k.String()
	switch {
	case k.Type == tea.KeyUp:
		m.vp.ScrollUp(1)
	case k.Type == tea.KeyDown:
		m.vp.ScrollDown(1)
	case s == "pgup" || s == "pageup":
		m.vp.ScrollUp(m.vp.Height)
	case s == "pgdown" || s == "pagedown" || s == "pgdn":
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

// triageFooterParts are the footer's hints, each with the key it is bound
// to now: the decisions and undo by their list binding (so a remap shows
// and acts), then triage's own skip, back and leave.
func (m *tuiModel) triageFooterParts() []string {
	var parts []string
	for _, item := range []struct{ action, label string }{
		{"archive", "archive"},
		{"delete", "delete"},
		{"snooze", "snooze"},
		{"spam", "spam"},
		{"reply", "reply"},
		{"flag", "flag"},
		{"undo", "undo"},
	} {
		if k := m.keyHint(groupList, item.action); k != "" {
			parts = append(parts, fmt.Sprintf("[%s] %s", k, item.label))
		}
	}
	parts = append(parts, "[n/Space] skip", "[p] back")
	if m.showError {
		// Esc dismisses the error bar and stays; saying "[q/Esc]
		// leave" here sent people out of triage by accident.
		return append(parts, "[q] leave", "[Esc] dismiss")
	}
	return append(parts, "[q/Esc] leave")
}

// triageHeaderLine is "Triage: <folder> -- 12 of 87", cut to the screen
// width in cells: the folder gives way, never the count. At the end of
// triage it is the end line instead, naming the way back and out.
func (m *tuiModel) triageHeaderLine(width int) string {
	if m.triageAtEnd {
		return terminal.Truncate("End of triage -- p back, q leave", max(1, width))
	}
	folder := m.triageFolder
	if folder == "" {
		folder = m.currentF
	}
	pos, total := 0, len(m.emails)
	if total > 0 {
		pos = max(0, min(m.eIdx, total-1)) + 1
	}
	line := fmt.Sprintf("Triage: %s -- %d of %d", email.StripEscapeSequences(folderDisplayName(folder)), pos, total)
	return terminal.Truncate(line, max(1, width))
}

// renderTriageView draws the top bar (which carries the prompts triage's
// actions open, the snooze prompt among them), the triage header, the
// message through the detail viewport, and the footer. The viewport's
// height is what is left after those lines, so the screen fits its height
// instead of being clipped from the top.
func (m *tuiModel) renderTriageView(topBar string) string {
	width := m.width
	if width < 1 {
		width = 80
	}
	footer := fitHints(width, "  ", m.triageFooterParts())
	footerLines := 0
	if footer != "" {
		footerLines = strings.Count(footer, "\n") + 1
	}
	extra := m.bannerLines() + 2 // top bar and header
	if m.undoSpamBanner != "" && time.Since(m.lastSpammedTime) < 3*time.Second {
		extra++
	}
	if m.noticeVisible() {
		extra++
	}
	vh := m.height - extra - footerLines
	if m.height < 1 {
		vh = 15
	}
	m.refreshDetailViewport(max(20, width-2), max(1, vh))

	parts := []string{topBar, m.triageHeaderLine(width), m.vp.View()}
	if m.undoSpamBanner != "" && time.Since(m.lastSpammedTime) < 3*time.Second {
		parts = append(parts, renderUndoSpamBanner(m))
	}
	if m.noticeVisible() {
		parts = append(parts, renderNotice(m))
	}
	if footer != "" {
		parts = append(parts, lipgloss.NewStyle().Foreground(lipgloss.Color("#888888")).Render(footer))
	}
	return m.withBanners(strings.Join(parts, "\n"))
}
