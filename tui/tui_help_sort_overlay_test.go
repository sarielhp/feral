package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// Help opened over the sort menu: confirming Delete in help search
// promises to delete the selected message ("d = Delete message --
// y to run on: ..."), so y must open delete's own confirm. It must
// not press "d" into the sort menu that is still open under help,
// where "d" sorts by date instead.
func TestHelpDeleteOverSortMenuOpensDeleteConfirm(t *testing.T) {
	m := twoMessageList(t)
	press(m, "o") // open the sort menu on the list
	if !m.sortMenuOpen {
		t.Fatal("sort menu did not open")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyF1}) // help over the sort menu
	if !m.showHelp {
		t.Fatal("F1 did not open help over the sort menu")
	}
	press(m, "/")
	typeText(m, "delete")
	press(m, "enter")
	if m.helpConfirm == nil {
		t.Fatal("Enter on Delete in help did not ask to confirm")
	}
	press(m, "y")
	if m.removeConfirm == nil {
		t.Fatalf("y on Delete did not open delete's confirm (sortOption=%v, sortMenuOpen=%v, emails=%d): the key went to the sort menu under help",
			m.sortOption, m.sortMenuOpen, len(m.emails))
	}
	if m.sortOption != SortThreads {
		t.Errorf("y on Delete changed the sort option to %v, want it unchanged", m.sortOption)
	}
}
