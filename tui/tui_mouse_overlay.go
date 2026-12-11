package tui

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
)

// Clicks on the overlays: the dialogs, menus and pickers drawn over the
// index, the reader or the review screen. They follow the rest of the TUI:
//
//   - a row of a list selects on a click and acts on a click on the selected
//     row, as Enter does -- except where Enter commits something a stray
//     click must not (adding a calendar event), and in the contact picker,
//     where a second click marks the contact so several can be picked;
//   - a key hint ("[s] Save", "Esc: close") is that key.
//
// View records which overlay it drew (frameKind), and a click is read against
// that: an overlay drawn over the index leaves the index's rows marked
// underneath, and they must not take the click.

// Overlay kinds, as dispatchModalOverlay records them in frameKind.
const (
	frameBase      = "base"
	frameCompose   = "compose"
	frameHelp      = "help"
	frameAliases   = "aliases"
	frameDeadlines = "deadlines"
	frameFiles     = "files"
	frameAttList   = "attlist"
	frameICS       = "ics"
	frameAttModal  = "attmodal"
	frameAttHelp   = "atthelp"
	frameSummary   = "summary"
	frameDiag      = "diag"
	frameAccount   = "account"
	frameContacts  = "contacts"
	frameVirtual   = "virtual"
	frameRecent    = "recent"
	frameTree      = "tree"
	frameBlock     = "block"
	frameConfirm   = "confirm"
	frameUnsub     = "unsub"
	frameSpam      = "spam"
	frameLoading   = "loading"
	// The sort menu, the quit dialog and the save help have nothing to click
	// but they must still be recorded: unrecorded, a click was read against
	// the frame before -- usually the list -- and opened a message hidden
	// behind the dialog.
	frameSort     = "sort"
	frameQuit     = "quit"
	frameSaveHelp = "savehelp"
	frameRuleBox  = "ruleform"
	// Triage draws the base screen's message, but a click there must not
	// reach the list rows underneath it: only a link in the message acts.
	frameTriage = "triage"
	// The attachment finder (A): its rows are click targets, and while it
	// is drawn a click must never reach the list rows beneath it.
	frameAttFinder = "attfinder"
	// The screener view (;n): its sender rows are click targets, and while
	// it is drawn a click must never reach the list rows beneath it.
	frameScreener = "screener"
	// The list-view editor (Ctrl+V): nothing in it is a click target, but
	// the frame must be recorded so a click never reaches the list rows
	// dimmed underneath it.
	frameViewEditor = "vieweditor"
)

// rowZone marks line part (0, 1, ...) of row i of the list in overlay kind. A
// row drawn on several lines marks each of them.
func rowZone(kind string, i, part int, rendered string) string {
	return zone.Mark(rowZoneID(kind, i, part), rendered)
}

func rowZoneID(kind string, i, part int) string {
	return "row:" + kind + ":" + strconv.Itoa(i) + ":" + strconv.Itoa(part)
}

// hintKeyZone marks a key hint as the key k.
func hintKeyZone(k, rendered string) string { return zone.Mark("hint:"+k, rendered) }

// hintKeys are every key a hint stands for, in the order they are looked up.
var hintKeys = []string{
	"enter", "esc", "space", "tab", "f4", "f5", "f6",
	"a", "b", "B", "c", "d", "f", "i", "l", "n", "o", "q", "s", "S", "t", "u", "x", "y", "z", "/",
}

// clickOverlay acts on a click on the overlay of kind: a row, or a key hint.
func (m *tuiModel) clickOverlay(kind string, msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	for i := range m.overlayRowCount(kind) {
		for part := range 2 {
			if zone.Get(rowZoneID(kind, i, part)).InBounds(msg) {
				return m.clickOverlayRow(kind, i)
			}
		}
	}
	for _, k := range hintKeys {
		if zone.Get("hint:" + k).InBounds(msg) {
			return m.handleKey(keyMsg(k))
		}
	}
	return m, nil
}

