package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/fileformat"
	"github.com/sarielhp/feral/tui/render"

	tea "github.com/charmbracelet/bubbletea"
)

// The current list view: one of the built-in views (render.BuiltinViews)
// or one of the user's views from config.json's list_views, in that order,
// remembered per machine in tui_state.json in the configuration directory
// beside keys.json. It is this machine's UI state, not a shared or synced
// file: it is never in cfg_g.SharedFiles, and a damaged file costs the
// remembered view, nothing more. The views themselves do sync; which one
// is in use does not.

// tuiStateFile is the remembered-view file, in the configuration directory.
const tuiStateFile = "tui_state.json"

// tuiState is tui_state.json as written: an object carrying its format,
// like keys.json.
type tuiState struct {
	Format   int    `json:"format"`
	ListView string `json:"list_view"`
}

// configListViews is the session config's user list views, from cfg when
// the model has one set yet, else the client's.
func (m *tuiModel) configListViews() []cfg_g.ListView {
	cfg := m.cfg
	if cfg == nil {
		cfg = m.Config()
	}
	if cfg == nil {
		return nil
	}
	return cfg.ListViews
}

// allListViews is every view Alt+v cycles through, in order: the built-ins
// (render.BuiltinViews), then the user's valid views in config order
// (cfg_g.ValidListViews: a malformed, built-in-named or repeated view is
// skipped, as `config check` reports).
func (m *tuiModel) allListViews() []render.View {
	views := render.BuiltinViews()
	for _, lv := range cfg_g.ValidListViews(m.configListViews()) {
		views = append(views, render.ViewFromConfig(lv))
	}
	return views
}

// listViewByName is the view in allListViews named name, matched ignoring
// case as view names are everywhere, and whether there is one. The view
// returned carries the name as written in its definition.
func (m *tuiModel) listViewByName(name string) (render.View, bool) {
	for _, v := range m.allListViews() {
		if strings.EqualFold(v.Name, name) {
			return v, true
		}
	}
	return render.View{}, false
}

// currentListViewName is the view in use: the remembered name in its
// defined spelling, or "classic" for a model built without one or with
// one that is no longer among the views.
func (m *tuiModel) currentListViewName() string {
	if view, ok := m.listViewByName(m.listViewName); ok {
		return view.Name
	}
	return render.ClassicView().Name
}

// listView is the view every list row is drawn with: the current view,
// resolved against the whole listing on screen (m.emails) so its empty
// columns hide -- classic is never resolved and draws as it always has.
// Resolving is O(len(m.emails)) per draw at most, stopping each column at
// the first message that fills it, which is fine for a listing of a few
// thousand rows; it is recomputed rather than cached because anything
// that changes a column's emptiness (a read mark, a tag, an attachment
// arriving) would have to invalidate a cache, and a stale one shows the
// wrong columns instead.
func (m *tuiModel) listView() render.View {
	if m.viewEditor != nil {
		if view, ok := m.viewEditor.previewView(); ok {
			return view.Resolve(m.emails, m.isTagged)
		}
	}
	view, ok := m.listViewByName(m.currentListViewName())
	if !ok {
		return render.ClassicView()
	}
	return view.Resolve(m.emails, m.isTagged)
}

// nextListView cycles to the next view (Alt+v).
func (m *tuiModel) nextListView() (tea.Model, tea.Cmd) {
	return m.cycleListView(1)
}

// prevListView cycles to the previous view (Alt+V).
func (m *tuiModel) prevListView() (tea.Model, tea.Cmd) {
	return m.cycleListView(-1)
}

// cycleListView moves delta places through all the views, wrapping.
func (m *tuiModel) cycleListView(delta int) (tea.Model, tea.Cmd) {
	views := m.allListViews()
	idx := 0
	for i, v := range views {
		if v.Name == m.currentListViewName() {
			idx = i
		}
	}
	next := views[(idx+delta+len(views))%len(views)]
	return m.switchListView(next.Name)
}

