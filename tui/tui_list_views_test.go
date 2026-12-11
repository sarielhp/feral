package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
)

// listViewModel is a two-message list in a temp configuration directory,
// the way the TUI is started: m.cfg set, the remembered view loaded from
// it. One message is read with no attachment and no thread, so a resolved
// non-classic view has empty columns to hide.
func listViewModel(t *testing.T, dir string) *tuiModel {
	t.Helper()
	m := newTuiModel(nil, "INBOX", nil)
	m.cfg = &cfg_g.Config{}
	m.cfg.ConfigDir = dir
	m.width, m.height = 80, 24
	at := time.Date(2026, 11, 19, 9, 5, 0, 0, time.UTC)
	// Distinct times: equal times leave the threaded sort to whichever
	// order the thread builder handed it the roots in.
	m.rawEmails = []email.Email{
		{ID: "e0", Subject: "first subject here", FromRaw: "jane.doe@example.com", FormattedDate: "11/19/26", EmailDate: at, IsRead: true},
		{ID: "e1", Subject: "second subject here", FromRaw: "Bob <bob@example.com>", FormattedDate: "11/19/26", EmailDate: at.Add(-time.Hour), IsRead: true},
	}
	m.rebuildVisibleEmails()
	m.selectedID = "e0"
	for i, e := range m.emails {
		if e.ID == "e0" {
			m.eIdx = i
		}
	}
	m.loadListViewState()
	return m
}

// altV is the key bubbletea reports for Alt+v or Alt+V: the rune with Alt
// set, the letter's case carrying the shift.
func altV(upper bool) tea.KeyMsg {
	r := 'v'
	if upper {
		r = 'V'
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: true}
}

// Alt+v cycles classic -> compact -> senders -> classic and Alt+V goes
// back, each time saying which view it is.
func TestListViewAltVCycles(t *testing.T) {
	if got := altV(false).String(); got != "alt+v" {
		t.Fatalf("Alt+v spells %q, want alt+v", got)
	}
	if got := altV(true).String(); got != "alt+V" {
		t.Fatalf("Alt+Shift+v spells %q, want alt+V", got)
	}
	m := listViewModel(t, t.TempDir())
	if m.currentListViewName() != "classic" {
		t.Fatalf("starts in %q, want classic", m.currentListViewName())
	}
	steps := []struct {
		key  tea.KeyMsg
		want string
	}{
		{altV(false), "compact"},
		{altV(false), "senders"},
		{altV(false), "classic"},
		{altV(true), "senders"},
		{altV(true), "compact"},
		{altV(true), "classic"},
	}
	for _, s := range steps {
		m.Update(s.key)
		if got := m.currentListViewName(); got != s.want {
			t.Errorf("after %s: view %q, want %q", s.key.String(), got, s.want)
		}
		if want := "View: " + s.want; m.notice != want {
			t.Errorf("after %s: notice %q, want %q", s.key.String(), m.notice, want)
		}
	}
	// In the message view the same keys cycle: the selected row redraws in
	// the new view.
	m.mode = modeDetail
	m.Update(altV(false))
	if got := m.currentListViewName(); got != "compact" {
		t.Errorf("in a message, Alt+v: view %q, want compact", got)
	}
	_ = m.View()
	if plain := m.selectedRow.Plain(); !strings.Contains(plain, "jane.doe@…") {
		t.Errorf("message view's row after Alt+v = %q, want the short sender", plain)
	}
}

