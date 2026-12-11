package tui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/tui/render"

	tea "github.com/charmbracelet/bubbletea"
)

// The editor dialog's bottom line and what Enter does with it: the
// name prompt (new and rename), the y/n confirmations (discard and
// delete), and the save that writes every pending change through
// cfg_g.SaveConfigFile. The grid itself -- columns, widths, forms,
// Alt+v -- is tui_view_editor.go.

// editorOpenNewPrompt opens the name prompt for a copy of the current
// view, prefilled with the first free "<current>-N" (N from 2). It is
// the one change a built-in view allows.
func (m *tuiModel) editorOpenNewPrompt() {
	e := m.viewEditor
	e.prompt = viewEditorPromptNew
	e.promptText = e.firstFreeName(e.name)
	e.promptErr = ""
}

// editorOpenRenamePrompt opens the name prompt for the current user
// view, prefilled with its name.
func (m *tuiModel) editorOpenRenamePrompt() (tea.Model, tea.Cmd) {
	if model, cmd, blocked := m.editorBlockBuiltin(); blocked {
		return model, cmd
	}
	e := m.viewEditor
	e.prompt = viewEditorPromptRename
	e.promptText = e.name
	e.promptErr = ""
	return m, nil
}

// editorDeletePrompt asks before deleting the current user view.
func (m *tuiModel) editorDeletePrompt() (tea.Model, tea.Cmd) {
	if model, cmd, blocked := m.editorBlockBuiltin(); blocked {
		return model, cmd
	}
	m.viewEditor.confirm = viewEditorConfirmDelete
	return m, nil
}

func (e *viewEditorState) firstFreeName(base string) string {
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d", base, n)
		if e.nameProblem(candidate, "") == "" {
			return candidate
		}
	}
}

// nameProblem is why name cannot be a view's: the same rule the
// config loader applies (letters, digits, '-' and '_'; not a
// built-in's name; not taken, ignoring case), with allow naming the
// view being renamed, whose own name it may keep.
func (e *viewEditorState) nameProblem(name, allow string) string {
	switch {
	case name == "":
		return "the name is empty"
	case !validEditorViewName(name):
		return "names hold only letters, digits, '-' and '_'"
	case isBuiltinListView(name):
		return fmt.Sprintf("%q is a built-in view name", name)
	case e.nameTaken(name, allow):
		return fmt.Sprintf("%q is already taken", name)
	}
	return ""
}

func validEditorViewName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func (e *viewEditorState) nameTaken(name, allow string) bool {
	for _, v := range e.views {
		if strings.EqualFold(v.Name, name) && !strings.EqualFold(v.Name, allow) {
			return true
		}
	}
	return false
}

// kViewEditorPrompt is the name prompt: Enter applies a name the
// prompt accepts (a refused one keeps the prompt open with the reason
// in it), Esc cancels it, and every other key is text.
func (m *tuiModel) kViewEditorPrompt(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	e := m.viewEditor
	switch {
	case k.String() == "esc" || k.Type == tea.KeyEsc:
		e.prompt = viewEditorPromptNone
		e.promptText = ""
		e.promptErr = ""
		return m, nil
	case k.String() == "enter" || k.Type == tea.KeyEnter:
		return m.editorApplyPrompt()
	case k.String() == "backspace" || k.Type == tea.KeyBackspace:
		e.backspacePrompt()
		return m, nil
	case k.String() == "ctrl+u":
		e.promptText = ""
		e.promptErr = ""
		return m, nil
	}
	e.typePrompt(k)
	return m, nil
}

func (e *viewEditorState) backspacePrompt() {
	runes := []rune(e.promptText)
	if len(runes) == 0 {
		return
	}
	e.promptText = string(runes[:len(runes)-1])
	e.promptErr = ""
}

func (e *viewEditorState) typePrompt(k tea.KeyMsg) {
	if k.Alt {
		return
	}
	switch k.Type {
	case tea.KeySpace:
		e.promptText += " "
	case tea.KeyRunes:
		for _, r := range k.Runes {
			if r >= 32 && r != 127 {
				e.promptText += string(r)
			}
		}
	}
}

// editorApplyPrompt accepts the typed name: a new view copies the
// current one's columns and becomes the one being edited; a rename
// renames the current one. Both stay unsaved until Enter in the grid.
func (m *tuiModel) editorApplyPrompt() (tea.Model, tea.Cmd) {
	e := m.viewEditor
	allow := ""
	if e.prompt == viewEditorPromptRename {
		allow = e.name
	}
	if problem := e.nameProblem(e.promptText, allow); problem != "" {
		e.promptErr = problem
		return m, nil
	}
	name := e.promptText
	switch e.prompt {
	case viewEditorPromptNew:
		e.createView(name)
	case viewEditorPromptRename:
		e.renameCurrent(name)
	}
	e.prompt = viewEditorPromptNone
	e.promptText = ""
	e.promptErr = ""
	m.detailVpDirty = true
	return m, nil
}

