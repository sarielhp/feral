package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// The help overlay: a hierarchy built from the help index
// (tui_help_index.go) -- screen, then group, then action. It opens on the
// screen F1 was pressed from; Tab, Shift+Tab, < and > step between screens,
// Enter folds a group or runs the action under the cursor when that action
// can run on the screen help was opened from -- an action on the selected
// message only after the one-line confirm in tui_help_confirm.go -- and
// typing (after /, Ctrl+P, or any other letter) filters every screen's
// entries, ranked. The topics
// menu (-1, reached with ←) is the old section list, kept for the mouse and
// for jumping between screens by number.

// openHelp opens help on the screen the current state calls for, unfolded,
// with the cursor on its first entry.
func (m *tuiModel) openHelp() {
	m.showHelp = true
	m.helpDirect = true
	m.helpScroll = 0
	m.helpNotice = ""
	m.helpFolded = nil
	m.helpOrigin = contextualHelpSection(m)
	if m.helpOrigin < 0 {
		m.helpOrigin = 0
	}
	m.helpOriginSet = true
	m.helpSection = m.helpOrigin
	m.helpConfirm = nil
	m.helpFind = helpQuery{}
	m.helpCursor = firstHelpEntryLine(m.helpLines())
}

// openHelpSearch opens help directly in search mode (Ctrl+P).
func (m *tuiModel) openHelpSearch() (tea.Model, tea.Cmd) {
	m.openHelp()
	m.helpFind = helpQuery{typing: true}
	m.helpCursor = 0
	m.helpScroll = 0
	return m, nil
}

// closeHelp closes help and the search typed into it.
func (m *tuiModel) closeHelp() {
	m.showHelp = false
	m.helpOriginSet = false
	m.helpFind = helpQuery{}
	m.helpNotice = ""
	m.helpConfirm = nil
}

// toggleHelp opens help, or closes it.
func (m *tuiModel) toggleHelp() (tea.Model, tea.Cmd) {
	if m.showHelp {
		m.closeHelp()
		return m, nil
	}
	m.openHelp()
	return m, nil
}

// openHelpAt lands on a chosen screen from the topics menu.
func (m *tuiModel) openHelpAt(section int) {
	if section < 0 || section >= len(helpScreens) {
		return
	}
	m.helpSection = section
	m.helpScroll = 0
	m.helpDirect = false
	m.helpFind = helpQuery{}
	m.helpNotice = ""
	m.helpCursor = firstHelpEntryLine(m.helpLines())
}

// currentHelpScreen is the screen being browsed: helpSection when it names
// one, else the screen help was opened on, else the contextual one.
func (m *tuiModel) currentHelpScreen() int {
	if m.helpSection >= 0 && m.helpSection < len(helpScreens) {
		return m.helpSection
	}
	if m.helpOriginSet && m.helpOrigin >= 0 && m.helpOrigin < len(helpScreens) {
		return m.helpOrigin
	}
	if i := contextualHelpSection(m); i >= 0 {
		return i
	}
	return 0
}

// helpOriginGroupName is the keymap group of the screen help was opened
// on -- the actions that can run from help -- or "" when that screen
// dispatches no named actions (compose, the tree, a prompt, an overlay).
func (m *tuiModel) helpOriginGroupName() string {
	origin := m.helpOrigin
	if !m.helpOriginSet {
		origin = contextualHelpSection(m)
	}
	if origin < 0 || origin >= len(helpScreens) {
		return ""
	}
	switch helpScreens[origin].name {
	case "Messages":
		return groupList
	case "Reading":
		return groupMessage
	}
	return ""
}

// helpLine is one row of the hierarchy as drawn: a group header that folds,
// or an entry.
type helpLine struct {
	header bool
	group  string
	folded bool
	count  int // header: entries in the group
	entry  helpEntry
}

// helpLines are the hierarchy's rows now: ranked search hits while a search
// is active, else the current screen's groups and entries, folded groups
// collapsed to their header.
func (m *tuiModel) helpLines() []helpLine {
	entries := m.helpEntries()
	if m.helpFind.active() {
		return m.searchHelpLines(entries, m.helpFind.text)
	}
	return browseHelpLines(entries, m.currentHelpScreen(), m.helpFolded)
}

