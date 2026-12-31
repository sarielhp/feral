package tui

import (
	"fmt"
	"strings"

	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"

	"github.com/charmbracelet/lipgloss"
)

// folderKeyBar lays the tree's key bar out in rows no wider than the
// terminal, never splitting a hint.
func folderKeyBar(m *tuiModel) string {
	parts := []string{"F:Close", "/:Search", "Tab:Subtree", "Enter:Select", "j/k:Nav", "q:Close"}
	if m.inFolderSearch {
		parts = []string{"Type to narrow", "Esc:End search", "↑/↓:Nav", "Enter:Select"}
	}
	return fitHints(m.width, "  ", parts)
}

// folderKeyBarRows is how many rows folderKeyBar takes at this width.
func folderKeyBarRows(m *tuiModel) int {
	return strings.Count(folderKeyBar(m), "\n") + 1
}

// folderVisibleHeight is the rows the tree gets: everything between its top
// bar and its key bar, less however many rows the bar takes and the banners
// under it.
func folderVisibleHeight(m *tuiModel) int {
	return max(1, m.height-1-folderKeyBarRows(m)-m.bannerLines())
}

func renderFolderTree(m *tuiModel) string {
	if len(m.entries) == 0 {
		if m.folderSearch != "" {
			return fmt.Sprintf("(no folder matches %q)", m.folderSearch)
		}
		return "(no folders)"
	}
	vis := folderVisibleHeight(m)
	start := m.cursor - vis/2
	if start < 0 {
		start = 0
	}
	end := start + vis
	if end > len(m.entries) {
		end = len(m.entries)
		start = end - vis
		if start < 0 {
			start = 0
		}
	}
	var lines []string
	for i := start; i < end; i++ {
		lines = append(lines, treeZone(i, render.MakeLabelLine(m.entries[i], m.cursor == i, m.theme.Theme(), m.width)))
	}
	return strings.Join(lines, "\n")
}

func renderFolderOverlay(m *tuiModel, content string) string {
	// No frame: it ran along the terminal's edges, and at Width(m.width) its
	// right side fell past the last column. The top bar and the key bar mark
	// the edges instead.
	panel := lipgloss.NewStyle().
		Width(m.width).
		Height(folderVisibleHeight(m)).
		Render(content)
	bar := lipgloss.NewStyle().Width(m.width).MaxWidth(m.width).Render(folderKeyBar(m))
	return lipgloss.JoinVertical(lipgloss.Left, renderFolderTopBar(m), panel, bar)
}

// folderViewTitle names what the folder view is open for: browsing, or
// choosing where a message or the tagged set goes.
func (m *tuiModel) folderViewTitle() string {
	switch {
	case m.bulkMovingToFolder:
		return fmt.Sprintf(" [Move %d tagged to] ", m.countTagged())
	case m.savingMessageToFolder:
		return " [Copy to folder/label] "
	}
	return " [Folders] "
}

// folderSearchMatches counts the listed folders whose path holds the search;
// the rest of a filtered tree are their parents, kept for the hierarchy.
func (m *tuiModel) folderSearchMatches() int {
	q := strings.ToLower(m.folderSearch)
	n := 0
	for _, e := range m.entries {
		if e.Node != nil && strings.Contains(strings.ToLower(e.Node.FullName), q) {
			n++
		}
	}
	return n
}

// renderFolderTopBar is the folder view's counterpart of the message list's
// top bar, on a background of its own so the two views are not confused: what
// the view is for, the account and the folder on screen, and the live search
// in the middle while one is typed.
func renderFolderTopBar(m *tuiModel) string {
	t := m.theme.Theme()
	bg := render.ColorFolderTopBg
	text := func(s string, fg render.ColorID) render.ColoredString { return render.Plain(s).WithFg(fg).WithBg(bg) }

	title := text(m.folderViewTitle(), render.ColorHighlightFg)
	left := joinCol(title, text(m.topBarAccountName()+" - "+folderDisplayName(m.currentF), render.ColorFg))
	if m.inFolderSearch && m.folderSearch != "" {
		left = joinCol(left, text(fmt.Sprintf(" | %d match(es)", m.folderSearchMatches()), render.ColorHighlightFg))
	}
	parts := fitFolderHints(m.folderHintParts(), m.width, title.Width())
	right := text(folderHintText(parts), render.ColorHighlightFg)
	leftW, rightW := left.Width(), right.Width()
	if m.inFolderSearch && m.width > 0 {
		room := max(0, m.width-rightW)
		need := terminal.Cells(" /") + terminal.Cells(m.folderSearch+"█") + 1
		maxLeft := max(0, room-min(need, max(1, room-4))-4)
		if left.Width() > maxLeft {
			left = truncateColoredEllipsis(left, maxLeft)
			leftW = left.Width()
		}
	}
	if m.width > 0 {
		avail := m.width - rightW
		if rightW > 0 {
			avail-- // at least one space between the left side and the hints
		}
		if left.Width() > avail {
			left = truncateColoredEllipsis(left, max(0, avail))
		}
		leftW, rightW = left.Width(), right.Width()
	}
	leftStr, rightStr := left.Render(t), right.Render(t)
	bgStyle := lipgloss.NewStyle().Background(lipgloss.Color(t.Get(bg)))
	if m.inFolderSearch {
		box := lipgloss.NewStyle().Foreground(lipgloss.Color("#cc1111")).Background(lipgloss.Color("#d8d8d8")).Bold(true)
		prompt := topBarPrompt{label: " /", input: m.folderSearch + "█", style: box}
		return m.renderPromptBox(topBarFrame{leftStr, rightStr, leftW, rightW, bgStyle}, prompt)
	}
	return leftStr + bgStyle.Render(strings.Repeat(" ", max(0, m.width-leftW-rightW))) + rightStr
}