// switchListView makes name the current view: it remembers the choice for
// the next start, marks the message view dirty so its selected row is
// redrawn in the new view, and says which view it is. The name is stored
// as the view defines it, matched ignoring case.
func (m *tuiModel) switchListView(name string) (tea.Model, tea.Cmd) {
	view, ok := m.listViewByName(name)
	if !ok {
		return m, nil
	}
	m.listViewName = view.Name
	m.detailVpDirty = true
	m.saveListViewState()
	return m, m.showInfoNotice("View: " + view.Name)
}

// loadListViewState reads the remembered view once, at TUI start, from the
// configuration directory, and reports the config's view problems to the
// diagnostics log (Ctrl+D), never to the screen. A missing file is
// classic; a damaged one, or one naming a view that is no longer among
// the built-ins and the config's valid views (deleted or renamed on
// another machine, the views themselves having synced), is classic plus
// one warning in the diagnostics log -- nothing is lost, so it never
// stops the TUI.
func (m *tuiModel) loadListViewState() {
	for _, warning := range cfg_g.CheckListViews(m.configListViews()) {
		slog.Warn(warning)
	}
	dir := m.tuiStateDir()
	if dir == "" {
		return
	}
	var known []string
	for _, v := range m.allListViews() {
		known = append(known, v.Name)
	}
	m.listViewName = readTuiStateView(dir, known...)
}

// readTuiStateView is the view tui_state.json in dir names, among known,
// or "classic" (with one diagnostics warning) when it does not name a
// known one. With no known names it falls back to the built-ins, as it
// did before user views.
func readTuiStateView(dir string, known ...string) string {
	classic := render.ClassicView().Name
	path := filepath.Join(dir, tuiStateFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return classic
	}
	if err != nil {
		slog.Warn("list view: not reading the remembered view", slog.Any("error", err))
		return classic
	}
	var state tuiState
	if err := json.Unmarshal(data, &state); err != nil {
		slog.Warn("list view: the remembered view is damaged, using classic", slog.Any("error", err))
		return classic
	}
	if err := fileformat.Check(path, state.Format); err != nil {
		slog.Warn("list view: the remembered view is damaged, using classic", slog.Any("error", err))
		return classic
	}
	if state.ListView == "" {
		return classic
	}
	if len(known) == 0 {
		for _, v := range render.BuiltinViews() {
			known = append(known, v.Name)
		}
	}
	for _, name := range known {
		if strings.EqualFold(name, state.ListView) {
			return name
		}
	}
	slog.Warn("list view: the remembered view is unknown, using classic", slog.String("view", state.ListView))
	return classic
}

// saveListViewState remembers the current view in tui_state.json, beside
// keys.json, atomically. It writes under --read-only (UI state, not a
// server fact) and not under --dry-run.
func (m *tuiModel) saveListViewState() {
	if m.isDryRun() {
		return
	}
	dir := m.tuiStateDir()
	if dir == "" {
		return
	}
	if err := writeTuiStateView(dir, m.currentListViewName()); err != nil {
		slog.Warn("list view: not remembering the view", slog.Any("error", err))
	}
}

// writeTuiStateView writes {"format": 1, "list_view": name} to
// tui_state.json in dir, through a temp file renamed over it.
func writeTuiStateView(dir, name string) error {
	data, err := json.Marshal(tuiState{Format: fileformat.Current, ListView: name})
	if err != nil {
		return fmt.Errorf("remember the list view: %w", err)
	}
	path := filepath.Join(dir, tuiStateFile)
	return dirlock.AtomicWrite(path, append(data, '\n'), 0o600)
}

// tuiStateDir is the configuration directory tui_state.json lives in: the
// same place the TUI finds keys.json (loadKeymap), from this model's
// config when it has one set yet, else the client's.
func (m *tuiModel) tuiStateDir() string {
	cfg := m.cfg
	if cfg == nil {
		cfg = m.Config()
	}
	dir, err := tuiConfigDir(cfg)
	if err != nil {
		return ""
	}
	return dir
}
