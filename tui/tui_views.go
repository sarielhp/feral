package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func (m *tuiModel) topBarAccountName() string {
	if m.Config() != nil {
		for _, a := range m.Config().Accounts {
			if m.Config().IsSelected(a) {
				return a.GetDisplayName()
			}
		}
	} else if m.cfg != nil {
		for _, a := range m.cfg.Accounts {
			if m.cfg.IsSelected(a) {
				return a.GetDisplayName()
			}
		}
	}
	return "default"
}

// shortReadOnlyTag is a read-only tag shortened for a narrow title:
// "[READ-ONLY]" and "[RO-FOLDER]" both become "[RO]", which is short
// enough to stay where the full tag had to give up its cells.
func shortReadOnlyTag(ro string) string {
	if ro == "" {
		return ""
	}
	return " [RO]"
}

// filterShownStr is "X of Y shown" while a list filter is active, so
// the header does not leave the folder's unread count over the handful
// of rows a filter kept.
func (m *tuiModel) filterShownStr() string {
	if m.searchQuery == "" && !m.fuzzySearch {
		return ""
	}
	total := m.rowsBeforeFilter
	if total == 0 {
		total = len(m.rawEmails)
	}
	if total < len(m.emails) {
		total = len(m.emails)
	}
	return fmt.Sprintf("%d of %d shown", len(m.emails), total)
}

// noThreadTitlePrefix is the conversation fallback's title prefix
// (related.mailboxName): the view's whole subject, kept readable at
// narrow widths by dropping the account prefix before it.
const noThreadTitlePrefix = "No thread -- recent mail from "

// topBarLead is the top bar's opening segment: " · account [RO] - ",
// or nothing when the account prefix was dropped for a long title
// (leadW 0), so its separators do not spend the cells it freed.
func topBarLead(accText, ro string, leadW int) render.ColoredString {
	if leadW == 0 {
		return render.ColoredString{}
	}
	info := render.Plain(" · ").WithFg(render.ColorFg).WithBg(render.ColorTopBg)
	info = joinCol(info, render.Plain(accText).WithFg(render.ColorFg).WithBg(render.ColorTopBg)).WithBgAll(render.ColorTopBg)
	if ro != "" {
		info = joinCol(info, render.Plain(ro).WithFg(render.ColorHighlightFg).WithBg(render.ColorTopBg)).WithBgAll(render.ColorTopBg)
	}
	return joinCol(info, render.Plain(" - ").WithFg(render.ColorFg).WithBg(render.ColorTopBg)).WithBgAll(render.ColorTopBg)
}

func (m *tuiModel) buildTopBarInfo(account, folder, unreadStr string, unread int) render.ColoredString {
	return m.buildTopBarInfoFitted(account, folder, unreadStr, unread, 1<<30)
}