func (e *viewEditorState) createView(name string) {
	cols := cloneListViewColumns(e.currentColumns())
	hasSubject := false
	for _, c := range cols {
		if c.Kind == string(render.ColSubject) {
			hasSubject = true
		}
	}
	if !hasSubject {
		cols = append(cols, cfg_g.ListViewColumn{Kind: string(render.ColSubject)})
	}
	e.views = append(e.views, cfg_g.ListView{Name: name, Columns: cols})
	e.setCurrent(name)
}

func (e *viewEditorState) renameCurrent(name string) {
	if i := e.pendingIndex(e.name); i >= 0 {
		e.views[i].Name = name
	}
	e.name = name
}

// kViewEditorConfirm is the bottom line's y/n questions: discard the
// current view's unsaved edits to switch, or delete the current view.
// n, Esc and q keep editing, edits intact.
func (m *tuiModel) kViewEditorConfirm(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	e := m.viewEditor
	switch k.String() {
	case "y", "Y":
		return m.editorConfirmYes()
	case "n", "N", "esc", "q":
		e.confirm = viewEditorConfirmNone
		e.discardTo = ""
		return m, nil
	}
	if k.Type == tea.KeyEsc {
		e.confirm = viewEditorConfirmNone
		e.discardTo = ""
	}
	return m, nil
}

func (m *tuiModel) editorConfirmYes() (tea.Model, tea.Cmd) {
	e := m.viewEditor
	switch e.confirm {
	case viewEditorConfirmDelete:
		if i := e.pendingIndex(e.name); i >= 0 {
			e.views = slices.Delete(e.views, i, i+1)
		}
		e.confirm = viewEditorConfirmNone
		e.setCurrent(render.ClassicView().Name)
	case viewEditorConfirmDiscard:
		target := e.discardTo
		e.confirm = viewEditorConfirmNone
		e.discardTo = ""
		e.revertCurrent()
		e.setCurrent(target)
	}
	m.detailVpDirty = true
	return m, nil
}

func (e *viewEditorState) confirmText() string {
	switch e.confirm {
	case viewEditorConfirmDiscard:
		return fmt.Sprintf("Discard changes to %s? y/n", e.name)
	case viewEditorConfirmDelete:
		return fmt.Sprintf("Delete view %s? y/n", e.name)
	}
	return ""
}

// saveViewEditor is Enter in the grid: every pending change saved at
// once through cfg_g.SaveConfigFile, the session config's ListViews
// updated, the edited view made current and remembered, the editor
// closed. Under --dry-run nothing is written and the view in use is
// restored, as on Esc. On error the editor stays open with its edits
// and the error banner says why.
func (m *tuiModel) saveViewEditor() (tea.Model, tea.Cmd) {
	e := m.viewEditor
	if e == nil {
		return m, nil
	}
	if m.isDryRun() {
		m.listViewName = e.original
		m.closeViewEditor()
		m.detailVpDirty = true
		return m, m.showNoticeKind("Simulated: would save views -- nothing changed", noticeSimulated)
	}
	views := cloneListViews(e.views)
	if err := m.saveListViewsToConfig(views); err != nil {
		m.err = fmt.Errorf("save views: %w", err)
		m.showError = true
		return m, nil
	}
	m.applySavedListViews(views)
	m.listViewName = e.name
	m.closeViewEditor()
	m.detailVpDirty = true
	m.saveListViewState()
	return m, m.showNotice("Saved views")
}

// applySavedListViews puts the saved views on every config this model
// reads its views from (its own, and the client's when they differ).
func (m *tuiModel) applySavedListViews(views []cfg_g.ListView) {
	seen := map[*cfg_g.Config]bool{}
	for _, cfg := range []*cfg_g.Config{m.cfg, m.Config()} {
		if cfg == nil || seen[cfg] {
			continue
		}
		seen[cfg] = true
		cfg.ListViews = cloneListViews(views)
	}
}

// saveListViewsToConfig writes views as config.json's list_views,
// through the same path every other TUI config edit takes:
// cfg_g.Resolve loads the file, its ListViews are set, and
// cfg_g.SaveConfigFile -- the one writer of the shared files -- saves
// it. Only when no config file exists yet (a first run the loader
// seeded in memory) is one built from the in-memory config instead,
// as a screener approval does; a file that exists but will not load
// is an error, never overwritten from memory.
func (m *tuiModel) saveListViewsToConfig(views []cfg_g.ListView) error {
	cfg := m.viewEditorConfig()
	if cfg == nil {
		return errors.New("no configuration to save the views in")
	}
	resolved, err := cfg_g.Resolve(cfg)
	if err == nil {
		resolved.File.ListViews = cloneListViews(views)
		return cfg_g.SaveConfigFile(resolved.Path, resolved.File)
	}
	_, path, perr := cfg_g.ResolveConfigPath(cfg)
	if perr != nil {
		return err
	}
	if _, serr := os.Stat(path); !errors.Is(serr, fs.ErrNotExist) {
		return err
	}
	accounts := slices.Clone(cfg.Accounts)
	file := &cfg_g.FileConfig{
		Username: cfg.Username, Password: cfg.Password, IMAPHost: cfg.IMAPHost,
		DownloadDir: cfg.CacheRoot, Accounts: &accounts, ListViews: cloneListViews(views),
	}
	return cfg_g.SaveConfigFile(path, file)
}
