package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sarielhp/feral/terminal"
)

// The help overlay is a tree: the screen opens the section that describes it,
// the section menu is one step back, and no page is ever taller than its
// screen — every rung of every screen size.

func helpModel(t *testing.T) *tuiModel {
	t.Helper()
	m := newTuiModel(nil, "", nil)
	m.width, m.height = 80, 40
	return m
}

func TestHelp_OpensTheScreenOwnSection(t *testing.T) {
	cases := []struct {
		name  string
		mode  int
		open  func(*tuiModel)
		turns string
	}{
		{"compose", modeCompose, func(m *tuiModel) {
			m.mode = modeCompose
			m.compose = &composeState{}
		}, "Compose"},
		{"detail", modeDetail, func(m *tuiModel) { m.mode = modeDetail }, "Reading"},
		{"index", modeIndex, func(*tuiModel) {}, "Messages"},
	}
	for _, tc := range cases {
		m := helpModel(t)
		tc.open(m)
		model, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
		m = model.(*tuiModel)
		if !m.showHelp {
			t.Fatalf("%s: '?' did not open help", tc.name)
		}
		view := m.View()
		if !strings.Contains(view, "⚡ "+tc.turns+" — keybindings") {
			t.Errorf("%s: help opened the wrong page:\n%s", tc.name, view)
		}
	}
}

// ← steps back from a screen to the topics menu, and Enter on a menu row —
// or its number — opens the screen again. Esc on a browsed screen closes
// help outright.
func TestHelp_MenuNavigation(t *testing.T) {
	m := helpModel(t)
	press(m, "?") // the index screen opens the Messages screen
	if m.helpDirect != true {
		t.Fatal("the contextual screen is not marked as direct")
	}
	press(m, "left")
	if m.showHelp != true || m.helpSection != -1 {
		t.Fatalf("screen did not step back to the menu: help %v section %v", m.showHelp, m.helpSection)
	}
	if !strings.Contains(m.View(), "HELP — topics") {
		t.Fatal("the topics menu is not drawn")
	}
	press(m, "enter") // cursor starts on Messages
	if m.helpSection != sectionIndex("Messages") {
		t.Fatalf("menu opened section %d", m.helpSection)
	}
	press(m, "left")
	press(m, "down")
	press(m, "enter")
	if m.helpSection != sectionIndex("Reading") {
		t.Fatalf("cursor move + open landed on %d", m.helpSection)
	}

	press(m, "esc") // Esc on a browsed screen closes help
	if m.showHelp {
		t.Fatal("esc on a browsed screen did not close help")
	}
	press(m, "?")
	press(m, "left") // the menu
	press(m, "3")    // digits jump from the menu
	if m.helpSection != sectionIndex("Compose") {
		t.Fatalf("digit jumped to %d", m.helpSection)
	}
	press(m, "esc")
	if m.showHelp {
		t.Fatal("esc on the Compose screen did not close help")
	}
	press(m, "?")
	press(m, "left") // the menu
	press(m, "q")    // q closes from the menu
	if m.showHelp {
		t.Fatal("q did not close help")
	}
}

func TestHelp_HandFCloseAnywhere(t *testing.T) {
	m := helpModel(t)
	m.mode = modeDetail
	press(m, "h")
	if !m.showHelp {
		t.Fatal("h did not open help")
	}
	press(m, "h")
	if m.showHelp {
		t.Fatal("h did not close help from its page")
	}
	press(m, "h")
	press(m, "esc") // direct page: esc closes
	if m.showHelp {
		t.Fatal("esc did not close the direct page")
	}
}

// The overlay never exceeds the screen, at any of the tree's rungs.
func TestHelp_NeverExceedsTheScreen(t *testing.T) {
	t.Parallel()
	for height := 6; height <= 60; height += 3 {
		t.Run(fmt.Sprintf("h=%d", height), func(t *testing.T) {
			t.Parallel()
			for width := 40; width <= 120; width += 20 {
				sweepHelpSizes(t, width, height)
			}
		})
	}
}

// sweepHelpSizes checks one terminal size: every screen and the menu.
func sweepHelpSizes(t *testing.T, width, height int) {
	t.Helper()
	for i := range helpScreens {
		m := helpModel(t)
		m.width, m.height = width, height
		m.showHelp = true
		m.helpSection = i
		lines := strings.Split(m.View(), "\n")
		if name := helpScreens[i].name; len(lines) > height {
			t.Errorf("%s at %dx%d: %d lines > %d", name, width, height, len(lines), height)
		}
		helpLinesFitWidth(t, helpScreens[i].name, width, height, lines)
	}
	m := helpModel(t)
	m.width, m.height = width, height
	m.showHelp = true
	m.helpSection = -1
	if lines := strings.Split(m.View(), "\n"); len(lines) > height {
		t.Errorf("menu at %dx%d: %d lines > %d", width, height, len(lines), height)
	}
}

func helpLinesFitWidth(t *testing.T, name string, width, height int, lines []string) {
	t.Helper()
	for _, line := range lines {
		if w := lipgloss.Width(line); w > width {
			t.Errorf("%s at %dx%d: line width %d > %d", name, width, height, w, width)
			break
		}
	}
}

