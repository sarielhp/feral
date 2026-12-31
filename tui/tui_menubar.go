package tui

import (
	"strconv"
	"strings"

	"github.com/sarielhp/feral/tui/render"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
	"github.com/mattn/go-runewidth"
)

type menuEntry struct {
	label string
	hint  string
	run   func(*tuiModel) (tea.Model, tea.Cmd)
}

type topMenu struct {
	title   string
	entries []menuEntry
}

// topMenus is the menu bar as it stands on m: the View menu carries the
// list views, marked with the one in use, so it tracks m's current view.
func (m *tuiModel) topMenus() []topMenu {
	viewEntries := []menuEntry{
		{label: "Folders", hint: "f", run: (*tuiModel).toggleFolderTreeAction},
		{label: "Recent folders", hint: "F8", run: (*tuiModel).openRecentFolders},
		{label: "Saved searches", hint: "F7", run: (*tuiModel).openSavedSearches},
		{label: "Remote search", hint: "Ctrl+F", run: (*tuiModel).openRemoteSearch},
		{label: "Sort", hint: "o", run: (*tuiModel).openSortMenuAction},
	}
	viewEntries = append(viewEntries,
		menuEntry{label: "Next view", hint: "Alt+v", run: (*tuiModel).nextListView},
		menuEntry{label: "Previous view", hint: "Alt+V", run: (*tuiModel).prevListView},
		menuEntry{label: "Split preview", hint: "Space", run: (*tuiModel).toggleSplitPreview},
		menuEntry{label: "Deadlines", hint: "D", run: (*tuiModel).openDeadlinesAgenda},
		menuEntry{label: "Aliases", hint: "F6", run: (*tuiModel).openAliasesFromList},
	)
	for _, v := range m.allListViews() {
		name := v.Name
		mark := "  "
		if name == m.currentListViewName() {
			mark = "• "
		}
		viewEntries = append(viewEntries, menuEntry{
			label: mark + name,
			run: func(mm *tuiModel) (tea.Model, tea.Cmd) {
				return mm.switchListView(name)
			},
		})
	}
	viewEntries = append(viewEntries, menuEntry{
		label: "Edit views…", hint: "Ctrl+V", run: (*tuiModel).openViewEditor,
	})
	return []topMenu{
		{
			title: "Mail",
			entries: []menuEntry{
				{label: "Compose", hint: "c", run: (*tuiModel).composeNew},
				{label: "Refresh", hint: "R", run: (*tuiModel).refreshCurrentView},
				{label: "Mark all read", hint: "x", run: (*tuiModel).markFolderRead},
				{label: "Switch Account", hint: "F3", run: (*tuiModel).openAccountMenuAction},
				{label: "Lock folder", hint: "L", run: (*tuiModel).toggleFolderLock},
				{label: "Diagnostics", hint: "Ctrl+D", run: (*tuiModel).toggleDiagAction},
				{label: "Exit", hint: "q", run: (*tuiModel).exitMenuAction},
			},
		},
		{
			title: "Message",
			entries: []menuEntry{
				{label: "Open in browser", hint: "w", run: (*tuiModel).openCurrentEmailInBrowser},
				{label: "Copy to folder/label", hint: "s", run: (*tuiModel).promptSaveMessageToFolder},
				{label: "Save to disk", hint: "F2", run: (*tuiModel).startSaveMessage},
				{label: "Spam & copy", hint: "F5", run: (*tuiModel).openSpamMenu},
				{label: "Move to Spam", hint: "S", run: (*tuiModel).spamCurrentEmail},
				{label: "Block sender", hint: "B", run: (*tuiModel).promptBlockSender},
				{label: "Mute thread", hint: "M", run: (*tuiModel).toggleMuteSelectedThread},
				{label: "Unsubscribe", hint: "X", run: (*tuiModel).promptUnsubscribe},
				{label: "Snooze", hint: "H", run: (*tuiModel).beginSnooze},
				{label: "Follow-up reminder", hint: "Q", run: (*tuiModel).beginFollowup},
			},
		},
		{
			title:   "View",
			entries: viewEntries,
		},
	}
}

func (m *tuiModel) openAccountMenuAction() (tea.Model, tea.Cmd) {
	m.openAccountOverlay()
	return m, nil
}

func (m *tuiModel) toggleDiagAction() (tea.Model, tea.Cmd) {
	m.showDiag = !m.showDiag
	return m, nil
}

func (m *tuiModel) exitMenuAction() (tea.Model, tea.Cmd) {
	m.done = true
	return m, tea.Quit
}

func (m *tuiModel) toggleFolderTreeAction() (tea.Model, tea.Cmd) {
	m.toggleFolderTree()
	return m, nil
}

func (m *tuiModel) openSortMenuAction() (tea.Model, tea.Cmd) {
	return m.openSortMenu(false)
}

func (m *tuiModel) activeMenuEntries() []menuEntry {
	menus := m.topMenus()
	if m.menuIndex < 0 || m.menuIndex >= len(menus) {
		return menus[0].entries
	}
	return menus[m.menuIndex].entries
}