// buildTopBarInfoFitted is buildTopBarInfo cut to avail cells. The folder
// gives up its cells first, with an ellipsis: the unread count (and the
// tagged count, then the read-only tag) stay ahead of the folder's tail
// instead of being cut off the end of the whole string, which lost
// "30 unread" entirely at 60 columns and ran the folder into the help hint.
// The read-only tag is never dropped: when the folder alone cannot make
// room it shortens to "[RO]", and only then do the account name and the
// folder shrink to a cell each -- cutting the whole string to avail
// (below) takes the unread tail first, and the tag sits ahead of it, so
// "[RO]" stays visible at every width. Dropping the tag outright, as
// this did, lost "[READ-ONLY]" entirely at 60 columns. The one
// exception is the conversation fallback title ("No thread -- recent
// mail from …"): it is the whole subject of the view, so when it alone
// overflows, the tagged count, the read-only tag and the account prefix
// (with their separators) are dropped first and only then is the
// address shortened -- otherwise the title collapsed to "No thread -…"
// at 80 columns and to a bare ellipsis at 60.
func (m *tuiModel) buildTopBarInfoFitted(account, folder, unreadStr string, unread, avail int) render.ColoredString {
	ro := ""
	if m.isAccountReadOnly() {
		ro = " [READ-ONLY]"
	} else if m.isCurrentFolderReadOnly() {
		ro = " [RO-FOLDER]"
	}
	tagged := ""
	if m.countTagged() > 0 {
		tagged = fmt.Sprintf(" | %d tagged", m.countTagged())
	}
	unreadPart := " | " + unreadStr
	shownStr := m.filterShownStr()
	if shownStr != "" {
		unreadPart = " | " + shownStr + unreadPart
	}
	accText, folderText := account, folder
	leadW := 3 + 3 // the " · " before the account and the " - " after it
	fits := func() bool {
		room := avail - (leadW + terminal.Cells(accText) + terminal.Cells(ro) +
			terminal.Cells(unreadPart) + terminal.Cells(tagged))
		if room < 1 {
			return false
		}
		folderText = terminal.Truncate(folder, room)
		return true
	}
	total := leadW + terminal.Cells(accText) + terminal.Cells(ro) +
		terminal.Cells(folder) + terminal.Cells(unreadPart) + terminal.Cells(tagged)
	if total > avail && strings.HasPrefix(folder, noThreadTitlePrefix) {
		tagged, ro, accText, leadW = "", "", "", 0
	}
	if total > avail && !fits() {
		tagged = ""
		if !fits() {
			ro = shortReadOnlyTag(ro)
			if !fits() {
				folderText = terminal.Truncate(folder, 1)
				room := avail - (leadW + terminal.Cells(accText) + terminal.Cells(ro) +
					terminal.Cells(unreadPart) + terminal.Cells(folderText))
				accText = terminal.Truncate(accText, max(0, room))
			}
		}
	}
	info := topBarLead(accText, ro, leadW)
	info = joinCol(info, render.Plain(folderText).WithFg(render.ColorFg).WithBg(render.ColorTopBg)).WithBgAll(render.ColorTopBg)
	if shownStr != "" {
		info = joinCol(info, render.Plain(" | ").WithFg(render.ColorFg).WithBg(render.ColorTopBg)).WithBgAll(render.ColorTopBg)
		info = joinCol(info, render.Plain(shownStr).WithFg(render.ColorHighlightFg).WithBg(render.ColorTopBg)).WithBgAll(render.ColorTopBg)
	}
	info = joinCol(info, render.Plain(" | ").WithFg(render.ColorFg).WithBg(render.ColorTopBg)).WithBgAll(render.ColorTopBg)
	unreadFg := render.ColorFg
	if unread > 0 {
		unreadFg = render.ColorHighlightFg
	}
	info = joinCol(info, render.Plain(unreadStr).WithFg(unreadFg).WithBg(render.ColorTopBg)).WithBgAll(render.ColorTopBg)
	if tagged != "" {
		info = joinCol(info, render.Plain(tagged).WithFg(render.ColorHighlightFg).WithBg(render.ColorTopBg)).WithBgAll(render.ColorTopBg)
	}
	if info.Width() > avail {
		info = info.TruncateTo(max(0, avail))
	}
	if n := m.screenerCount(); n > 0 {
		info = joinCol(info, render.Plain(fmt.Sprintf(" | Screener: %d", n)).WithFg(render.ColorHighlightFg).WithBg(render.ColorTopBg)).WithBgAll(render.ColorTopBg)
	}
	return info
}

func (m *tuiModel) renderTopBarPrompt(leftStr, rightStr string, leftW, rightW int, topBgStyle lipgloss.Style) string {
	boxText, boxStyle, ok := m.topBarPromptBox()
	if !ok {
		return ""
	}
	return m.renderPromptBox(topBarFrame{leftStr, rightStr, leftW, rightW, topBgStyle}, boxText, boxStyle)
}

// topBarFrame is the fixed context a top-bar prompt box is drawn into: the
// rendered left and right segments, their widths, and the style that fills the
// gap between them.
type topBarFrame struct {
	leftStr    string
	rightStr   string
	leftW      int
	rightW     int
	topBgStyle lipgloss.Style
}

