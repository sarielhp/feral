package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/sarielhp/feral/terminal"
)

func dialogLineCount(s string) int {
	return strings.Count(s, "\n") + 1
}

// A long Filter line in the save dialog and the rule form's folder picker is
// cut from the front to the box width: the end and cursor stay visible and
// the box does not wrap or grow over the top bar.
func TestSaveAndRuleDialogs_LongFilterDoesNotGrowBox(t *testing.T) {
	const longFilter = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaTAIL99"

	t.Run("save dialog", func(t *testing.T) {
		m, _ := setupTestSaveFolderModel(t)
		m.width, m.height = 60, 20
		press(m, "s")
		if !m.savingMessageToFolder {
			t.Fatal("s did not open the save-folder dialog")
		}
		m.inFolderSearch = true
		m.folderSearch = "short"
		shortHeight := dialogLineCount(renderSaveFolderDialog(m))
		m.folderSearch = longFilter
		box := ansi.Strip(renderSaveFolderDialog(m))
		if got := dialogLineCount(box); got != shortHeight {
			t.Errorf("long filter grew the box from %d to %d lines:\n%s", shortHeight, got, box)
		}
		if !strings.Contains(box, "…") || !strings.Contains(box, "TAIL99█") {
			t.Errorf("truncated filter lost its ellipsis, tail or cursor:\n%s", box)
		}
		lines := strings.Split(screenText(m), "\n")
		if len(lines) != m.height {
			t.Fatalf("view has %d lines at 60x20, want %d:\n%s", len(lines), m.height, strings.Join(lines, "\n"))
		}
		if strings.HasPrefix(strings.TrimSpace(lines[0]), "╭") {
			t.Errorf("save dialog covers the top bar:\n%s", strings.Join(lines, "\n"))
		}
		for _, line := range lines {
			if w := terminal.Cells(line); w > m.width {
				t.Errorf("line is %d cells at width %d: %q", w, m.width, line)
			}
		}
	})

	t.Run("rule picker", func(t *testing.T) {
		f := ruleFormModel(t)
		m := f.m
		m.width, m.height = 60, 20
		openRuleForm(t, f)
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
		if !m.ruleFolderPicking {
			t.Fatal("Ctrl+G did not open the rule folder picker")
		}
		m.inFolderSearch = true
		m.folderSearch = "short"
		shortHeight := dialogLineCount(renderRuleFolderDialog(m))
		m.folderSearch = longFilter
		box := ansi.Strip(renderRuleFolderDialog(m))
		if got := dialogLineCount(box); got != shortHeight {
			t.Errorf("long filter grew the picker from %d to %d lines:\n%s", shortHeight, got, box)
		}
		if !strings.Contains(box, "…") || !strings.Contains(box, "TAIL99█") {
			t.Errorf("truncated filter lost its ellipsis, tail or cursor:\n%s", box)
		}
		lines := strings.Split(screenText(m), "\n")
		if len(lines) != m.height {
			t.Fatalf("view has %d lines at 60x20, want %d:\n%s", len(lines), m.height, strings.Join(lines, "\n"))
		}
		if strings.HasPrefix(strings.TrimSpace(lines[0]), "╭") {
			t.Errorf("rule picker covers the top bar:\n%s", strings.Join(lines, "\n"))
		}
		for _, line := range lines {
			if w := terminal.Cells(line); w > m.width {
				t.Errorf("line is %d cells at width %d: %q", w, m.width, line)
			}
		}
	})
}
