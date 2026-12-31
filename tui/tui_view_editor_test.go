package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"
)

// viewEditorSeededModel is a listViewModel whose temp config directory
// holds a real config.json (one account, the given user views), saved
// through cfg_g.SaveConfigFile as a run's config would be -- so an
// editor save resolves and rewrites that file.
func viewEditorSeededModel(t *testing.T, views []cfg_g.ListView) (*tuiModel, string) {
	t.Helper()
	dir := t.TempDir()
	accounts := []cfg_acc.AccountConfig{{Name: "test", Type: "gmail", Username: "owner@example.com"}}
	fc := &cfg_g.FileConfig{Accounts: &accounts, ListViews: cloneListViews(views)}
	if err := cfg_g.SaveConfigFile(filepath.Join(dir, "config.json"), fc); err != nil {
		t.Fatal(err)
	}
	m := listViewModelWithViews(t, dir, views)
	m.cfg.Accounts = accounts
	return m, dir
}

// editorPress sends keys by the names fsmKey spells them.
func editorPress(m *tuiModel, keys ...string) {
	for _, k := range keys {
		m.Update(fsmKey(k))
	}
}

// editorType types s into the editor's name prompt.
func editorType(m *tuiModel, s string) {
	for _, r := range s {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

// editorKindsOf are cols' kinds, in order.
func editorKindsOf(cols []cfg_g.ListViewColumn) []string {
	kinds := make([]string, 0, len(cols))
	for _, c := range cols {
		kinds = append(kinds, c.Kind)
	}
	return kinds
}

func readFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func loadSavedViews(t *testing.T, dir string) []cfg_g.ListView {
	t.Helper()
	fc, err := cfg_g.LoadConfigFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	return fc.ListViews
}

// Ctrl+V opens the editor on the current view, and Esc restores that
// view having written neither config.json nor tui_state.json.
func TestViewEditorOpensAndEscRestores(t *testing.T) {
	m, dir := viewEditorSeededModel(t, []cfg_g.ListView{triageView()})
	m.listViewName = "triage"
	if err := writeTuiStateView(dir, "triage"); err != nil {
		t.Fatal(err)
	}
	stateBefore := readFileBytes(t, filepath.Join(dir, tuiStateFile))
	configBefore := readFileBytes(t, filepath.Join(dir, "config.json"))

	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if m.viewEditor == nil {
		t.Fatal("ctrl+v did not open the editor")
	}
	if got := m.keyScreen(); got != scrViewEditor {
		t.Fatalf("screen %q, want %q", got, scrViewEditor)
	}
	if m.viewEditor.name != "triage" || m.viewEditor.original != "triage" {
		t.Fatalf("editor on %q (opened from %q), want triage", m.viewEditor.name, m.viewEditor.original)
	}
	// The cursor starts on the sender row: down is size, Space turns it on.
	editorPress(m, "down", " ")
	if _, ok := m.viewEditor.editorColumn(render.ColSize); !ok {
		t.Fatal("size did not switch on behind the dialog")
	}

	editorPress(m, "esc")
	if m.viewEditor != nil {
		t.Fatal("Esc did not close the editor")
	}
	if got := m.currentListViewName(); got != "triage" {
		t.Errorf("after Esc the view is %q, want the restored triage", got)
	}
	if data := readFileBytes(t, filepath.Join(dir, tuiStateFile)); string(data) != string(stateBefore) {
		t.Errorf("Esc rewrote tui_state.json: %s", data)
	}
	if data := readFileBytes(t, filepath.Join(dir, "config.json")); string(data) != string(configBefore) {
		t.Error("Esc rewrote config.json")
	}

	// From the message view the same key opens it, over the message's
	// list row.
	m.mode = modeDetail
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if m.viewEditor == nil {
		t.Fatal("ctrl+v in a message did not open the editor")
	}
	editorPress(m, "esc")
	if m.mode != modeDetail {
		t.Error("closing the editor left the message view")
	}
}

// On a built-in view a change key shows the built-in notice and
// changes nothing; n makes a copy under the first free name, with the
// built-in's columns, unsaved until Enter.
func TestViewEditorBuiltinNoticeAndCopy(t *testing.T) {
	m, _ := viewEditorSeededModel(t, nil)
	m.listViewName = "compact"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	e := m.viewEditor
	if e == nil || e.name != "compact" {
		t.Fatalf("editor = %+v, want compact open", e)
	}
	compact, _ := render.BuiltinView("compact")
	wantCols := builtinAsListView(compact).Columns

	editorPress(m, " ") // Space on the sender row
	if !strings.Contains(e.note, "compact is built in: n makes a copy to edit") {
		t.Fatalf("note %q, want the built-in notice", e.note)
	}
	if m.notice != e.note {
		t.Errorf("screen notice %q, want %q", m.notice, e.note)
	}
	editorPress(m, "r")
	if e.prompt != viewEditorPromptNone {
		t.Fatal("r opened a rename prompt on a built-in")
	}
	if got := editorKindsOf(e.currentColumns()); strings.Join(got, ",") != strings.Join(editorKindsOf(wantCols), ",") {
		t.Fatalf("columns after the refused changes %v, want compact's %v", got, editorKindsOf(wantCols))
	}

	editorPress(m, "n")
	if e.prompt != viewEditorPromptNew || e.promptText != "compact-2" {
		t.Fatalf("new prompt = %d/%q, want compact-2 prefilled", e.prompt, e.promptText)
	}
	editorPress(m, "enter")
	if e.prompt != viewEditorPromptNone || e.name != "compact-2" {
		t.Fatalf("after Enter: prompt %d, editing %q, want compact-2", e.prompt, e.name)
	}
	got := e.currentColumns()
	if len(got) != len(wantCols) {
		t.Fatalf("compact-2 has %d columns, want compact's %d", len(got), len(wantCols))
	}
	for i := range wantCols {
		if got[i].Kind != wantCols[i].Kind || got[i].Width != wantCols[i].Width || got[i].Form != wantCols[i].Form {
			t.Errorf("compact-2 column %d = %+v, want compact's %+v", i, got[i], wantCols[i])
		}
	}
	if len(m.cfg.ListViews) != 0 {
		t.Error("the copy reached the session config before Enter saved it")
	}
	editorPress(m, "esc")
	if got := m.currentListViewName(); got != "compact" {
		t.Errorf("after Esc the view is %q, want compact restored", got)
	}
}

// Toggling, widening and the sender form show in the list behind the
// dialog (m.View()) before anything is saved.
func TestViewEditorLivePreviewEdits(t *testing.T) {
	m, _ := viewEditorSeededModel(t, nil)
	m.listViewName = "compact"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	editorPress(m, "n", "enter") // compact-2: a copy of compact that can be edited
	e := m.viewEditor
	if e.name != "compact-2" {
		t.Fatalf("editing %q, want the compact-2 copy", e.name)
	}

	headerBefore := m.indexHeaderWidth(80)
	for range 3 {
		editorPress(m, "right")
	}
	col, ok := e.editorColumn(render.ColSender)
	if !ok || col.Width != 17 {
		t.Fatalf("sender = %+v (present %v), want width 17 after +3", col, ok)
	}
	if got := m.indexHeaderWidth(80); got != headerBefore+3 {
		t.Errorf("header at 80 = %d, want %d (the +3 live behind the dialog)", got, headerBefore+3)
	}

	editorPress(m, "f") // short -> address
	if col, _ := e.editorColumn(render.ColSender); col.Form != "address" {
		t.Fatalf("sender form %q, want address", col.Form)
	}
	// At width 17 the address form truncates to "jane.doe@example…",
	// where the short form it replaced showed only "jane.doe@…".
	screen := stripANSI(m.View())
	if !strings.Contains(screen, "jane.doe@example…") || strings.Contains(screen, "jane.doe@…") {
		t.Errorf("the list behind does not show the address form:\n%s", screen)
	}

	editorPress(m, "down", " ") // size on
	if _, ok := e.editorColumn(render.ColSize); !ok {
		t.Fatal("size did not switch on")
	}
	if got := m.indexHeaderWidth(80); got != headerBefore+3+8 {
		t.Errorf("header with size on = %d, want %d", got, headerBefore+3+8)
	}
	editorPress(m, "esc")
}

// A width stops at its kind's bounds, and the subject cannot be
// switched off.
func TestViewEditorWidthBoundsAndSubject(t *testing.T) {
	m, _ := viewEditorSeededModel(t, []cfg_g.ListView{triageView()})
	m.listViewName = "triage"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	e := m.viewEditor

	for range 40 {
		editorPress(m, "right")
	}
	if col, _ := e.editorColumn(render.ColSender); col.Width != 40 {
		t.Fatalf("sender width %d pressing right past the top, want the max 40", col.Width)
	}
	for range 50 {
		editorPress(m, "left")
	}
	if col, _ := e.editorColumn(render.ColSender); col.Width != 8 {
		t.Fatalf("sender width %d pressing left past the bottom, want the min 8", col.Width)
	}

	editorPress(m, "down", "down", " ") // size, then subject: Space
	if e.note != "The subject is always shown" {
		t.Fatalf("note %q, want the subject notice", e.note)
	}
	if _, ok := e.editorColumn(render.ColSubject); !ok {
		t.Fatal("the subject was switched off")
	}
	editorPress(m, "esc")
}

// Enter saves through cfg_g.SaveConfigFile: config.json now holds the
// edited view (a switched-on column inserted canonically), clean
// under CheckListViews, tui_state.json names it, and a new model
// starts in it.
func TestViewEditorEnterSaves(t *testing.T) {
	m, dir := viewEditorSeededModel(t, []cfg_g.ListView{triageView()})
	m.listViewName = "triage"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})

	editorPress(m, "down", " ")                          // size on, before the subject
	editorPress(m, "up", "right", "right", "right", "f") // sender 12 -> 15, short -> address
	editorPress(m, "enter")

	if m.viewEditor != nil {
		t.Fatal("the editor stayed open after a save")
	}
	if m.notice != "Saved views" || m.noticeKind != noticeDone {
		t.Errorf("notice %q (kind %v), want Saved views (done)", m.notice, m.noticeKind)
	}
	views := loadSavedViews(t, dir)
	if len(views) != 1 || views[0].Name != "triage" {
		t.Fatalf("saved views %+v, want the one triage", views)
	}
	got := editorKindsOf(views[0].Columns)
	want := []string{"flags", "date", "sender", "size", "subject"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("saved columns %v, want %v", got, want)
	}
	sender := views[0].Columns[2]
	if sender.Width != 15 || sender.Form != "address" {
		t.Errorf("saved sender %+v, want width 15 in address form", sender)
	}
	if warnings := cfg_g.CheckListViews(views); len(warnings) != 0 {
		t.Errorf("saved views warn: %v", warnings)
	}
	// The in-memory config carries the save, and the remembered view.
	if len(m.cfg.ListViews) != 1 || m.cfg.ListViews[0].Columns[2].Width != 15 {
		t.Errorf("session views = %+v, want the saved triage", m.cfg.ListViews)
	}
	state := readFileBytes(t, filepath.Join(dir, tuiStateFile))
	if !strings.Contains(string(state), `"list_view":"triage"`) {
		t.Errorf("tui_state.json = %s, want it naming triage", state)
	}
	fresh := listViewModel(t, dir)
	fresh.cfg.ListViews = views
	fresh.loadListViewState()
	if got := fresh.currentListViewName(); got != "triage" {
		t.Errorf("a new model starts in %q, want the saved triage", got)
	}
}