// Scrolling reaches every key of a page taller than its screen: laid over the
// whole scroll range, the windows cover every row, so no key is unreachable.
func TestHelp_ScrollReachesEveryKey(t *testing.T) {
	m := helpModel(t)
	m.width, m.height = 80, 14
	press(m, "?") // Messages screen, taller than the screen
	bound := helpScrollBound(m)
	var descs []string
	for _, e := range m.helpEntries() {
		if e.screen == "Messages" {
			descs = append(descs, e.desc)
		}
	}
	if bound < 1 {
		t.Fatalf("no scroll bound on a tall screen: bound %d, %d keys", bound, len(descs))
	}
	body := helpBody(m, sectionIndex("Messages"), helpQuery{})
	rows := m.helpBodyRows()
	for _, desc := range descs {
		reached := false
		for s := 0; s <= bound && !reached; s++ {
			for _, line := range helpWindowLines(body, s, rows) {
				if strings.Contains(line, desc) {
					reached = true
				}
			}
		}
		if !reached {
			t.Errorf("scrolling never shows %q", desc)
		}
	}
}

// Every screen's contextual page names the keys the user came from: the
// alias browser is reachable from the index, the reader and compose, so all
// three pages name F6.
func TestHelp_DocumentsAliasesEverywhere(t *testing.T) {
	for _, mode := range []int{modeIndex, modeDetail, modeCompose} {
		m := helpModel(t)
		m.width, m.height = 100, 200 // tall enough that the screen is not windowed
		m.mode = mode
		if mode == modeCompose {
			m.compose = &composeState{}
		}
		helpMsg := renderHelp(m)
		if !strings.Contains(helpMsg, "F6") {
			t.Errorf("mode %d help does not name F6", mode)
		}
	}
}

// "~" searches this account's whole cache, not every account's: every
// help row for it must say so.
func TestHelp_FuzzySearchSaysThisAccount(t *testing.T) {
	m := helpModel(t)
	found := false
	for _, e := range m.helpEntries() {
		if e.action != "fuzzy_all" {
			continue
		}
		found = true
		if e.desc != "Fuzzy search (every cached folder, this account)" {
			t.Errorf("fuzzy_all entry on %s = %q, want cached-folder this-account wording", e.screen, e.desc)
		}
	}
	if !found {
		t.Fatal("no fuzzy_all help entry")
	}
}

// At narrow widths the help footer drops whole hints from the end
// instead of cutting a word in half ("…/: sea…" for "search").
func TestHelp_FooterDropsWholeHintsAtNarrowWidths(t *testing.T) {
	for _, width := range []int{60, 80} {
		m := helpModel(t)
		m.width, m.height = width, 40
		m.showHelp = true
		m.helpSection = sectionIndex("Messages")
		view := stripANSI(m.View())
		if strings.Contains(view, "sea…") || strings.Contains(view, "Es…") {
			t.Errorf("width %d: help footer cuts a hint mid-word:\n%s", width, view)
			continue
		}
		found := false
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, "↑/↓: move") {
				found = true
				if strings.HasSuffix(strings.TrimSpace(line), "…") {
					t.Errorf("width %d: footer hint line ends in an ellipsis: %q", width, line)
				}
			}
		}
		if !found {
			t.Errorf("width %d: no help footer line:\n%s", width, view)
		}
	}
}

// At narrow widths the help footer keeps its exit hint longest, dropping
// the other whole hints before it.
func TestHelp_ExitHintsSurviveNarrowWidths(t *testing.T) {
	cases := []struct {
		name  string
		hints string
		exit  string
	}{
		{"menu", helpMenuHints(), "Esc: close"},
		{"page", helpPageHints(), "Esc: close"},
		{"search typing", helpSearchHints(helpQuery{typing: true}), "Esc: clear"},
		{"search results", helpSearchHints(helpQuery{}), "Esc: clear search"},
	}
	for _, tc := range cases {
		for _, width := range []int{40, 80} {
			inner := max(12, width-6)
			got := fitHelpHints(tc.hints, inner)
			if !strings.Contains(got, tc.exit) {
				t.Errorf("%s at %d: exit hint %q lost: %q", tc.name, width, tc.exit, got)
			}
			if strings.Contains(got, "…") {
				t.Errorf("%s at %d: a hint was cut: %q", tc.name, width, got)
			}
			if w := terminal.Cells(got); w > inner {
				t.Errorf("%s at %d: hints are %d cells, want at most %d: %q", tc.name, width, w, inner, got)
			}
		}
	}
}

// The contact section names the new-alias flow's keys.
func TestHelp_DocumentsTheAliasBrowser(t *testing.T) {
	m := helpModel(t)
	m.showHelp = true
	m.helpSection = sectionIndex("Contacts")
	helpMsg := renderHelp(m)
	for _, want := range []string{"F5", "F6", "Ctrl+n"} {
		if !strings.Contains(helpMsg, want) {
			t.Errorf("contacts help page lost %q:\n%s", want, helpMsg)
		}
	}
}
