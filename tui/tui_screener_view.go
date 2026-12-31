package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"
)

// renderScreener draws the screener view: a header naming the folder and
// how many messages wait in it, one row per sender (sender, count, newest
// subject), the status line, and the keys. Every column is fitted with
// terminal.Fit before styling, so no line exceeds the width at 60, 80 or
// 120 columns.
func (m *tuiModel) renderScreener() string {
	s := m.screener
	if s == nil {
		return ""
	}
	width := m.width
	if width < 1 {
		width = 80
	}
	theme := m.theme.Theme()
	bg := lipgloss.Color("#1a1a35")
	dim := lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color(theme.Get(render.ColorDate)))
	header := lipgloss.NewStyle().Background(lipgloss.Color("#2a2a55")).
		Foreground(lipgloss.Color("#ffd700")).Bold(true).Padding(0, 1).
		Render(terminal.Truncate(screenerHeaderText(s), max(1, width-2)))
	divider := lipgloss.NewStyle().Foreground(lipgloss.Color(theme.Get(render.ColorBorder))).
		Render(strings.Repeat("─", width))

	senderW, countW, subjectW := screenerCols(width)
	colHead := lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color(theme.Get(render.ColorDate))).Bold(true).
		Render(terminal.Truncate("  "+terminal.Fit("Sender", senderW)+" "+terminal.Fit("N", countW)+" "+
			terminal.Fit("Newest subject", subjectW), width))

	footer := screenerFooter(width)
	avail := screenerAvail(m, footer)
	lines := []string{header, divider, colHead}
	lines = append(lines, screenerRows(m, s, senderW, countW, subjectW, avail, dim)...)
	for len(lines) < avail+3 {
		lines = append(lines, "")
	}
	lines = append(lines, screenerStatusLine(m, width), divider, footer)
	return lipgloss.NewStyle().Background(bg).Width(width).Height(max(1, m.height-m.errorBannerRows())).Render(strings.Join(lines, "\n"))
}

func screenerHeaderText(s *screenerState) string {
	text := "Screener — " + email.SanitizeLine(s.folder)
	if n := s.total(); n > 0 {
		text += fmt.Sprintf(" · Screener: %d waiting · %d sender(s)", n, len(s.groups))
	}
	return text
}

// screenerCols is the row layout at width: a two-cell prefix, the sender,
// the count, and the newest subject in what is left.
func screenerCols(width int) (senderW, countW, subjectW int) {
	countW = 5
	switch {
	case width >= 100:
		senderW = 38
	case width >= 80:
		senderW = 30
	default:
		senderW = 18
	}
	subjectW = width - 2 - senderW - countW - 2
	if subjectW < 8 {
		subjectW = 8
		senderW = max(4, width-2-countW-2-subjectW)
	}
	return senderW, countW, subjectW
}

var screenerHints = []hint{
	{"[y] Approve", "y"}, {"[B] Block", "B"}, {"[l] Later", "l"},
	{"[z] Undo", "z"}, {"[Esc] Close", "esc"},
}

func screenerFooter(width int) string {
	parts := []string{"[y] Approve", "[B] Block", "[l] Later", "[z] Undo", "[j/k] Move", "[Esc] Close"}
	return markHints(fitHints(max(1, width-1), "  ", parts), screenerHints...)
}

func screenerRows(m *tuiModel, s *screenerState, senderW, countW, subjectW, avail int, dim lipgloss.Style) []string {
	if len(s.groups) == 0 {
		return []string{dim.Render(terminal.Truncate("  No senders waiting in the Screener folder.", m.width))}
	}
	s.clampCursor()
	start := max(0, s.cursor-avail+1)
	end := min(len(s.groups), start+avail)
	var lines []string
	for i := start; i < end; i++ {
		lines = append(lines, rowZone(frameScreener, i, 0, "  "+screenerRow(s.groups[i], i == s.cursor, senderW, countW, subjectW, m)))
	}
	if end < len(s.groups) {
		lines = append(lines, dim.Render(fmt.Sprintf("  … %d more", len(s.groups)-end)))
	}
	return lines
}

func screenerRow(g screenerGroup, selected bool, senderW, countW, subjectW int, m *tuiModel) string {
	// BidiCell sanitizes, cuts in reading order, reorders and pads:
	// a Hebrew sender or subject fitted without the reorder read
	// mirrored.
	text := email.BidiCell(g.display(), senderW) + " " +
		terminal.Fit(fmt.Sprint(len(g.ids)), countW) + " " +
		email.BidiCell(g.newestSubject, subjectW)
	text = strings.TrimRight(text, " ")
	theme := m.theme.Theme()
	if selected {
		return lipgloss.NewStyle().Background(lipgloss.Color(theme.Get(render.ColorHighlightBg))).
			Foreground(lipgloss.Color(theme.Get(render.ColorHighlightFg))).Bold(true).Render(text)
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(theme.Get(render.ColorFg))).Render(text)
}

func screenerStatusLine(m *tuiModel, width int) string {
	if !m.saveStatusFresh() {
		return ""
	}
	style := lipgloss.NewStyle().Foreground(lipgloss.Color("#88c0d0")).Bold(true)
	return style.Render(terminal.Truncate("  "+email.SanitizeLine(m.saveStatus), max(1, width)))
}

// screenerAvail is the rows the groups get: the height less the header,
// divider, column head, status line, footer divider and footer the view
// draws, plus the error banner when one is up.
func screenerAvail(m *tuiModel, footer string) int {
	overhead := 5
	if footer != "" {
		overhead += strings.Count(footer, "\n") + 1
	}
	if m.showError {
		overhead++
	}
	if m.height < 1 {
		return max(1, len(m.screener.groups))
	}
	avail := max(1, m.height-overhead)
	// When the groups overflow, screenerRows adds a "… N more" line on
	// top of the rows: reserve its row so the view fits its height.
	if m.screener != nil && len(m.screener.groups) > avail && avail > 1 {
		avail--
	}
	return avail
}