// topBarPromptBox returns the text and style of whichever top-bar prompt is
// open, or ok=false when none is. The tagged-set menu and the ;a move
// prompt are not here: they are drawn on the bottom line (tui_bottom_line.go),
// where the whole line is theirs.
func (m *tuiModel) topBarPromptBox() (string, lipgloss.Style, bool) {
	switch {
	case m.inSearch || m.searchQuery != "":
		prefix := "/"
		if m.fuzzySearch && m.fuzzyGlobal {
			prefix = "~"
		} else if m.fuzzySearch {
			prefix = "!"
		}
		cursor := ""
		if m.inSearch {
			cursor = "█"
		}
		return " " + prefix + m.searchQuery + cursor + " ",
			lipgloss.NewStyle().Foreground(lipgloss.Color("#cc1111")).Background(lipgloss.Color("#d8d8d8")).Bold(true), true
	case m.inPipePrompt:
		return " | " + m.pipeCommand + "█ ",
			lipgloss.NewStyle().Foreground(lipgloss.Color("#11cc11")).Background(lipgloss.Color("#222222")).Bold(true), true
	case m.inTagPatternPrompt:
		return " Tag Pattern: " + m.tagPatternQuery + "█ ",
			lipgloss.NewStyle().Foreground(lipgloss.Color("#ffd700")).Background(lipgloss.Color("#222222")).Bold(true), true
	case m.inSaveNamePrompt:
		label := "Save as saved search: "
		if m.saveNameKind == saveNameMbox {
			label = "Export to mbox: "
		}
		return " " + label + m.saveNameQuery + "█ ",
			lipgloss.NewStyle().Foreground(lipgloss.Color("#ffd700")).Background(lipgloss.Color("#331133")).Bold(true), true
	case m.inSnoozePrompt:
		return " Snooze until (+2h, tomorrow 8am, 2026-12-01 09:00): " + m.snoozeQuery + "█ ",
			lipgloss.NewStyle().Foreground(lipgloss.Color("#ffd700")).Background(lipgloss.Color("#331133")).Bold(true), true
	case m.inFollowupPrompt:
		return " Remind me if no reply by? (e.g. +3d, monday 9am): " + m.followupQuery + "█ ",
			lipgloss.NewStyle().Foreground(lipgloss.Color("#ffd700")).Background(lipgloss.Color("#331133")).Bold(true), true
	case m.inReplyDraftPrompt:
		return " Draft a reply. Instruction (one line): " + m.replyDraftQuery + "█ ",
			lipgloss.NewStyle().Foreground(lipgloss.Color("#ffd700")).Background(lipgloss.Color("#331133")).Bold(true), true
	case m.inRemoteSearch:
		return " Remote: " + m.remoteSearchQuery + "█ ",
			lipgloss.NewStyle().Foreground(lipgloss.Color("#00ffff")).Background(lipgloss.Color("#112233")).Bold(true), true
	default:
		return "", lipgloss.Style{}, false
	}
}

// renderPromptBox centres a prompt box between the top bar's left and right
// segments, truncating the text to the space the frame leaves.
func (m *tuiModel) renderPromptBox(f topBarFrame, boxText string, style lipgloss.Style) string {
	boxText = truncateBoxText(boxText, max(6, m.width-f.leftW-f.rightW-4))
	boxW := terminal.Cells(boxText)

	remaining := max(0, m.width-f.leftW-f.rightW-boxW)
	leftPad := 1
	if remaining >= 2 {
		leftPad = 2
	}
	rightPad := max(0, remaining-leftPad)

	var sb strings.Builder
	sb.WriteString(f.leftStr)
	sb.WriteString(f.topBgStyle.Render(strings.Repeat(" ", leftPad)))
	sb.WriteString(style.Render(boxText))
	sb.WriteString(f.topBgStyle.Render(strings.Repeat(" ", rightPad)))
	sb.WriteString(f.rightStr)
	return sb.String()
}

// truncateBoxText shortens text to maxW cells, ending it with an ellipsis and
// a space when it had to cut.
func truncateBoxText(text string, maxW int) string {
	if terminal.Cells(text) <= maxW {
		return text
	}
	return terminal.Truncate(text, max(1, maxW-1)) + " "
}