// Switching views remembers the choice in tui_state.json, a new model
// starts in it, and --dry-run writes nothing.
func TestListViewStateFile(t *testing.T) {
	dir := t.TempDir()
	m := listViewModel(t, dir)
	m.Update(altV(false)) // classic -> compact

	path := filepath.Join(dir, tuiStateFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state tuiState
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if state.Format != 1 || state.ListView != "compact" {
		t.Errorf("state file = %+v, want format 1 in compact", state)
	}

	fresh := listViewModel(t, dir)
	if got := fresh.currentListViewName(); got != "compact" {
		t.Errorf("a new model starts in %q, want the remembered compact", got)
	}
	if got := fresh.listView().Name; got != "compact" {
		t.Errorf("its resolved view is %q, want compact", got)
	}

	// --dry-run: the view changes on screen but nothing is written.
	dryDir := t.TempDir()
	dry := listViewModel(t, dryDir)
	dry.cfg.DryRun = true
	dry.Update(altV(false))
	if got := dry.currentListViewName(); got != "compact" {
		t.Errorf("dry-run view %q, want compact on screen", got)
	}
	if _, err := os.Stat(filepath.Join(dryDir, tuiStateFile)); !os.IsNotExist(err) {
		t.Errorf("dry-run wrote the state file (%v)", err)
	}
}

// A damaged state file, and one naming an unknown view, start classic
// rather than stopping the TUI.
func TestListViewDamagedStateStartsClassic(t *testing.T) {
	cases := map[string]string{
		"not json":        `{damaged`,
		"newer format":    `{"format": 99, "list_view": "compact"}`,
		"unknown view":    `{"format": 1, "list_view": "nope"}`,
		"negative format": `{"format": -1, "list_view": "compact"}`,
	}
	for name, content := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, tuiStateFile), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		m := listViewModel(t, dir)
		if got := m.currentListViewName(); got != "classic" {
			t.Errorf("%s: starts in %q, want classic", name, got)
		}
	}
}

// The View menu lists Next/Previous view and one entry per view, marked
// on the one in use; choosing an entry switches to it.
func TestListViewMenu(t *testing.T) {
	m := listViewModel(t, t.TempDir())
	m.menuIndex = idxOfMenu(m, "View")
	entries := m.activeMenuEntries()

	labels := map[string]menuEntry{}
	for _, e := range entries {
		labels[e.label] = e
	}
	next, ok := labels["Next view"]
	if !ok || next.hint != "Alt+v" {
		t.Errorf("Next view entry = %+v, want hint Alt+v", next)
	}
	prev, ok := labels["Previous view"]
	if !ok || prev.hint != "Alt+V" {
		t.Errorf("Previous view entry = %+v, want hint Alt+V", prev)
	}
	for _, want := range []string{"• classic", "  compact", "  senders"} {
		if _, ok := labels[want]; !ok {
			t.Errorf("View menu has no %q entry: %v", want, labels)
		}
	}

	// Choosing "  senders" switches, and the mark moves to it.
	entry := labels["  senders"]
	entry.run(m)
	if got := m.currentListViewName(); got != "senders" {
		t.Fatalf("choosing senders: view %q", got)
	}
	if want := "View: senders"; m.notice != want {
		t.Errorf("notice %q, want %q", m.notice, want)
	}
	found := false
	for _, e := range m.activeMenuEntries() {
		if e.label == "• senders" {
			found = true
		}
		if e.label == "• classic" {
			t.Error("classic is still marked current after switching to senders")
		}
	}
	if !found {
		t.Error("senders is not marked current after switching to it")
	}

	// Next view in the menu cycles the same way the key does.
	labels = map[string]menuEntry{}
	for _, e := range m.activeMenuEntries() {
		labels[e.label] = e
	}
	labels["Next view"].run(m)
	if got := m.currentListViewName(); got != "classic" {
		t.Errorf("menu Next view from senders: %q, want classic", got)
	}
}

func idxOfMenu(m *tuiModel, title string) int {
	for i, menu := range m.topMenus() {
		if menu.title == title {
			return i
		}
	}
	return -1
}

// At 80x24 every drawn line fits the width in each view, classic's
// resolved columns included.
func TestListViewFitsAt80x24(t *testing.T) {
	m := listViewModel(t, t.TempDir())
	for _, view := range []string{"classic", "compact", "senders"} {
		m.listViewName = view
		if got, want := m.indexHeaderWidth(80), m.listView().HeaderWidth(80); got != want {
			t.Errorf("%s: indexHeaderWidth(80) = %d, want the view's header %d", view, got, want)
		}
		for _, line := range strings.Split(m.View(), "\n") {
			plain := stripANSI(line)
			if terminal.Cells(plain) > 80 {
				t.Errorf("%s at 80: a line of %d cells: %q", view, terminal.Cells(plain), plain)
			}
		}
	}
}
