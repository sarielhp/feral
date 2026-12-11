package tui

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/terminal"
)

// triageView is the user view of plans/list_views.md's example.
func triageView() cfg_g.ListView {
	return cfg_g.ListView{Name: "triage", Columns: []cfg_g.ListViewColumn{
		{Kind: "flags"}, {Kind: "date", Width: 6}, {Kind: "sender", Width: 12, Form: "short"}, {Kind: "subject"},
	}}
}

// listViewModelWithViews is listViewModel with the session config's user
// views set, the remembered view then loaded against them.
func listViewModelWithViews(t *testing.T, dir string, views []cfg_g.ListView) *tuiModel {
	t.Helper()
	m := listViewModel(t, dir)
	m.cfg.ListViews = views
	m.listViewName = "classic"
	m.loadListViewState()
	return m
}

// Alt+v reaches a user view after the built-ins, and Alt+V wraps back to
// it from classic.
func TestUserListViewAltVCyclesAfterBuiltins(t *testing.T) {
	m := listViewModelWithViews(t, t.TempDir(), []cfg_g.ListView{triageView()})
	if got := m.currentListViewName(); got != "classic" {
		t.Fatalf("starts in %q, want classic", got)
	}
	steps := []struct {
		key  bool // upper: Alt+V
		want string
	}{
		{false, "compact"},
		{false, "senders"},
		{false, "triage"},
		{false, "classic"},
		{true, "triage"},
		{true, "senders"},
	}
	for _, s := range steps {
		m.Update(altV(s.key))
		if got := m.currentListViewName(); got != s.want {
			t.Errorf("Alt+v(upper=%v): view %q, want %q", s.key, got, s.want)
		}
		if want := "View: " + s.want; m.notice != want {
			t.Errorf("Alt+v(upper=%v): notice %q, want %q", s.key, m.notice, want)
		}
	}
	if got := m.listView().Name; got != "senders" {
		t.Errorf("resolved view %q, want senders", got)
	}
}

// viewMenuLabels are the View menu's entries by label, the menu opened.
func viewMenuLabels(m *tuiModel) map[string]menuEntry {
	m.menuIndex = idxOfMenu(m, "View")
	labels := map[string]menuEntry{}
	for _, e := range m.activeMenuEntries() {
		labels[e.label] = e
	}
	return labels
}

// The View menu lists user views after the built-ins, marks the one in
// use, and choosing one switches to it.
func TestUserListViewMenuListsAndMarks(t *testing.T) {
	m := listViewModelWithViews(t, t.TempDir(), []cfg_g.ListView{triageView()})
	labels := viewMenuLabels(m)
	for _, want := range []string{"• classic", "  compact", "  senders", "  triage"} {
		if _, ok := labels[want]; !ok {
			t.Errorf("View menu has no %q entry: %v", want, labels)
		}
	}
	labels["  triage"].run(m)
	if got := m.currentListViewName(); got != "triage" {
		t.Fatalf("choosing triage: view %q, want triage", got)
	}
	labels = viewMenuLabels(m)
	if _, ok := labels["• triage"]; !ok {
		t.Error("triage is not marked current after choosing it")
	}
	if _, ok := labels["• classic"]; ok {
		t.Error("classic is still marked current after switching to triage")
	}
	// The menu's Next view cycles through the user view too.
	labels["Next view"].run(m)
	if got := m.currentListViewName(); got != "classic" {
		t.Errorf("menu Next view from triage: %q, want classic", got)
	}
}

// The remembered view may name a user view, and a new model starts in it.
func TestUserListViewStateFileRestores(t *testing.T) {
	dir := t.TempDir()
	if err := writeTuiStateView(dir, "triage"); err != nil {
		t.Fatal(err)
	}
	m := listViewModelWithViews(t, dir, []cfg_g.ListView{triageView()})
	if got := m.currentListViewName(); got != "triage" {
		t.Fatalf("starts in %q, want the remembered triage", got)
	}
	if got := m.listView().Name; got != "triage" {
		t.Errorf("resolved view %q, want triage", got)
	}
}

// A remembered view that no longer exists -- deleted, or renamed on
// another machine whose views synced here -- starts classic.
func TestDeletedUserListViewStartsClassic(t *testing.T) {
	dir := t.TempDir()
	if err := writeTuiStateView(dir, "gone-view"); err != nil {
		t.Fatal(err)
	}
	m := listViewModelWithViews(t, dir, []cfg_g.ListView{triageView()})
	if got := m.currentListViewName(); got != "classic" {
		t.Errorf("starts in %q, want classic for the deleted gone-view", got)
	}
}

// A view problem at TUI start is logged to the diagnostics log, not
// drawn on the screen.
func TestListViewConfigWarningsGoToTheLog(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	m := listViewModel(t, t.TempDir())
	buf.Reset()
	m.cfg.ListViews = []cfg_g.ListView{{Name: "bad name", Columns: []cfg_g.ListViewColumn{{Kind: "subject"}}}}
	m.loadListViewState()
	if !strings.Contains(buf.String(), "bad name") {
		t.Errorf("diagnostics log has no view warning:\n%s", buf.String())
	}
	if strings.Contains(stripANSI(m.View()), "bad name") {
		t.Error("the view warning was drawn on the screen")
	}
}

// A user view with an unknown column and no subject still draws within
// width: the column is skipped, a subject is appended, and the list's
// subjects show.
func TestUserListViewBrokenColumnsStillDraw(t *testing.T) {
	views := []cfg_g.ListView{{Name: "broken", Columns: []cfg_g.ListViewColumn{
		{Kind: "bogus"}, {Kind: "sender", Width: 12},
	}}}
	m := listViewModelWithViews(t, t.TempDir(), views)
	m.switchListView("broken")
	if got := m.currentListViewName(); got != "broken" {
		t.Fatalf("view %q, want broken", got)
	}
	screen := stripANSI(m.View())
	for _, line := range strings.Split(screen, "\n") {
		if terminal.Cells(line) > 80 {
			t.Errorf("a line of %d cells at 80 columns: %q", terminal.Cells(line), line)
		}
	}
	if !strings.Contains(screen, "first subject here") {
		t.Errorf("the appended subject column shows no subject:\n%s", screen)
	}
}
