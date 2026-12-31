package tui

import (
	"fmt"
	"strings"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"

	"github.com/charmbracelet/lipgloss"
)

// Drawing the list-view editor: a bordered box over the dimmed list
// (screen_layers.go composites it with dimmedBanner). Every content
// line is plain text fitted to the box's inner width in terminal
// cells first and styled after, so the box never draws wider than
// the screen -- at 60 columns the hint lines shorten by truncation
// and the names and widths stay whole.

// viewEditorBoxWidth is the dialog's width: wide enough for the
// mock's hint lines, never wider than the screen.
func viewEditorBoxWidth(m *tuiModel) int {
	width := min(56, max(20, m.width-4))
	if m.width > 0 && width > m.width {
		width = m.width
	}
	return width
}

// renderViewEditorBox draws the editor's box. The layer composites
// it over the dimmed base screen, which is the live list in the view
// being edited.
func renderViewEditorBox(m *tuiModel) string {
	e := m.viewEditor
	if e == nil {
		return ""
	}
	inner := max(8, viewEditorBoxWidth(m)-2)
	lines := viewEditorContentLines(e, inner)

	border := lipgloss.NewStyle().Foreground(lipgloss.Color("#55ffff")).Background(lipgloss.Color("#16162a"))
	header := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#55ffff")).Background(lipgloss.Color("#16162a"))
	normal := lipgloss.NewStyle().Foreground(lipgloss.Color("#cccccc")).Background(lipgloss.Color("#16162a"))
	cursor := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#55ff55")).Background(lipgloss.Color("#2a2a4e"))
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("#888888")).Background(lipgloss.Color("#16162a"))

	out := []string{border.Render("┌" + viewEditorRule(" Views ", inner) + "┐")}
	for i, line := range lines {
		style := normal
		switch {
		case i == 0:
			style = header
		case i == 2+e.cursor:
			style = cursor
		case i >= len(lines)-2:
			style = dim
		}
		out = append(out, border.Render("│")+style.Render(terminal.Fit(line, inner))+border.Render("│"))
	}
	out = append(out, border.Render("└"+strings.Repeat("─", inner)+"┘"))
	return strings.Join(out, "\n")
}

// viewEditorRule is the dashes of the top border after its title.
func viewEditorRule(title string, inner int) string {
	return title + strings.Repeat("─", max(0, inner-terminal.Cells(title)))
}

// viewEditorContentLines are the box's inside: the view header, one
// row per column kind, and the two bottom lines (hints, a prompt, a
// confirmation or a note).
func viewEditorContentLines(e *viewEditorState, inner int) []string {
	lines := []string{viewEditorHeaderLine(e, inner), ""}
	for i, kind := range viewEditorKinds {
		lines = append(lines, viewEditorColumnLine(e, kind, i))
	}
	lines = append(lines, "")
	return append(lines, viewEditorBottomLines(e)...)
}

func viewEditorHeaderLine(e *viewEditorState, inner int) string {
	left := "‹ " + e.name + " ›"
	if e.isBuiltin() {
		left += " (built in)"
	}
	left = " " + left
	hint := "Alt+v/Alt+V: view"
	if gap := inner - terminal.Cells(left) - terminal.Cells(hint); gap >= 1 {
		return left + strings.Repeat(" ", gap) + hint
	}
	return left
}

// viewEditorColumnLine is one kind's row: the cursor mark, its
// on/off box, its width (a ranged kind's effective width, "auto" for
// a fixed one, blank when off, "rest" for the subject) and its
// extra -- the sender form, or that it hides when empty.
func viewEditorColumnLine(e *viewEditorState, kind render.ColumnKind, row int) string {
	mark := " "
	if row == e.cursor {
		mark = ">"
	}
	check := " "
	if _, present := e.editorColumn(kind); present {
		check = "x"
	}
	line := fmt.Sprintf(" %s[%s] %-8s %s", mark, check, string(kind), e.viewEditorWidthText(kind))
	if extra := e.viewEditorColumnExtra(kind); extra != "" {
		line += "  " + extra
	}
	return line
}

func (e *viewEditorState) viewEditorWidthText(kind render.ColumnKind) string {
	if kind == render.ColSubject {
		return "rest"
	}
	col, present := e.editorColumn(kind)
	if !present {
		return ""
	}
	rng, ok := cfg_g.ListViewColumnRangeFor(string(kind))
	if !ok {
		return ""
	}
	if rng.Fixed {
		return "auto"
	}
	w := col.Width
	if w == 0 {
		w = rng.Def
	}
	return fmt.Sprint(clampEditorWidth(w, rng))
}

func (e *viewEditorState) viewEditorColumnExtra(kind render.ColumnKind) string {
	switch kind {
	case render.ColSender:
		col, present := e.editorColumn(kind)
		if !present {
			return ""
		}
		return "form: " + editorSenderForm(col.Form)
	case render.ColThread, render.ColFlags, render.ColIcons:
		// classic draws every column always; only the other views hide
		// an empty one.
		if strings.EqualFold(e.name, render.ClassicView().Name) {
			return ""
		}
		return "(hidden when empty)"
	}
	return ""
}

// editorSenderForm is a sender column's form as drawn: an unset or
// unknown one is the name form.
func editorSenderForm(form string) string {
	switch form {
	case "short", "address":
		return form
	}
	return "name"
}

// editorColumn is kind's column in the view being edited, and
// whether the view has one.
func (e *viewEditorState) editorColumn(kind render.ColumnKind) (cfg_g.ListViewColumn, bool) {
	for _, c := range e.currentColumns() {
		if c.Kind == string(kind) {
			return c, true
		}
	}
	return cfg_g.ListViewColumn{}, false
}

// viewEditorBottomLines are the dialog's last two lines: the name
// prompt with its refusal, a y/n confirmation, a note, or the key
// hints.
func viewEditorBottomLines(e *viewEditorState) []string {
	switch {
	case e.prompt != viewEditorPromptNone:
		hint := " Enter: confirm  Esc: cancel"
		if e.promptErr != "" {
			hint = " " + e.promptErr
		}
		return []string{" Name: " + e.promptText + "_", hint}
	case e.confirm != viewEditorConfirmNone:
		return []string{" " + e.confirmText(), " y: yes · n/Esc: no"}
	case e.note != "":
		return []string{" " + e.note, " Space on/off  ←/→ width  f form  n new  r rename"}
	}
	return []string{
		" Space on/off  ←/→ width  f form  n new  r rename",
		" d delete  Enter save  Esc cancel",
	}
}
