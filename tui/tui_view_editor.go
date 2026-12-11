package tui

import (
	"maps"
	"slices"
	"strings"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/tui/render"

	tea "github.com/charmbracelet/bubbletea"
)

// The list-view column editor (Ctrl+V, the edit_views action): a dialog
// over the dimmed, live list, where the list behind it is drawn with the
// view being edited (listView in tui_list_views.go), so every change is
// visible at once. Esc throws the edits away and restores the view in
// use; Enter saves every pending change -- column edits, a new view, a
// rename, a delete -- through cfg_g.SaveConfigFile under --read-only
// (a local config edit, like `account display-name`), and simulates
// under --dry-run. Built-in views cannot be changed, renamed or
// deleted: n copies one into a user view that can.
//
// The editor holds its own working list of the user views (views),
// never the session config's: nothing on disk or in cfg changes while
// it is open, which is what makes Esc a plain close-and-restore and
// the preview a pure override in listView. saved is that list as it
// was loaded, so the current view's unsaved edits can be told apart
// from its saved self (origin names it, "" for a view created here)
// and reverted when a view switch asks to discard them.

// viewEditorKinds are the column kinds the editor lists, in the
// canonical order rows are drawn in.
var viewEditorKinds = []render.ColumnKind{
	render.ColNumber, render.ColThread, render.ColFlags, render.ColIcons,
	render.ColDate, render.ColSender, render.ColSize, render.ColSubject,
}

// viewEditorPromptKind says which name prompt, if any, the editor's
// bottom line is showing.
type viewEditorPromptKind int

const (
	viewEditorPromptNone viewEditorPromptKind = iota
	viewEditorPromptNew
	viewEditorPromptRename
)

// viewEditorConfirmKind says which y/n question, if any, the editor's
// bottom line is asking.
type viewEditorConfirmKind int

const (
	viewEditorConfirmNone viewEditorConfirmKind = iota
	viewEditorConfirmDiscard
	viewEditorConfirmDelete
)

// viewEditorState is the open editor: the view being edited (name, a
// built-in's or a working user view's), the working and saved user
// views, and the dialog's own sub-states -- a name prompt, a y/n
// confirmation and a transient note (a built-in refusal, the subject
// rule) are mutually exclusive, and flagProblems in screen.go holds
// the editor to that.
type viewEditorState struct {
	original   string // the view in use when the editor opened
	name       string // the view being edited, in its defined spelling
	origin     string // name's name in saved ("" for a built-in or a new view)
	views      []cfg_g.ListView
	saved      []cfg_g.ListView
	cursor     int // a row of viewEditorKinds
	prompt     viewEditorPromptKind
	promptText string
	promptErr  string
	confirm    viewEditorConfirmKind
	discardTo  string // the view a confirmed discard switches to
	note       string
}

// viewEditorConfig is the session config a save goes through: this
// model's when it has one set, else the client's, as everywhere.
func (m *tuiModel) viewEditorConfig() *cfg_g.Config {
	if m.cfg != nil {
		return m.cfg
	}
	return m.Config()
}

// openViewEditor opens the editor on the view in use.
func (m *tuiModel) openViewEditor() (tea.Model, tea.Cmd) {
	if m.viewEditor != nil {
		return m, nil
	}
	views := cloneListViews(m.configListViews())
	e := &viewEditorState{
		original: m.currentListViewName(),
		views:    views,
		saved:    cloneListViews(views),
		cursor:   viewEditorKindRow(render.ColSender),
	}
	e.setCurrent(e.original)
	m.viewEditor = e
	m.detailVpDirty = true
	return m, nil
}

// closeViewEditor is the one way out of the editor state: the pointer
// goes, and with it the live preview -- the view in use is whatever
// listViewName says again (cancelViewEditor puts it back explicitly,
// a save sets it to the edited view first).
func (m *tuiModel) closeViewEditor() {
	m.viewEditor = nil
}

// cancelViewEditor closes the editor with nothing saved, restoring
// the view in use to what it was when the editor opened.
func (m *tuiModel) cancelViewEditor() (tea.Model, tea.Cmd) {
	if e := m.viewEditor; e != nil {
		m.listViewName = e.original
	}
	m.closeViewEditor()
	m.detailVpDirty = true
	return m, nil
}

// viewEditorKindRow is kind's row in the editor, or 0 for a kind with
// no row.
func viewEditorKindRow(kind render.ColumnKind) int {
	for i, k := range viewEditorKinds {
		if k == kind {
			return i
		}
	}
	return 0
}

// viewEditorKindIndex is kind's canonical place, for inserting a
// switched-on column: the first present column that comes later
// canonically is where it goes.
func viewEditorKindIndex(kind string) (int, bool) {
	for i, k := range viewEditorKinds {
		if string(k) == kind {
			return i, true
		}
	}
	return 0, false
}