// A rename saved, then a delete saved on the next opening: config.json
// reflects both, one save at a time.
func TestViewEditorRenameAndDeleteSave(t *testing.T) {
	wide := cfg_g.ListView{Name: "wide", Columns: []cfg_g.ListViewColumn{{Kind: "sender", Width: 20}, {Kind: "subject"}}}
	m, dir := viewEditorSeededModel(t, []cfg_g.ListView{triageView(), wide})
	m.listViewName = "triage"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})

	editorPress(m, "r")
	if m.viewEditor.promptText != "triage" {
		t.Fatalf("rename prefill %q, want triage", m.viewEditor.promptText)
	}
	editorPress(m, "ctrl+u")
	editorType(m, "inbox-zero")
	editorPress(m, "enter") // the prompt: renames, still unsaved
	if got := m.viewEditor.name; got != "inbox-zero" {
		t.Fatalf("editing %q after the rename prompt, want inbox-zero", got)
	}
	if views := loadSavedViews(t, dir); len(views) != 2 || views[0].Name != "triage" {
		t.Fatalf("the rename reached config.json before Enter: %+v", views)
	}
	editorPress(m, "enter") // save the rename
	views := loadSavedViews(t, dir)
	if len(views) != 2 || views[0].Name != "inbox-zero" || views[1].Name != "wide" {
		t.Fatalf("after saving the rename: %+v", views)
	}

	// Reopen on the renamed view, switch to wide, delete it.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	editorPress(m, "alt+v") // inbox-zero -> wide, nothing unsaved
	if got := m.viewEditor.name; got != "wide" {
		t.Fatalf("editing %q, want wide", got)
	}
	editorPress(m, "d")
	if screen := stripANSI(m.View()); !strings.Contains(screen, "Delete view wide?") ||
		!strings.Contains(screen, "y: yes · n/Esc: no") {
		t.Errorf("no delete confirmation:\n%s", screen)
	}
	editorPress(m, "y")
	if got := m.viewEditor.name; got != "classic" {
		t.Fatalf("after deleting wide, editing %q, want classic", got)
	}
	editorPress(m, "enter")
	views = loadSavedViews(t, dir)
	if len(views) != 1 || views[0].Name != "inbox-zero" {
		t.Fatalf("after saving the delete: %+v, want only inbox-zero", views)
	}
	if got := m.currentListViewName(); got != "classic" {
		t.Errorf("the view in use after the delete save is %q, want classic", got)
	}
}