func renderTopBar(m *tuiModel) string {
	t := m.theme.Theme()
	account := m.topBarAccountName()
	folder := folderDisplayName(m.currentF)
	if folder == "" && len(m.folders) > 0 {
		folder = folderDisplayName(m.folders[0].FullName)
	}
	unread := 0
	for _, e := range m.rawEmails {
		if !e.IsRead {
			unread++
		}
	}
	unreadStr := fmt.Sprintf("%d unread", unread)
	menuStr, menuW := renderTopBarMenus(m, t)

	helpHint := "h/?: help"
	if isSearchView(m.currentF) && m.remoteSearchMore {
		helpHint = m.keyHint(groupList, actLoadMore) + ": more  " + helpHint
	}
	if m.mouseOff {
		helpHint = mouseOffHint + "  " + helpHint
	}
	right := render.Plain(helpHint).WithFg(render.ColorHighlightFg).WithBg(render.ColorTopBg)
	rightW := right.Width()

	// A top bar wider than the screen would wrap. Fit the info into what
	// the menus, the hint and at least one space before the hint leave:
	// the folder is cut with an ellipsis, the unread count stays.
	avail := 0
	if m.width > 0 {
		avail = max(0, m.width-menuW-rightW-1)
	} else {
		right = right.TruncateTo(0)
		rightW = right.Width()
	}
	info := m.buildTopBarInfoFitted(account, folder, unreadStr, unread, avail)

	leftW := menuW + info.Width()
	topBgStyle := lipgloss.NewStyle().Background(lipgloss.Color(t.Get(render.ColorTopBg)))
	leftStr := menuStr + info.Render(t)
	rightStr := right.Render(t)

	if prompt := m.renderTopBarPrompt(leftStr, rightStr, leftW, rightW, topBgStyle); prompt != "" {
		return prompt
	}

	spacesNeeded := max(0, m.width-leftW-rightW)
	return leftStr + topBgStyle.Render(strings.Repeat(" ", spacesNeeded)) + rightStr
}

func joinCol(cols ...render.ColoredString) render.ColoredString {
	var all []render.Segment
	for _, c := range cols {
		all = append(all, c.Segments...)
	}
	return render.ColoredString{Segments: all}
}

// emailRows renders the index rows for emails[start:end] at the given
// width, in the current list view resolved once for the whole listing.
// It is the shared body of the full index and the split-view index pane.
func (m *tuiModel) emailRows(start, end, width int) []string {
	view := m.listView()
	t := m.theme.Theme()
	rows := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		idxVal := m.emails[i].ThreadIndex
		if idxVal == 0 {
			idxVal = i + 1
		}
		ghosted := m.isPending(m.emails[i].ID)
		row := view.Row(m.emails[i], width, idxVal, render.RowStyle{
			Highlight: i == m.eIdx, Ghosted: ghosted, Tagged: m.isTagged(m.emails[i].ID),
		})
		rows = append(rows, indexZone(i, row.Render(t)))
	}
	return rows
}