// searchHelpLines are ranked hits as rows, the hits that can run on the
// screen help was opened on first within their tier: a shared action has a
// copy on each screen, and Enter should run the copy of the screen the
// person is on (the other copy stays a row below, with its reason).
func (m *tuiModel) searchHelpLines(entries []helpEntry, query string) []helpLine {
	hits := m.preferOriginGroup(searchHelpEntries(entries, query))
	lines := make([]helpLine, len(hits))
	for i, e := range hits {
		lines[i] = helpLine{entry: e}
	}
	return lines
}

// preferOriginGroup stable-partitions hits so the origin group's entries
// lead, preserving the ranking within each part.
func (m *tuiModel) preferOriginGroup(hits []helpEntry) []helpEntry {
	origin := m.helpOriginGroupName()
	if origin == "" {
		return hits
	}
	out := make([]helpEntry, 0, len(hits))
	for _, e := range hits {
		if e.runGroup == origin {
			out = append(out, e)
		}
	}
	for _, e := range hits {
		if e.runGroup != origin {
			out = append(out, e)
		}
	}
	return out
}

// browseHelpLines are one screen's rows: each group in order as a header,
// its entries under it unless the group is folded.
func browseHelpLines(entries []helpEntry, screenIdx int, folded map[string]bool) []helpLine {
	name := helpScreens[screenIdx].name
	var lines []helpLine
	for _, group := range helpScreenGroups(entries, name) {
		count := 0
		for _, e := range entries {
			if e.screen == name && e.group == group {
				count++
			}
		}
		isFolded := folded[groupFoldKey(name, group)]
		lines = append(lines, helpLine{header: true, group: group, folded: isFolded, count: count})
		if isFolded {
			continue
		}
		for _, e := range entries {
			if e.screen == name && e.group == group {
				lines = append(lines, helpLine{entry: e})
			}
		}
	}
	return lines
}

// helpScreenGroups are a screen's groups in display order: the declared
// order first, then any other group its entries name, in entry order.
func helpScreenGroups(entries []helpEntry, screen string) []string {
	groups := append([]string(nil), helpGroupOrder[screen]...)
	for _, e := range entries {
		if e.screen == screen && !slices.Contains(groups, e.group) {
			groups = append(groups, e.group)
		}
	}
	return groups
}

// groupFoldKey keys a folded group by screen and group.
func groupFoldKey(screen, group string) string { return screen + "|" + group }

// firstHelpEntryLine is the first entry row in lines, or 0.
func firstHelpEntryLine(lines []helpLine) int {
	for i, ln := range lines {
		if !ln.header {
			return i
		}
	}
	return 0
}

// kHelp owns every key while help is open. While a search is being typed
// the keys go to it, except the cursor keys, Enter (run), Esc (clear the
// search) and Tab (another screen); otherwise F1, h, ? and q close help,
// Esc clears a kept search or closes, Enter folds a group or runs an
// action, Tab/< and Shift+Tab/> step between screens, ← steps back to the
// topics menu, and a letter (or /) starts a search.
func (m *tuiModel) kHelp(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.helpConfirm != nil {
		return m.kHelpConfirm(k)
	}
	s := k.String()
	if s == "f1" {
		m.toggleHelp()
		return m, nil
	}
	if m.helpFind.typing {
		return m.kHelpTyping(k)
	}
	switch s {
	case "h", "?", "q":
		m.closeHelp()
		return m, nil
	}
	if s == "/" {
		m.helpFind.typing = true
		m.resetHelpCursor()
		return m, nil
	}
	if m.helpFind.text != "" {
		return m.kHelpResults(k)
	}
	if m.helpSection < 0 {
		return m.kHelpMenu(s)
	}
	return m.kHelpBrowse(k)
}

// kHelpTyping gives a key to the search being typed, with the cursor keys,
// Enter, Esc and the screen keys taken first.
func (m *tuiModel) kHelpTyping(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	switch {
	case s == "tab" || s == "shift+tab":
		m.helpFind = helpQuery{}
		m.stepHelpScreen(screenStep(s))
	case typingNavKey(s):
		m.moveHelpCursor(s)
	case k.Type == tea.KeyEnter:
		return m.activateHelpLine()
	case k.Type == tea.KeyEsc:
		m.clearHelpSearch()
	default:
		if m.helpFind.key(k) {
			m.resetHelpCursor()
		}
	}
	return m, nil
}