// overlayRowCount is how many rows the list in overlay kind has.
func (m *tuiModel) overlayRowCount(kind string) int {
	switch kind {
	case frameDeadlines:
		return len(m.deadlinesList)
	case frameAttList:
		return len(m.attachments)
	case frameAttFinder:
		if m.attFinder != nil {
			return len(m.attFinder.visible())
		}
	case frameScreener:
		if m.screener != nil {
			return len(m.screener.groups)
		}
	case frameICS:
		return len(m.icsEvents)
	case frameAccount:
		return len(m.accountRows())
	case frameVirtual:
		return len(m.virtualMailboxes)
	case frameRecent:
		return len(m.recentFolders)
	case frameSpam:
		return len(m.spamMenuItems())
	case frameContacts:
		if m.contactPick != nil {
			return len(m.contactPick.Results)
		}
	case frameHelp:
		if m.showHelp && m.helpSection < 0 && !m.helpFind.active() {
			return len(helpScreens)
		}
	case frameAliases:
		return m.aliasBrowserRowCount()
	case frameBase:
		if m.menuOpen {
			return len(m.activeMenuEntries())
		}
	}
	return 0
}

// clickOverlayRow selects row i of the list in overlay kind, or acts on it
// when it is already selected.
func (m *tuiModel) clickOverlayRow(kind string, i int) (tea.Model, tea.Cmd) {
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	switch kind {
	case frameDeadlines:
		return m.selectOrPress(&m.deadlinesCursor, i, enter)
	case frameAttList:
		if m.attachmentViewerOpen {
			return m, nil
		}
		return m.selectOrPress(&m.attachmentListCursor, i, enter)
	case frameAttFinder:
		if m.attFinder == nil {
			return m, nil
		}
		return m.selectOrPress(&m.attFinder.cursor, i, enter)
	case frameScreener:
		if m.screener == nil {
			return m, nil
		}
		return m.selectOrPress(&m.screener.cursor, i, enter)
	case frameICS:
		// Enter adds the event to the calendar; a click only shows it.
		if i != m.icsEventIdx {
			m.updateICSEventSelection(i)
		}
		return m, nil
	case frameAccount:
		return m.selectOrPress(&m.accountCursor, i, enter)
	case frameVirtual:
		return m.selectOrPress(&m.virtualCursor, i, enter)
	case frameRecent:
		return m.selectOrPress(&m.recentCursor, i, enter)
	case frameSpam:
		return m.selectOrPress(&m.spamMenuCursor, i, enter)
	case frameContacts:
		// Space marks and moves on, so that a second click on each of
		// several contacts picks them all; Enter (its hint) adds them.
		return m.selectOrPress(&m.contactPick.Cursor, i, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	case frameHelp:
		// A section menu row selects; a second click on the selected row
		// opens it, as Enter does.
		return m.selectOrPress(&m.helpCursor, i, enter)
	case frameAliases:
		return m.clickAliasRow(i)
	case frameBase:
		return m.selectOrPress(&m.menuCursor, i, enter)
	}
	return m, nil
}

// selectOrPress moves *cursor to i, or presses k when it is already there.
func (m *tuiModel) selectOrPress(cursor *int, i int, k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if *cursor == i {
		return m.handleKey(k)
	}
	*cursor = i
	return m, nil
}

// hint is a key hint's label and the key it stands for.
type hint struct{ label, key string }

// markHints marks, in an overlay's finished hint line s, the first
// occurrence of each label as its key. Working on the finished line leaves
// each overlay's own layout -- widths, truncation, styling -- as it was; a
// label that was cut off is simply not found.
func markHints(s string, hints ...hint) string {
	for _, h := range hints {
		if i := strings.Index(s, h.label); i >= 0 {
			s = s[:i] + hintKeyZone(h.key, h.label) + s[i+len(h.label):]
		}
	}
	return s
}

// fitHints lays hint parts out in rows no wider than width, joined by sep,
// never splitting a hint. A hint line wider than its screen was cut off or
// wrapped through a hint -- at 80 columns the attachment list lost
// everything after "[S] Quick save" -- and a hint not drawn whole cannot
// be read or clicked.
func fitHints(width int, sep string, parts []string) string {
	var rows []string
	row := ""
	for _, p := range parts {
		switch {
		case row == "":
			row = " " + p
		case lipgloss.Width(row+sep+p) <= width:
			row += sep + p
		default:
			rows = append(rows, row)
			row = " " + p
		}
	}
	if row != "" {
		rows = append(rows, row)
	}
	return strings.Join(rows, "\n")
}