// isBuiltinListView reports whether name is a built-in view's, matched
// ignoring case as view names are everywhere.
func isBuiltinListView(name string) bool {
	for _, v := range render.BuiltinViews() {
		if strings.EqualFold(v.Name, name) {
			return true
		}
	}
	return false
}

func (e *viewEditorState) isBuiltin() bool {
	return isBuiltinListView(e.name)
}

// definedName is name in the spelling its definition carries: a
// built-in's, else the working view's as written.
func (e *viewEditorState) definedName(name string) string {
	for _, v := range render.BuiltinViews() {
		if strings.EqualFold(v.Name, name) {
			return v.Name
		}
	}
	for _, v := range e.views {
		if strings.EqualFold(v.Name, name) {
			return v.Name
		}
	}
	return name
}

// setCurrent makes name the view being edited, remembering the name
// it had in the saved list (origin): "" for a built-in (nothing to
// save) and for a view created in this session (nothing saved yet).
func (e *viewEditorState) setCurrent(name string) {
	e.name = e.definedName(name)
	e.origin = ""
	if e.isBuiltin() {
		return
	}
	for _, v := range e.saved {
		if strings.EqualFold(v.Name, e.name) {
			e.origin = v.Name
			return
		}
	}
}

// viewNames is every view Alt+v cycles through in the editor: the
// built-ins, then the working user views in order.
func (e *viewEditorState) viewNames() []string {
	names := []string{}
	for _, v := range render.BuiltinViews() {
		names = append(names, v.Name)
	}
	for _, v := range e.views {
		if v.Name == "" || isBuiltinListView(v.Name) || hasViewName(names, v.Name) {
			continue
		}
		names = append(names, v.Name)
	}
	return names
}