// kHelpResults is a kept search (text set, not being typed): the cursor
// moves over the hits, Enter runs, Esc clears, / edits, and a letter edits
// and resumes typing.
func (m *tuiModel) kHelpResults(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	switch {
	case k.Type == tea.KeyEsc:
		m.clearHelpSearch()
	case s == "tab" || s == "shift+tab" || s == "<" || s == ">":
		m.helpFind = helpQuery{}
		m.stepHelpScreen(screenStep(s))
	case helpNavKey(s):
		m.moveHelpCursor(s)
	case k.Type == tea.KeyEnter:
		return m.activateHelpLine()
	case s == "/" || s == "backspace" || s == "ctrl+h":
		if s == "/" {
			m.helpFind.typing = true
		} else {
			m.helpFind.text = dropLastRune(m.helpFind.text)
			m.resetHelpCursor()
		}
	case isSearchEntryKey(k):
		m.helpFind.typing = true
		m.helpFind.text += searchEntryText(k)
		m.resetHelpCursor()
	}
	return m, nil
}

// kHelpBrowse is the hierarchy on one screen: cursor, screens, folds and
// running actions.
func (m *tuiModel) kHelpBrowse(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	switch {
	case k.Type == tea.KeyEsc:
		m.closeHelp()
	case s == "left":
		m.backToHelpMenu()
	case s == "tab" || s == ">" || s == "shift+tab" || s == "<":
		m.stepHelpScreen(screenStep(s))
	case helpNavKey(s):
		m.moveHelpCursor(s)
	case k.Type == tea.KeyEnter:
		return m.activateHelpLine()
	case m.keyAction(m.screenGroup(), k) == "help_search":
		m.helpFind.typing = true
		m.resetHelpCursor()
	case isSearchEntryKey(k):
		m.helpFind = helpQuery{text: searchEntryText(k), typing: true}
		m.resetHelpCursor()
	}
	return m, nil
}

// screenStep is +1 for Tab and >, -1 for Shift+Tab and <.
func screenStep(s string) int {
	if s == "shift+tab" || s == "<" {
		return -1
	}
	return 1
}

// stepHelpScreen moves the browsed screen one step in dir, wrapping.
func (m *tuiModel) stepHelpScreen(dir int) {
	n := len(helpScreens)
	if n == 0 {
		return
	}
	m.helpSection = ((m.currentHelpScreen()+dir)%n + n) % n
	m.helpDirect = false
	m.helpFind = helpQuery{}
	m.resetHelpCursor()
}

// clearHelpSearch drops the search and lands on the browsed screen's first
// entry.
func (m *tuiModel) clearHelpSearch() {
	m.helpFind = helpQuery{}
	if m.helpSection < 0 {
		m.helpSection = m.currentHelpScreen()
	}
	m.resetHelpCursor()
}

// resetHelpCursor puts the cursor on the first entry of the rows now shown
// and the top of them in view.
func (m *tuiModel) resetHelpCursor() {
	m.helpConfirm = nil
	m.helpNotice = ""
	m.helpCursor = firstHelpEntryLine(m.helpLines())
	m.helpScroll = 0
	m.followHelpLine()
}

// helpNavKey reports whether s moves the help cursor in browse or kept
// search: the arrows and their letter spellings, paging, home and end.
func helpNavKey(s string) bool {
	switch s {
	case "up", "down", "k", "j", "pgup", "pgdown", "pageup", "pagedown", "pgdn", "home", "end":
		return true
	}
	return false
}

// typingNavKey is helpNavKey without the letters: while typing, j and k are
// search text.
func typingNavKey(s string) bool {
	switch s {
	case "up", "down", "pgup", "pgdown", "pageup", "pagedown", "pgdn", "home", "end":
		return true
	}
	return false
}

// moveHelpCursor moves the selection over the rows now shown.
func (m *tuiModel) moveHelpCursor(s string) {
	lines := m.helpLines()
	if len(lines) == 0 {
		m.helpCursor, m.helpScroll = 0, 0
		return
	}
	m.helpCursor = max(0, min(len(lines)-1, m.helpCursor))
	switch s {
	case "up", "k":
		m.helpCursor--
	case "down", "j":
		m.helpCursor++
	case "pgup", "pageup":
		m.helpCursor -= m.helpBodyRows()
	case "pgdown", "pagedown", "pgdn":
		m.helpCursor += m.helpBodyRows()
	case "home":
		m.helpCursor = 0
	case "end":
		m.helpCursor = len(lines) - 1
	}
	m.helpCursor = max(0, min(len(lines)-1, m.helpCursor))
	m.helpConfirm = nil
	m.helpNotice = ""
	m.followHelpLine()
}