func renderIndex(m *tuiModel) string {
	width := m.width
	t := m.theme.Theme()

	numLines := m.height - 1 - m.bannerLines()
	if numLines <= 0 {
		numLines = 1
	}

	if len(m.emails) == 0 {
		if isFlaggedView(m.currentF) {
			return flaggedEmptyView(width, numLines)
		}
		if m.searchQuery != "" {
			// A filter that kept nothing says so plainly, above where
			// the rows were: the empty-mailbox art is for a folder
			// that is actually empty.
			line := fmt.Sprintf("No matches for %q — Esc clears", m.searchQuery)
			if width > 0 {
				line = terminal.Truncate(line, width)
			}
			lines := []string{line}
			for len(lines) < numLines {
				lines = append(lines, "")
			}
			return strings.Join(lines, "\n")
		}
		return renderRainbowBannerEmptyState(width, numLines, t)
	}

	var lines []string
	if m.mode == modeDetail {
		start := max(0, m.eIdx-2)
		end := start + 5
		if end > len(m.emails) {
			end = len(m.emails)
		}
		return strings.Join(m.emailRows(start, end, width), "\n")
	}

	start := max(0, m.indexStart)
	end := start + numLines
	if end > len(m.emails) {
		end = len(m.emails)
	}
	lines = m.emailRows(start, end, width)
	for len(lines) < numLines {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

// The help overlay lives in tui_help.go (its tree of sections) and
// tui_help_data.go (the sections themselves). renderHelpFrame draws a help
// panel with the theme's border.

// renderHelpFrame draws a rendered help panel with the theme's border.
func renderHelpFrame(content, borderColor string, helpBg lipgloss.Color) string {
	return lipgloss.NewStyle().
		Background(helpBg).
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color(borderColor)).
		Padding(0, 2).
		Render(content)
}

// renderDimmedOverlay composites content (a dialog) over base (the screen
// underneath, already rendered). The base is darkened with dimLine so the
// terminal stays visible behind the dialog, and the dialog is centred on top of
// it. An empty base falls back to solid filler, which is what a caller with no
// underlying screen relies on.
func renderDimmedOverlay(width, height int, base, content string) string {
	contentLines := strings.Split(content, "\n")
	contentHeight := len(contentLines)
	if contentHeight > height {
		return content
	}

	baseLines := dimmedBaseLines(width, height, base)
	topPad := (height - contentHeight) / 2

	boxWidth := 0
	for _, l := range contentLines {
		boxWidth = max(boxWidth, lipgloss.Width(l))
	}
	left := max(0, (width-boxWidth)/2)
	for i, l := range contentLines {
		baseLines[topPad+i] = spliceDialogRow(baseLines[topPad+i], l, left, boxWidth)
	}
	return strings.Join(baseLines, "\n")
}

// spliceDialogRow places one dialog line over a dimmed base row at column
// left, keeping the base visible on both sides. A dialog line narrower than the
// widest one is padded so the right-hand base resumes at a fixed column.
func spliceDialogRow(base, line string, left, boxWidth int) string {
	line += strings.Repeat(" ", max(0, boxWidth-lipgloss.Width(line)))
	prefix := ansi.Truncate(base, left, "")
	prefix += strings.Repeat(" ", max(0, left-ansi.StringWidth(prefix)))
	return prefix + "\x1b[0m" + line + "\x1b[0m" + ansi.TruncateLeft(base, left+boxWidth, "")
}

// dimmedBaseLines returns exactly height lines of the dimmed background. Each
// source line is darkened; missing lines become a dark filler so the composite
// always fills the terminal.
func dimmedBaseLines(width, height int, base string) []string {
	if height <= 0 {
		return nil
	}
	if width < 0 {
		width = 0
	}
	filler := fmt.Sprintf("\x1b[48;2;26;26;26m%s\x1b[0m", strings.Repeat(" ", width))
	lines := make([]string, height)
	for i := range lines {
		lines[i] = filler
	}
	if base == "" {
		return lines
	}
	src := strings.Split(base, "\n")
	for i := 0; i < height && i < len(src); i++ {
		lines[i] = dimLine(src[i])
	}
	return lines
}

func renderErrorBanner(m *tuiModel) string {
	if m.err == nil {
		return ""
	}
	if text, ok := readOnlyWouldTextOf(m.err); ok {
		// A simulated action reached the error banner (a handler that
		// could not turn it into a notice): it is not an error, and
		// retrying it in read-only would only refuse again.
		if m.width > 0 {
			text = terminal.Truncate(text, m.width)
		}
		return lipgloss.NewStyle().
			Width(m.width).
			Foreground(lipgloss.Color("#ffffff")).
			Background(lipgloss.Color("#2e7d32")).
			Bold(true).
			Render(text)
	}
	errStr := fmt.Sprintf("⚠️ Error: %v | Press %s to retry, Esc to dismiss", m.err, m.keyHint(groupList, "refresh"))
	if isAuthError(m.err) {
		// The error itself says to run `account login` from a terminal, which
		// is right for the CLI; here 'L' does exactly that in place, showing
		// the sign-in link and code. Say so, or nobody finds the key.
		errStr = fmt.Sprintf("🔑 %s needs to sign in again | Press L to sign in now (shows the link and code), Esc to dismiss",
			m.currentAccountLabel())
	}
	return lipgloss.NewStyle().
		Width(m.width).
		Foreground(lipgloss.Color("#ffffff")).
		Background(lipgloss.Color("#d32f2f")).
		Bold(true).
		Render(errStr)
}

func renderUndoSpamBanner(m *tuiModel) string {
	bannerText := " ↩ " + m.undoSpamBanner + " "
	if m.width > 0 {
		bannerText = terminal.Truncate(bannerText, m.width)
	}
	return lipgloss.NewStyle().
		Width(m.width).
		MaxWidth(m.width).
		MaxHeight(1).
		Background(lipgloss.Color("#d84315")).
		Foreground(lipgloss.Color("#ffffff")).
		Bold(true).
		Render(bannerText)
}

func renderDiag(m *tuiModel) string {
	logs := app.GetDiagLogs()
	content := strings.Join(logs, "\n")

	m.diagVp.Width = max(20, m.width)
	m.diagVp.Height = max(5, m.height-1)
	if content != m.diagLastContent {
		m.diagVp.SetContent(content)
		m.diagVp.GotoBottom()
		m.diagLastContent = content
	}

	// No frame, as for the folder tree: the panel is the screen.
	panel := lipgloss.NewStyle().
		Width(m.width).
		Height(m.diagVp.Height).
		Render(m.diagVp.View())

	bar := lipgloss.NewStyle().
		Width(m.width).
		Foreground(lipgloss.Color(m.theme.Theme().Get(render.ColorHighlightFg))).
		Render(" Diagnostics Panel | Ctrl+D: Close | j/k: Scroll | End: Bottom")

	return lipgloss.JoinVertical(lipgloss.Bottom, panel, bar)
}

func renderAttachmentDrawer(m *tuiModel) string {
	if len(m.attachments) == 0 {
		return ""
	}
	width := m.width
	var lines []string
	t := m.theme.Theme()

	for i, att := range m.attachments {
		kb := len(att.Data) / 1024
		kbStr := fmt.Sprintf("%d KB", kb)
		if kb > 1024 {
			kbStr = fmt.Sprintf("%.1f MB", float64(kb)/1024.0)
		}

		prefix := "  "
		style := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorFg)))
		if i == m.attCursor {
			prefix = "> "
			style = style.Bold(true).Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg)))
		}
		attIcon := getAttachmentIcon(att)
		lines = append(lines, prefix+attIcon+style.Render(fmt.Sprintf("%d. %s (%s)", i+1, att.Filename, kbStr)))
	}

	content := strings.Join(lines, "\n")
	// A rule above separates the drawer from the message, and one line
	// separates the list from the preview. The boxes it had ran along the
	// terminal's edges, where a border separates nothing.
	rule := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorBorder))).Render(strings.Repeat("─", max(1, width)))
	var drawerPanel string
	if width >= 70 {
		listW := min(36, max(26, width/3))
		leftBox := lipgloss.NewStyle().Width(listW).Render(content)
		rightBox := renderSelectedAttachmentPreview(m, width-listW-1)
		drawerPanel = rule + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, leftBox, rightBox)
	} else {
		drawerPanel = rule + "\n" + lipgloss.NewStyle().Width(width).Render(content)
	}

	statusText := " F1: help  |  Enter/v: preview  |  o: open  |  s: quick save"
	if m.saveStatus != "" {
		if time.Since(m.saveStatusTime) < 4*time.Second {
			statusText = " Status: " + m.saveStatus
		}
	}

	// One row, cut rather than wrapped: wrapping pushed the drawer a row down.
	statusBar := lipgloss.NewStyle().
		Width(width).
		MaxWidth(width).
		MaxHeight(1).
		Foreground(lipgloss.Color(t.Get(render.ColorDate))).
		Render(statusText)

	return lipgloss.JoinVertical(lipgloss.Bottom, drawerPanel, statusBar)
}
