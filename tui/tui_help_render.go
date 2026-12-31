package tui

import (
	"fmt"
	"strings"

	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// renderHelp is the overlay: the topics menu, a browsed screen's hierarchy,
// or ranked search hits -- and, when called while help is closed, as a
// direct call does, the screen the current state calls for, unfolded.
func renderHelp(m *tuiModel) string {
	head := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(m.theme.Theme().Get(render.ColorHighlightFg)))
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color(m.theme.Theme().Get(render.ColorDate)))

	if m.helpInMenu() {
		windowed := helpWindowLines(helpMenuLines(m, head), m.helpScroll, m.helpBodyRows())
		full := m.helpAssemble("  ⚡ HELP — topics", windowed, helpMenuHints(), dim, "")
		return renderHelpFrame(full, m.theme.Theme().Get(render.ColorBorder), lipgloss.Color("#1a1a35"))
	}

	searching := m.showHelp && m.helpFind.active()
	screenIdx := m.currentHelpScreen()
	if !m.showHelp {
		screenIdx = contextualHelpSection(m)
		if screenIdx < 0 {
			screenIdx = 0
		}
	}
	lines := m.helpLinesFor(screenIdx, searching)
	cursor := -1
	if m.showHelp {
		cursor = m.helpCursor
	}
	rendered := m.renderHelpLines(lines, searching, cursor)
	scroll := m.helpScroll
	if !m.showHelp {
		scroll = 0
	}
	windowed := helpWindowLines(rendered, scroll, m.helpBodyRows())

	title, tabs, hints := m.helpTitles(screenIdx, searching)
	full := m.helpAssemble(title, windowed, hints, dim, tabs)
	return renderHelpFrame(full, m.theme.Theme().Get(render.ColorBorder), lipgloss.Color("#1a1a35"))
}

// helpLinesFor is the rows renderHelp draws for a screen: search hits while
// searching, else that screen's hierarchy (unfolded when help is closed).
func (m *tuiModel) helpLinesFor(screenIdx int, searching bool) []helpLine {
	entries := m.helpEntries()
	if searching {
		return m.searchHelpLines(entries, m.helpFind.text)
	}
	folded := m.helpFolded
	if !m.showHelp {
		folded = nil
	}
	return browseHelpLines(entries, screenIdx, folded)
}

// helpTitles is the title, screen tabs and hint line for the state shown:
// a search names itself, a browsed screen keeps its old title line.
func (m *tuiModel) helpTitles(screenIdx int, searching bool) (string, string, string) {
	if searching {
		title := terminal.Truncate(fmt.Sprintf("  ⚡ HELP — search %s", m.helpFind.prompt()), helpInnerWidth(m))
		return title, "", helpSearchHints(m.helpFind)
	}
	name := helpScreens[screenIdx].name
	title := fmt.Sprintf("  ⚡ %s — keybindings", name)
	return title, helpTabBar(screenIdx, helpInnerWidth(m)), helpPageHints()
}

// helpTabBar is the screen tabs line: every screen by its tab label, the
// browsed one in angle brackets.
func helpTabBar(current, inner int) string {
	parts := make([]string, len(helpScreens))
	for i, scr := range helpScreens {
		parts[i] = scr.tab
		if i == current {
			parts[i] = "<" + scr.tab + ">"
		}
	}
	return terminal.Truncate("  "+strings.Join(parts, " "), inner)
}

// helpBody is a screen's rendered rows, or the ranked hits for q: the scroll
// bound and window share it.
func helpBody(m *tuiModel, section int, q helpQuery) []string {
	searching := q.active()
	if !searching && (section < 0 || section >= len(helpScreens)) {
		section = contextualHelpSection(m)
	}
	lines := m.helpLinesForBody(section, q)
	cursor := -1
	if m.showHelp && !q.active() && section == m.helpSection {
		cursor = m.helpCursor
	}
	if q.active() && m.showHelp {
		cursor = m.helpCursor
	}
	return m.renderHelpLines(lines, searching, cursor)
}

// helpLinesForBody is helpBody's rows for a section and query.
func (m *tuiModel) helpLinesForBody(section int, q helpQuery) []helpLine {
	entries := m.helpEntries()
	if q.active() {
		return m.searchHelpLines(entries, q.text)
	}
	folded := m.helpFolded
	if !m.showHelp {
		folded = nil
	}
	if section < 0 || section >= len(helpScreens) {
		section = 0
	}
	return browseHelpLines(entries, section, folded)
}

// renderHelpLines lays rows out: the key column padded to one width for the
// rows shown, so descriptions start together, the cursor's row marked and
// highlighted. A search hit carries its screen at the end, where a cut
// description cannot take it. Every line is fitted with the terminal width
// helpers, so none is wider than the pane.
func (m *tuiModel) renderHelpLines(lines []helpLine, searching bool, cursor int) []string {
	inner := helpInnerWidth(m)
	head := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(m.theme.Theme().Get(render.ColorHighlightFg)))
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color(m.theme.Theme().Get(render.ColorDate)))
	keyW := 0
	for _, ln := range lines {
		if !ln.header {
			keyW = max(keyW, terminal.Cells(ln.entry.keyText))
		}
	}
	out := make([]string, 0, len(lines))
	for i, ln := range lines {
		prefix := "  "
		if i == cursor {
			prefix = "> "
		}
		plain := helpLineText(ln, prefix, keyW, inner, searching)
		line := plain
		if ln.header || i == cursor {
			line = head.Render(plain)
		}
		if marker := helpSynonymMarker(ln.entry, searching); marker != "" {
			line = strings.Replace(line, marker, dim.Render(marker), 1)
		}
		out = append(out, line)
	}
	if len(out) == 0 {
		return []string{noHelpMatch}
	}
	return out
}