func hasViewName(names []string, name string) bool {
	for _, n := range names {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

// pendingIndex and savedIndex are the working (resp. saved) view
// named name, matched ignoring case, or -1.
func (e *viewEditorState) pendingIndex(name string) int {
	return listViewsIndex(e.views, name)
}

func (e *viewEditorState) savedIndex(name string) int {
	return listViewsIndex(e.saved, name)
}

func listViewsIndex(views []cfg_g.ListView, name string) int {
	for i, v := range views {
		if strings.EqualFold(v.Name, name) {
			return i
		}
	}
	return -1
}

// builtinAsListView is a built-in render view as a config list view:
// the columns it is defined with, widths and sender form included.
func builtinAsListView(v render.View) cfg_g.ListView {
	cols := make([]cfg_g.ListViewColumn, 0, len(v.Columns))
	for _, c := range v.Columns {
		cols = append(cols, cfg_g.ListViewColumn{Kind: string(c.Kind), Width: c.Width, Form: c.Form})
	}
	return cfg_g.ListView{Name: v.Name, Columns: cols}
}

// currentColumns are the columns of the view being edited, as the
// editor edits them: a built-in's definition, or the working view's
// own slice (borrowed -- reads only through this).
func (e *viewEditorState) currentColumns() []cfg_g.ListViewColumn {
	if v, ok := render.BuiltinView(e.name); ok {
		return builtinAsListView(v).Columns
	}
	if i := e.pendingIndex(e.name); i >= 0 {
		return e.views[i].Columns
	}
	return nil
}

// previewView is the view being edited as it is drawn behind the
// dialog: the built-in itself, or the working user view resolved
// through render.ViewFromConfig, as the TUI resolves every view.
func (e *viewEditorState) previewView() (render.View, bool) {
	if v, ok := render.BuiltinView(e.name); ok {
		return v, true
	}
	if i := e.pendingIndex(e.name); i >= 0 {
		return render.ViewFromConfig(e.views[i]), true
	}
	return render.View{}, false
}

// cloneListViews copies views and each view's columns (and unknown-key
// maps), so the editor can edit its copy without touching the
// session config's list, saved or not.
func cloneListViews(views []cfg_g.ListView) []cfg_g.ListView {
	if views == nil {
		return nil
	}
	out := make([]cfg_g.ListView, len(views))
	for i, v := range views {
		copied := v
		copied.Columns = cloneListViewColumns(v.Columns)
		copied.Extra = maps.Clone(v.Extra)
		out[i] = copied
	}
	return out
}

func cloneListViewColumns(cols []cfg_g.ListViewColumn) []cfg_g.ListViewColumn {
	if cols == nil {
		return nil
	}
	out := make([]cfg_g.ListViewColumn, len(cols))
	for i, c := range cols {
		copied := c
		copied.Extra = maps.Clone(c.Extra)
		out[i] = copied
	}
	return out
}

// kViewEditor gives a key to whichever part of the dialog is showing:
// a name prompt takes every key as text, a confirmation takes y/n,
// and the column grid takes the rest.
func (m *tuiModel) kViewEditor(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	e := m.viewEditor
	if e == nil {
		return m, nil
	}
	switch {
	case e.prompt != viewEditorPromptNone:
		return m.kViewEditorPrompt(k)
	case e.confirm != viewEditorConfirmNone:
		return m.kViewEditorConfirm(k)
	}
	return m.kViewEditorMain(k)
}

// kViewEditorMain is the editor's own grid: move between columns,
// switch them, widen them, cycle the sender form, and the
// view-level keys (new, rename, delete, save, cancel, Alt+v).
func (m *tuiModel) kViewEditorMain(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	e := m.viewEditor
	if e == nil {
		return m, nil
	}
	e.note = ""
	if handled, _ := m.editorAltView(k); handled {
		return m, nil
	}
	if k.Type == tea.KeySpace {
		return m.editorToggleColumn()
	}
	switch k.String() {
	case "esc":
		return m.cancelViewEditor()
	case "up", "k":
		e.moveCursor(-1)
	case "down", "j":
		e.moveCursor(1)
	case " ", "space":
		return m.editorToggleColumn()
	case "left":
		return m.editorAdjustWidth(-1)
	case "right":
		return m.editorAdjustWidth(1)
	case "shift+left":
		return m.editorAdjustWidth(-5)
	case "shift+right":
		return m.editorAdjustWidth(5)
	case "f":
		return m.editorCycleForm()
	case "n":
		m.editorOpenNewPrompt()
		return m, nil
	case "r":
		return m.editorOpenRenamePrompt()
	case "d":
		return m.editorDeletePrompt()
	case "enter":
		return m.saveViewEditor()
	}
	return m, nil
}

func (e *viewEditorState) moveCursor(delta int) {
	n := len(viewEditorKinds)
	e.cursor = ((e.cursor+delta)%n + n) % n
}

func (m *tuiModel) editorCurrentKind() render.ColumnKind {
	return viewEditorKinds[m.viewEditor.cursor]
}

// editorBlockBuiltin refuses a change to a built-in view: it shows
// the notice in the dialog's bottom line (and as the screen notice)
// and reports blocked, so the caller changes nothing.
func (m *tuiModel) editorBlockBuiltin() (tea.Model, tea.Cmd, bool) {
	e := m.viewEditor
	if !e.isBuiltin() {
		return m, nil, false
	}
	text := e.name + " is built in: n makes a copy to edit"
	e.note = text
	return m, m.showInfoNotice(text), true
}

// editorToggleColumn switches the cursor's column on or off in the
// working view. The subject cannot be switched off. A column switched
// on goes in before the first present column that comes later
// canonically, so a hand-edited order is otherwise kept.
func (m *tuiModel) editorToggleColumn() (tea.Model, tea.Cmd) {
	if model, cmd, blocked := m.editorBlockBuiltin(); blocked {
		return model, cmd
	}
	e := m.viewEditor
	kind := m.editorCurrentKind()
	if kind == render.ColSubject && e.columnIndex(kind) >= 0 {
		e.note = "The subject is always shown"
		return m, m.showInfoNotice(e.note)
	}
	e.toggleColumn(kind)
	m.detailVpDirty = true
	return m, nil
}

func (e *viewEditorState) toggleColumn(kind render.ColumnKind) {
	i := e.pendingIndex(e.name)
	if i < 0 {
		return
	}
	cols := e.views[i].Columns
	for j, c := range cols {
		if c.Kind == string(kind) {
			e.views[i].Columns = slices.Delete(cols, j, j+1)
			return
		}
	}
	e.views[i].Columns = insertEditorColumn(cols, cfg_g.ListViewColumn{Kind: string(kind)})
}

// insertEditorColumn puts col before the first column that comes
// later canonically, or at the end when there is none.
func insertEditorColumn(cols []cfg_g.ListViewColumn, col cfg_g.ListViewColumn) []cfg_g.ListViewColumn {
	want, _ := viewEditorKindIndex(col.Kind)
	pos := len(cols)
	for i, c := range cols {
		if idx, ok := viewEditorKindIndex(c.Kind); ok && idx > want {
			pos = i
			break
		}
	}
	return slices.Insert(cols, pos, col)
}

// columnIndex is the cursor kind's column in the view being edited,
// or -1 when the view has none.
func (e *viewEditorState) columnIndex(kind render.ColumnKind) int {
	for i, c := range e.currentColumns() {
		if c.Kind == string(kind) {
			return i
		}
	}
	return -1
}

// editorAdjustWidth changes the cursor column's width by delta within
// its kind's range: at a bound, and for a fixed or absent column,
// nothing changes.
func (m *tuiModel) editorAdjustWidth(delta int) (tea.Model, tea.Cmd) {
	if model, cmd, blocked := m.editorBlockBuiltin(); blocked {
		return model, cmd
	}
	m.viewEditor.adjustColumnWidth(m.editorCurrentKind(), delta)
	m.detailVpDirty = true
	return m, nil
}

func (e *viewEditorState) adjustColumnWidth(kind render.ColumnKind, delta int) {
	rng, ok := cfg_g.ListViewColumnRangeFor(string(kind))
	if !ok || rng.Fixed || kind == render.ColSubject {
		return
	}
	i := e.pendingIndex(e.name)
	if i < 0 {
		return
	}
	for j := range e.views[i].Columns {
		col := &e.views[i].Columns[j]
		if col.Kind != string(kind) {
			continue
		}
		w := col.Width
		if w == 0 {
			w = rng.Def
		}
		col.Width = clampEditorWidth(w+delta, rng)
		return
	}
}

func clampEditorWidth(w int, rng cfg_g.ListViewColumnRange) int {
	if w < rng.Min {
		return rng.Min
	}
	if rng.Max > 0 && w > rng.Max {
		return rng.Max
	}
	return w
}

// editorCycleForm cycles the sender column's form: name, short,
// address, name.
func (m *tuiModel) editorCycleForm() (tea.Model, tea.Cmd) {
	if model, cmd, blocked := m.editorBlockBuiltin(); blocked {
		return model, cmd
	}
	m.viewEditor.cycleSenderForm()
	m.detailVpDirty = true
	return m, nil
}

func (e *viewEditorState) cycleSenderForm() {
	i := e.pendingIndex(e.name)
	if i < 0 {
		return
	}
	for j := range e.views[i].Columns {
		col := &e.views[i].Columns[j]
		if col.Kind != string(render.ColSender) {
			continue
		}
		switch col.Form {
		case "short":
			col.Form = "address"
		case "address":
			col.Form = "name"
		default:
			col.Form = "short"
		}
		return
	}
}

// editorAltView is Alt+v / Alt+V inside the editor: switch the view
// being edited, asking first when the current one has unsaved edits.
func (m *tuiModel) editorAltView(k tea.KeyMsg) (bool, tea.Cmd) {
	delta, ok := editorAltDelta(k)
	if !ok {
		return false, nil
	}
	m.editorSwitchView(delta)
	return true, nil
}

func editorAltDelta(k tea.KeyMsg) (int, bool) {
	switch k.String() {
	case "alt+v":
		return 1, true
	case "alt+V":
		return -1, true
	}
	if !k.Alt || len(k.Runes) != 1 {
		return 0, false
	}
	switch k.Runes[0] {
	case 'v':
		return 1, true
	case 'V':
		return -1, true
	}
	return 0, false
}

func (m *tuiModel) editorSwitchView(delta int) {
	e := m.viewEditor
	names := e.viewNames()
	idx := 0
	for i, name := range names {
		if strings.EqualFold(name, e.name) {
			idx = i
		}
	}
	target := names[(idx+delta+len(names))%len(names)]
	if e.currentDirty() {
		e.confirm = viewEditorConfirmDiscard
		e.discardTo = target
		return
	}
	e.setCurrent(target)
	m.detailVpDirty = true
}

// currentDirty reports whether the view being edited differs from the
// saved list it came from: edited columns, a rename, or a view
// created here and not yet saved all count.
func (e *viewEditorState) currentDirty() bool {
	if e.isBuiltin() {
		return false
	}
	i := e.pendingIndex(e.name)
	if i < 0 {
		return false
	}
	if e.origin == "" {
		return true
	}
	j := e.savedIndex(e.origin)
	if j < 0 {
		return true
	}
	return !equalListView(e.views[i], e.saved[j])
}

func equalListView(a, b cfg_g.ListView) bool {
	if a.Name != b.Name || len(a.Columns) != len(b.Columns) {
		return false
	}
	for i := range a.Columns {
		ca, cb := a.Columns[i], b.Columns[i]
		if ca.Kind != cb.Kind || ca.Width != cb.Width || ca.Form != cb.Form {
			return false
		}
	}
	return true
}

// revertCurrent puts the view being edited back as the saved list
// has it: a new view goes away, an edited or renamed one is replaced
// by its saved self.
func (e *viewEditorState) revertCurrent() {
	if e.origin == "" {
		if i := e.pendingIndex(e.name); i >= 0 {
			e.views = slices.Delete(e.views, i, i+1)
		}
		return
	}
	j := e.savedIndex(e.origin)
	if j < 0 {
		return
	}
	restored := cloneListViews(e.saved[j : j+1])[0]
	if i := e.pendingIndex(e.name); i >= 0 {
		e.views[i] = restored
		return
	}
	e.views = slices.Insert(e.views, min(j, len(e.views)), restored)
}