// followHelpLine scrolls so the cursor's row is in view.
func (m *tuiModel) followHelpLine() {
	rows := m.helpBodyRows()
	switch {
	case m.helpCursor < m.helpScroll:
		m.helpScroll = m.helpCursor
	case m.helpCursor >= m.helpScroll+rows:
		m.helpScroll = m.helpCursor - rows + 1
	}
	m.helpScroll = max(0, m.helpScroll)
}

// activateHelpLine is Enter: on a group header it folds or unfolds the
// group; on an entry it runs the entry when it can run on the screen help
// was opened on, and otherwise says why and does nothing. An entry that
// acts on the selected message first shows its confirm (see
// tui_help_confirm.go) and runs only on `y`.
func (m *tuiModel) activateHelpLine() (tea.Model, tea.Cmd) {
	lines := m.helpLines()
	if m.helpCursor < 0 || m.helpCursor >= len(lines) {
		return m, nil
	}
	line := lines[m.helpCursor]
	if line.header {
		m.toggleHelpGroup(line.group)
		return m, nil
	}
	why, ok := m.helpCannotRun(line.entry)
	if !ok {
		m.helpNotice = why
		return m, nil
	}
	if helpEntryNeedsConfirm(line.entry) {
		m.helpConfirm = &helpConfirmState{entry: line.entry}
		m.helpNotice = m.helpConfirmText(line.entry)
		return m, nil
	}
	return m.runHelpEntry(line.entry)
}

// toggleHelpGroup folds or unfolds a group on the browsed screen.
func (m *tuiModel) toggleHelpGroup(group string) {
	if m.helpFolded == nil {
		m.helpFolded = map[string]bool{}
	}
	key := groupFoldKey(helpScreens[m.currentHelpScreen()].name, group)
	m.helpFolded[key] = !m.helpFolded[key]
	m.helpNotice = ""
	m.followHelpLine()
}

// helpCannotRun reports why an entry cannot run from the screen help was
// opened on, and whether it can: named actions run only in their keymap
// group on that screen, through the same dispatch a key press takes, so the
// read-only guards apply unchanged; literals and reserved keys are
// documented, not run.
func (m *tuiModel) helpCannotRun(e helpEntry) (string, bool) {
	if e.view != "" {
		// A view entry (the Flagged view) opens from either screen
		// whose actions run from help; from a screen with no actions
		// of its own it cannot be opened over what is on screen.
		if m.helpOriginGroupName() == "" {
			return fmt.Sprintf("%s runs on the List or Message screen", e.desc), false
		}
		return "", true
	}
	if e.action == "" {
		return fmt.Sprintf("%s — handled on the %s screen; help does not run it", e.desc, helpTabLabel(e.screen)), false
	}
	if len(e.keys) == 0 {
		return e.desc + " — no key is bound to it", false
	}
	if origin := m.helpOriginGroupName(); origin == "" || e.runGroup != origin {
		screen := "List"
		if e.runGroup == groupMessage {
			screen = "Message"
		}
		return fmt.Sprintf("%s runs on the %s screen", e.desc, screen), false
	}
	return "", true
}

// isSearchEntryKey reports whether k starts a search by typing: a rune the
// browse keys have not taken, or the space bar.
func isSearchEntryKey(k tea.KeyMsg) bool {
	if k.Alt {
		return false
	}
	return k.Type == tea.KeyRunes || k.Type == tea.KeySpace
}

// searchEntryText is the text a search-entry key contributes.
func searchEntryText(k tea.KeyMsg) string {
	if k.Type == tea.KeySpace {
		return " "
	}
	return string(k.Runes)
}