// helpLineText is one row fitted to inner cells: a group header with its
// fold mark, or an entry's key, description and (in a search) screen. A
// row that matched only through a synonym carries its marker after the
// description, its room taken from the description before that is cut.
func helpLineText(ln helpLine, prefix string, keyW, inner int, searching bool) string {
	if ln.header {
		mark := "▾"
		if ln.folded {
			mark = "▸"
		}
		return terminal.Truncate(fmt.Sprintf("%s%s %s (%d)", prefix, mark, ln.group, ln.count), inner)
	}
	e := ln.entry
	suffix := ""
	if searching {
		suffix = " [" + helpTabLabel(e.screen) + "]"
	}
	marker := helpSynonymMarker(e, searching)
	keyPart := terminal.Fit(e.keyText, keyW)
	descRoom := inner - terminal.Cells(prefix) - terminal.Cells(keyPart) - 2 - terminal.Cells(suffix) - terminal.Cells(marker)
	desc := terminal.Truncate(e.desc, max(1, descRoom))
	return prefix + keyPart + "  " + desc + marker + suffix
}

// helpAssemble frames the body under its title and hint line, dropping the
// spacers on small screens and clipping from the top if anything still
// overflows, so the overlay never outruns the terminal. tabs, when set, is
// the screen tabs line under the title.
func (m *tuiModel) helpAssemble(title string, windowed []string, hints string, dim lipgloss.Style, tabs string) string {
	marked := dim.Render(markHints(fitHelpHints(hints, helpInnerWidth(m)),
		hint{"Esc", "esc"}, hint{"Enter", "enter"}, hint{"q", "q"}))
	full := make([]string, 0, len(windowed)+6)
	full = append(full, title)
	if tabs != "" {
		full = append(full, tabs)
	}
	if m.height >= 12 {
		full = append(full, "")
	}
	full = append(full, windowed...)
	if m.height >= 12 {
		full = append(full, "")
	}
	if m.helpNotice != "" && m.showHelp {
		full = append(full, dim.Render(terminal.Truncate("  "+m.helpNotice, helpInnerWidth(m))))
	}
	full = append(full, marked)
	lines := clipContentTop(full, m.height-2)
	return strings.Join(lines, "\n")
}

// clipContentTop keeps a rendered panel's last lines when it cannot fit,
// which is what losing the top loses least: the title and hints hold.
func clipContentTop(lines []string, budget int) []string {
	if budget < 1 || len(lines) <= budget {
		return lines
	}
	return lines[len(lines)-budget:]
}

// helpWindowLines is the slice of body lines from scroll that fits rows.
func helpWindowLines(body []string, scroll, rows int) []string {
	if scroll > len(body) {
		scroll = len(body)
	}
	scroll = max(0, scroll)
	end := min(len(body), scroll+rows)
	return body[scroll:end]
}

// fitHelpHints shortens a hint line to width by dropping whole hints
// from the end, never cutting a word: truncating left "…/: sea…" for
// "search" at 60 columns. A single hint wider than width cannot fit
// whole anywhere, so it alone is truncated rather than overflowing.
func fitHelpHints(hints string, width int) string {
	if width < 1 {
		return ""
	}
	if terminal.Cells(hints) <= width {
		return hints
	}
	parts := strings.Split(hints, "   ")
	for len(parts) > 1 {
		parts = parts[:len(parts)-1]
		if joined := strings.Join(parts, "   "); terminal.Cells(joined) <= width {
			return joined
		}
	}
	return terminal.Truncate(parts[0], width)
}

// helpMenuHints is the topics list's navigation line. Each hint line puts
// its way out first: fitHelpHints drops whole hints from the end, so the
// exit hint survives the longest at narrow widths.
func helpMenuHints() string {
	return "←/Esc: close   Enter: open   1-9: jump   /: search all   Tab: next screen"
}

// helpPageHints is a browsed screen's navigation line.
func helpPageHints() string {
	return "Esc: close   ↑/↓: move   Tab/<>: screen   Enter: fold/run   /: search   ←: topics"
}

// helpSearchHints is the navigation line while a search narrows the help.
func helpSearchHints(q helpQuery) string {
	if q.typing {
		return "Esc: clear   type to filter   Enter: run   Backspace: erase"
	}
	return "Esc: clear search   q: close   ↑/↓: move   Enter: run   /: edit search"
}

// helpMenuLines lays the topics list out: a numbered list with
// descriptions, the cursor's row highlighted and clickable.
func helpMenuLines(m *tuiModel, head lipgloss.Style) []string {
	inner := helpInnerWidth(m)
	var body []string
	for i, scr := range helpScreens {
		line := fmt.Sprintf("%d  %-14s %s", i+1, scr.name, scr.desc)
		if i == m.helpCursor {
			body = append(body, rowZone(frameHelp, i, 0, head.Render(terminal.Truncate("> "+line, inner))))
			continue
		}
		body = append(body, " "+terminal.Truncate(line, inner-1))
	}
	return body
}

// padTo right-pads s to width display columns.
func padTo(s string, width int) string {
	pad := width - runewidth.StringWidth(s)
	if pad < 0 {
		return s
	}
	return s + strings.Repeat(" ", pad)
}