// The name prompt refuses a built-in name, an ill-formed name and a
// taken one (ignoring case), keeping the prompt open with the reason.
func TestViewEditorNamePromptRefusals(t *testing.T) {
	m, _ := viewEditorSeededModel(t, []cfg_g.ListView{triageView()})
	m.listViewName = "triage"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	e := m.viewEditor

	refusals := []struct{ name, want string }{
		{"classic", "built-in"},
		{"bad name", "letters, digits"},
		{"TRIAGE", "already taken"},
	}
	editorPress(m, "n")
	for _, r := range refusals {
		editorPress(m, "ctrl+u")
		editorType(m, r.name)
		editorPress(m, "enter")
		if e.prompt != viewEditorPromptNew {
			t.Fatalf("%q closed the prompt, want it kept open", r.name)
		}
		if !strings.Contains(e.promptErr, r.want) {
			t.Errorf("%q: reason %q, want it to say %q", r.name, e.promptErr, r.want)
		}
	}
	editorPress(m, "esc")
	if e.prompt != viewEditorPromptNone {
		t.Fatal("Esc did not cancel the name prompt")
	}
	if e.name != "triage" {
		t.Errorf("editing %q after cancelling the prompt, want triage", e.name)
	}
	editorPress(m, "esc")
}

// Unsaved edits and Alt+v ask in the bottom line; n keeps editing
// with the edits, y switches and the edits are gone.
func TestViewEditorDiscardPrompt(t *testing.T) {
	wide := cfg_g.ListView{Name: "wide", Columns: []cfg_g.ListViewColumn{{Kind: "sender", Width: 20}, {Kind: "subject"}}}
	m, _ := viewEditorSeededModel(t, []cfg_g.ListView{triageView(), wide})
	m.listViewName = "triage"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	e := m.viewEditor

	editorPress(m, "down", " ") // size on: an unsaved edit
	editorPress(m, "alt+v")
	if e.confirm != viewEditorConfirmDiscard {
		t.Fatal("Alt+v with unsaved edits did not ask to discard them")
	}
	if screen := stripANSI(m.View()); !strings.Contains(screen, "Discard changes to triage?") ||
		!strings.Contains(screen, "y: yes · n/Esc: no") {
		t.Errorf("no discard question:\n%s", screen)
	}
	editorPress(m, "n")
	if e.confirm != viewEditorConfirmNone || e.name != "triage" {
		t.Fatalf("after n: confirm %d on %q, want still editing triage", e.confirm, e.name)
	}
	if _, ok := e.editorColumn(render.ColSize); !ok {
		t.Fatal("n discarded the edit it was asked about")
	}

	editorPress(m, "alt+v", "y")
	if got := e.name; got != "wide" {
		t.Fatalf("after y, editing %q, want wide", got)
	}
	editorPress(m, "alt+V") // back to triage: the edit must be reverted
	if e.name != "triage" {
		t.Fatalf("editing %q, want triage", e.name)
	}
	if _, ok := e.editorColumn(render.ColSize); ok {
		t.Fatal("the discarded size column is back on triage")
	}
	editorPress(m, "esc")
}