// folderHintParts are the top bar's right-hand hints in importance order,
// least important last so fitFolderHints drops whole hints from the end.
func (m *tuiModel) folderHintParts() []string {
	if m.inFolderSearch {
		return []string{"Esc: end search"}
	}
	return []string{"/: search", "F8: recent", "h/?: help"}
}

// folderHintText joins whole hint parts with the bar's spacing and trailing
// space; no parts is no text.
func folderHintText(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "  ") + " "
}

// fitFolderHints drops whole right-hand hints, least important first, when
// the bar cannot also show the title, a space and the remaining hints.
func fitFolderHints(parts []string, width, titleWidth int) []string {
	for len(parts) > 0 && width > 0 {
		if width-terminal.Cells(folderHintText(parts))-1 >= titleWidth {
			break
		}
		parts = parts[:len(parts)-1]
	}
	return parts
}

// truncateColoredEllipsis cuts cs to width cells, marking the cut with an
// ellipsis in the last kept segment's style.
func truncateColoredEllipsis(cs render.ColoredString, width int) render.ColoredString {
	if width <= 0 {
		return render.ColoredString{}
	}
	if cs.Width() <= width {
		return cs
	}
	budget := width - terminal.Cells(terminal.Ellipsis)
	var kept []render.Segment
	used := 0
	for _, seg := range cs.Segments {
		if used >= budget {
			break
		}
		text := seg.Text
		room := budget - used
		if terminal.Cells(text) > room {
			head, _ := terminal.Cut(text, room)
			if terminal.Cells(head) > room {
				head = ""
			}
			text = head
		}
		if text == "" {
			continue
		}
		seg.Text = text
		kept = append(kept, seg)
		used += terminal.Cells(text)
	}
	ellipsis := render.Segment{Text: terminal.Ellipsis}
	if len(kept) > 0 {
		last := kept[len(kept)-1]
		ellipsis.Fg, ellipsis.Bg, ellipsis.Strike = last.Fg, last.Bg, last.Strike
	} else if len(cs.Segments) > 0 {
		ellipsis.Fg, ellipsis.Bg = cs.Segments[0].Fg, cs.Segments[0].Bg
	}
	return render.ColoredString{Segments: append(kept, ellipsis)}
}

func renderDownloadingDialog(width, height int) string {
	return renderStatusDialog(width, height, " Downloading... ")
}

// The loads that change the server from the index views. Esc cannot recall
// them, so it must not hide them: the work would go on unseen.
const (
	loadUnspamming     = "Unspamming..."
	loadMovingSpam     = "Moving [SPAM] messages..."
	loadCopyingAccount = "Copying to another account..."
)

// loadIsMutation reports whether the loading indicator is for a server change
// that Esc must not dismiss.
func (m *tuiModel) loadIsMutation() bool {
	return m.showLoad == loadUnspamming || m.showLoad == loadMovingSpam || m.showLoad == loadMovingAccounts || m.showLoad == loadCopyingAccount
}

// endFetchLoad takes down a fetch's busy notice when its rows arrive. A
// change in flight keeps its own: a background mail check landing midway
// through a transfer would otherwise uncover the list it is changing. So does
// the wait for a message to reply to, which only its arrival or Esc ends.
func (m *tuiModel) endFetchLoad() {
	if !m.loadIsMutation() && m.showLoad != loadFetchingOriginal {
		m.showLoad = ""
	}
}

// dismissLoad handles Esc or q over the loading indicator. A read is simply
// hidden, which is the way out of a stalled fetch; a server change keeps its
// dialog and says it cannot be canceled. A conversation build and a
// thread summary are loads with a context behind them: Esc cancels the
// work itself, so hiding the notice cannot leave it running unseen to
// open a view later.
func (m *tuiModel) dismissLoad() {
	if m.loadIsMutation() {
		m.loadEscNoted = true
		return
	}
	if m.convCancel != nil {
		m.cancelConversation()
		m.showLoad = ""
		return
	}
	if m.attFinderBusy() {
		m.cancelAttFinderScan()
		return
	}
	if m.threadCancel != nil {
		m.cancelThreadSummary()
		m.showLoad = ""
		return
	}
	if m.showLoad == loadReadingMeeting {
		m.meetingWaitID = ""
	}
	m.forgetOriginal()
	m.showLoad = ""
}

func renderMutationDialog(width, height int, message string, escNoted bool) string {
	text := " " + message + " "
	if escNoted {
		text += "\n\nThis cannot be canceled; please wait."
	}
	return renderStatusDialog(width, height, text)
}

// renderStatusDialog centres a bordered one-line status message over the screen.
func renderStatusDialog(width, height int, message string) string {
	dialog := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("#4a9e6e")).
		Padding(1, 3).
		Bold(true).
		Foreground(lipgloss.Color("#ffdd44")).
		Background(lipgloss.Color("#2b2b2b")).
		Render(message)
	return lipgloss.NewStyle().
		Width(width).
		Height(height).
		Align(lipgloss.Center, lipgloss.Center).
		Render(dialog)
}