// kHelpMenu is the topics list: digits jump, Enter opens, ← and Esc leave,
// Tab and < > step between screens by opening one.
func (m *tuiModel) kHelpMenu(s string) (tea.Model, tea.Cmd) {
	m.helpCursor = max(0, min(len(helpScreens)-1, m.helpCursor))
	switch {
	case s == "esc" || s == "left":
		m.closeHelp()
		return m, nil
	case s == "up" || s == "k":
		m.helpCursor--
		if m.helpCursor < 0 {
			m.helpCursor = len(helpScreens) - 1
		}
	case s == "down" || s == "j":
		m.helpCursor = (m.helpCursor + 1) % len(helpScreens)
	case s == "home":
		m.helpCursor = 0
	case s == "end":
		m.helpCursor = len(helpScreens) - 1
	case s == "enter" || s == "right":
		m.openHelpAt(m.helpCursor)
	case s == "tab" || s == ">":
		m.openHelpAt((m.helpCursor + 1) % len(helpScreens))
	case s == "shift+tab" || s == "<":
		m.openHelpAt((m.helpCursor - 1 + len(helpScreens)) % len(helpScreens))
	default:
		if n, ok := helpDigit(s); ok && n < len(helpScreens) {
			m.openHelpAt(n)
		}
	}
	if m.helpSection < 0 {
		m.followHelpCursor()
	}
	return m, nil
}

// followHelpCursor scrolls the topics menu so its cursor is on screen: on
// a short terminal the menu is windowed like a page.
func (m *tuiModel) followHelpCursor() {
	rows := m.helpBodyRows()
	switch {
	case m.helpCursor < m.helpScroll:
		m.helpScroll = m.helpCursor
	case m.helpCursor >= m.helpScroll+rows:
		m.helpScroll = m.helpCursor - rows + 1
	}
	m.helpScroll = max(0, min(m.helpScroll, len(helpScreens)-rows))
}

// backToHelpMenu steps from a screen to the topics, the cursor on the
// screen just left.
func (m *tuiModel) backToHelpMenu() {
	if m.helpSection >= 0 {
		m.helpCursor = m.helpSection
	}
	m.helpFind = helpQuery{}
	m.helpSection = -1
	m.helpDirect = false
	m.helpScroll = 0
	m.helpNotice = ""
	m.followHelpCursor()
}

// helpDigit is a screen's number key in the topics menu: "1" is 0.
func helpDigit(s string) (int, bool) {
	if len(s) != 1 || s[0] < '1' || s[0] > '9' {
		return 0, false
	}
	return int(s[0] - '1'), true
}

// helpScrollBound is the scroll where a screen's last row is visible.
func helpScrollBound(m *tuiModel) int {
	if m.helpSection < 0 && !m.helpFind.active() {
		return 0
	}
	return max(0, len(m.helpLines())-m.helpBodyRows())
}

// helpBodyRows is how many body lines fit under the frame, the title, the
// screen tabs, the spacers and the hints. Small screens drop the spacers,
// never the content.
func (m *tuiModel) helpBodyRows() int {
	rows := m.height - 7 // frame border, title, 2 spacers, hints
	if m.height < 12 {
		rows = m.height - 5
	}
	searching := m.helpFind.active()
	menu := m.showHelp && m.helpSection < 0 && !searching
	if !menu && !searching {
		rows-- // the screen tabs
	}
	if m.helpNotice != "" && m.showHelp {
		rows--
	}
	return max(1, rows)
}

// helpInnerWidth is the width a help line may reach, inside the frame. The
// frame's border and padding take six columns together, so a small terminal
// gets a smaller page rather than an overlay wider than the screen.
func helpInnerWidth(m *tuiModel) int {
	return max(12, m.width-6)
}

// helpInMenu reports whether the topics menu is what renderHelp shows.
func (m *tuiModel) helpInMenu() bool {
	return m.showHelp && m.helpSection < 0 && !m.helpFind.active()
}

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

// helpMenuHints is the topics list's navigation line.
func helpMenuHints() string {
	return "Enter: open   1-9: jump   /: search all   Tab: next screen   ←/Esc: close"
}

// helpPageHints is a browsed screen's navigation line.
func helpPageHints() string {
	return "↑/↓: move   Tab/<>: screen   Enter: fold/run   /: search   ←: topics   Esc: close"
}

// helpSearchHints is the navigation line while a search narrows the help.
func helpSearchHints(q helpQuery) string {
	if q.typing {
		return "type to filter   Enter: run   Backspace: erase   Esc: clear"
	}
	return "↑/↓: move   Enter: run   /: edit search   Esc: clear search   q: close"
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