// Under --dry-run Enter writes nothing, shows the simulated notice
// and restores the view in use.
func TestViewEditorDryRun(t *testing.T) {
	m, dir := viewEditorSeededModel(t, []cfg_g.ListView{triageView()})
	m.listViewName = "triage"
	m.cfg.DryRun = true
	before := readFileBytes(t, filepath.Join(dir, "config.json"))

	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	editorPress(m, "down", " ", "enter")

	if m.viewEditor != nil {
		t.Fatal("the editor stayed open after a simulated save")
	}
	if m.notice != "Simulated: would save views -- nothing changed" || m.noticeKind != noticeSimulated {
		t.Errorf("notice %q (kind %v), want the simulated save notice", m.notice, m.noticeKind)
	}
	if got := m.currentListViewName(); got != "triage" {
		t.Errorf("the view in use is %q, want triage restored", got)
	}
	if data := readFileBytes(t, filepath.Join(dir, "config.json")); string(data) != string(before) {
		t.Error("--dry-run rewrote config.json")
	}
	if len(m.cfg.ListViews) != 1 || len(m.cfg.ListViews[0].Columns) != 4 {
		t.Errorf("session views changed under --dry-run: %+v", m.cfg.ListViews)
	}
}

// At 60x20 and 120x40 the editor's every line fits the width and the
// screen keeps exactly its height in lines, prompt open included.
func TestViewEditorFits(t *testing.T) {
	for _, size := range []struct{ w, h int }{{60, 20}, {120, 40}} {
		m, _ := viewEditorSeededModel(t, []cfg_g.ListView{triageView()})
		m.width, m.height = size.w, size.h
		m.listViewName = "triage"
		m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
		for _, prompt := range []bool{false, true} {
			if prompt {
				editorPress(m, "n")
			}
			lines := strings.Split(m.View(), "\n")
			if len(lines) != size.h {
				t.Errorf("%dx%d: %d lines, want exactly %d", size.w, size.h, len(lines), size.h)
			}
			for _, line := range lines {
				if cells := terminal.Cells(stripANSI(line)); cells > size.w {
					t.Errorf("%dx%d: a line of %d cells: %q", size.w, size.h, cells, stripANSI(line))
				}
			}
		}
	}
}