func menuZoneID(i int) string { return "menu:" + strconv.Itoa(i) }

func menuTabLabel(title string) string { return " " + title + " " }

func (m *tuiModel) menuLeftColumn(idx int) int {
	menus := m.topMenus()
	col := 0
	for i := 0; i < idx && i < len(menus); i++ {
		col += runewidth.StringWidth(menuTabLabel(menus[i].title))
	}
	return col
}

func renderTopBarMenus(m *tuiModel, t *render.Theme) (string, int) {
	menus := m.topMenus()
	var sb strings.Builder
	width := 0
	for i, menu := range menus {
		text := menuTabLabel(menu.title)
		width += runewidth.StringWidth(text)
		var cs render.ColoredString
		if m.menuOpen && m.menuIndex == i {
			cs = render.Plain(text).WithFg(render.ColorTopBg).WithBg(render.ColorHighlightFg)
		} else {
			cs = render.Plain(text).WithFg(render.ColorHighlightFg).WithBg(render.ColorTopBg)
		}
		sb.WriteString(zone.Mark(menuZoneID(i), cs.Render(t)))
	}
	return sb.String(), width
}

func menuColumnWidths(entries []menuEntry) (int, int) {
	labelW, hintW := 10, 1
	for _, e := range entries {
		labelW = max(labelW, runewidth.StringWidth(e.label))
		hintW = max(hintW, runewidth.StringWidth(e.hint))
	}
	return labelW, hintW
}

func padLeft(s string, width int) string {
	pad := width - runewidth.StringWidth(s)
	if pad <= 0 {
		return s
	}
	return strings.Repeat(" ", pad) + s
}

func renderMenuDropdown(m *tuiModel) string {
	t := m.theme.Theme()
	entries := m.activeMenuEntries()
	labelW, hintW := menuColumnWidths(entries)
	innerW := 3 + labelW + 2 + hintW + 1

	menuBg := lipgloss.Color("#16162a")
	selBg := lipgloss.Color("#2a2a4e")
	borderStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorBorder))).Background(menuBg)
	normLabel := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorFg))).Background(menuBg)
	normHint := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorDim))).Background(menuBg)
	selLabel := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg))).Background(selBg).Bold(true)
	selHint := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg))).Background(selBg)

	lines := make([]string, 0, len(entries)+2)
	lines = append(lines, borderStyle.Render("┌"+strings.Repeat("─", innerW)+"┐"))
	for i, e := range entries {
		prefix := "   "
		ls, hs := normLabel, normHint
		if i == m.menuCursor {
			prefix = " ▶ "
			ls, hs = selLabel, selHint
		}
		row := ls.Render(prefix+padTo(e.label, labelW)+"  ") + hs.Render(padLeft(e.hint, hintW)+" ")
		lines = append(lines, rowZone(frameBase, i, 0, borderStyle.Render("│")+row+borderStyle.Render("│")))
	}
	lines = append(lines, borderStyle.Render("└"+strings.Repeat("─", innerW)+"┘"))
	return strings.Join(lines, "\n")
}

func overlayMenuOnBody(m *tuiModel, body string) string {
	menuLines := strings.Split(renderMenuDropdown(m), "\n")
	boxWidth := 0
	for _, l := range menuLines {
		boxWidth = max(boxWidth, lipgloss.Width(l))
	}
	leftCol := min(m.menuLeftColumn(m.menuIndex), max(0, m.width-boxWidth))
	bodyLines := strings.Split(body, "\n")
	for len(bodyLines) < len(menuLines) {
		bodyLines = append(bodyLines, "")
	}
	for i, ml := range menuLines {
		bodyLines[i] = spliceDialogRow(bodyLines[i], ml, leftCol, boxWidth)
	}
	return strings.Join(bodyLines, "\n")
}

func (m *tuiModel) kMenu(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	entries := m.activeMenuEntries()
	menus := m.topMenus()
	switch k.String() {
	case "up", "k":
		m.menuCursor--
		if m.menuCursor < 0 {
			m.menuCursor = len(entries) - 1
		}
	case "down", "j":
		m.menuCursor++
		if m.menuCursor >= len(entries) {
			m.menuCursor = 0
		}
	case "left", "h":
		m.menuIndex = (m.menuIndex - 1 + len(menus)) % len(menus)
		m.menuCursor = 0
	case "right", "l", "tab":
		m.menuIndex = (m.menuIndex + 1) % len(menus)
		m.menuCursor = 0
	case "enter":
		m.menuOpen = false
		return m.handleMenuSelection()
	case "esc", "q", "m", "alt", "alt+m":
		m.menuOpen = false
	default:
		if k.Alt {
			m.menuOpen = false
		}
	}
	return m, nil
}

func (m *tuiModel) handleMenuSelection() (tea.Model, tea.Cmd) {
	entries := m.activeMenuEntries()
	if m.menuCursor < 0 || m.menuCursor >= len(entries) {
		return m, nil
	}
	return entries[m.menuCursor].run(m)
}