// A hand-edited column order is kept when saved, and a column
// switched on goes in before the first present column that comes
// later canonically.
func TestViewEditorKeepsHandEditedOrder(t *testing.T) {
	odd := cfg_g.ListView{Name: "odd", Columns: []cfg_g.ListViewColumn{
		{Kind: "subject"}, {Kind: "sender", Width: 12}, {Kind: "date", Width: 6},
	}}
	m, dir := viewEditorSeededModel(t, []cfg_g.ListView{odd})
	m.listViewName = "odd"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})

	// Cursor to number (sender row is the start: up five, wrapping is
	// not involved), then Space switches it on.
	for range 5 {
		editorPress(m, "up")
	}
	editorPress(m, " ")
	editorPress(m, "enter")

	views := loadSavedViews(t, dir)
	if len(views) != 1 {
		t.Fatalf("saved views %+v, want the one odd", views)
	}
	got := editorKindsOf(views[0].Columns)
	// number lands before subject, the first present column later
	// than it canonically; sender-before-date is kept as written.
	want := []string{"number", "subject", "sender", "date"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("saved columns %v, want %v", got, want)
	}
}

// The View menu carries Edit views… after the view names, hinted
// Ctrl+V, and choosing it opens the editor.
func TestViewEditorMenuEntry(t *testing.T) {
	m, _ := viewEditorSeededModel(t, nil)
	m.menuIndex = idxOfMenu(m, "View")
	entries := m.activeMenuEntries()
	editAt, sendersAt := -1, -1
	for i, e := range entries {
		switch {
		case e.label == "Edit views…":
			editAt = i
			if e.hint != "Ctrl+V" {
				t.Errorf("Edit views hint %q, want Ctrl+V", e.hint)
			}
		case e.label == "  senders":
			sendersAt = i
		}
	}
	if editAt < 0 {
		t.Fatalf("the View menu has no Edit views… entry: %+v", entries)
	}
	if sendersAt < 0 || editAt < sendersAt {
		t.Errorf("Edit views… at %d, after the names at %d, want it after them", editAt, sendersAt)
	}
	entries[editAt].run(m)
	if m.viewEditor == nil || m.keyScreen() != scrViewEditor {
		t.Fatal("choosing Edit views… did not open the editor")
	}
}

// classic never hides a column, so its editor rows do not say they hide
// when empty; the other views' do.
func TestViewEditor_HiddenWhenEmptyNoteOnlyOffClassic(t *testing.T) {
	e := &viewEditorState{name: "classic"}
	if got := e.viewEditorColumnExtra(render.ColFlags); got != "" {
		t.Errorf("classic flags note %q, want none", got)
	}
	e.name = "compact"
	if got := e.viewEditorColumnExtra(render.ColFlags); got != "(hidden when empty)" {
		t.Errorf("compact flags note %q", got)
	}
}
