package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/terminal"
)

// assertDialogFits checks every rendered line against the terminal width and
// that the dialog names its question and its hint row.
func assertDialogFits(t *testing.T, view string, width int, wants ...string) {
	t.Helper()
	plain := stripANSI(view)
	for _, line := range strings.Split(plain, "\n") {
		if cells := terminal.Cells(line); cells > width {
			t.Errorf("line of %d cells at width %d: %q", cells, width, line)
		}
	}
	for _, want := range wants {
		if !strings.Contains(plain, want) {
			t.Errorf("dialog lacks %q:\n%s", want, plain)
		}
	}
}

// The delete and spam dialogs follow one key rule: y acts, n/N/Esc/Enter
// cancel, and any other key leaves the dialog open without acting.
func TestRemoveConfirm_KeyRule(t *testing.T) {
	for _, open := range []string{"d", "S"} {
		t.Run("open "+open, func(t *testing.T) {
			for _, k := range []string{"n", "N", "esc", "enter"} {
				b := undoFixture(t, "jmap")
				moves := len(b.mock.MovedEmails)
				b.keys(open, k)
				if b.m.removeConfirm != nil || len(b.mock.MovedEmails) != moves || len(b.m.emails) != 3 {
					t.Errorf("%s then %s: dialog %v, moves %d, rows %d",
						open, k, b.m.removeConfirm != nil, len(b.mock.MovedEmails)-moves, len(b.m.emails))
				}
			}
			b := undoFixture(t, "jmap")
			moves := len(b.mock.MovedEmails)
			b.keys(open, "j")
			if b.m.removeConfirm == nil || b.m.drawnScreen() != scrRemoveConfirm ||
				len(b.mock.MovedEmails) != moves || len(b.m.emails) != 3 {
				t.Errorf("%s then an unrelated key: dialog %v, moves %d, rows %d",
					open, b.m.removeConfirm != nil, len(b.mock.MovedEmails)-moves, len(b.m.emails))
			}
		})
	}
}

// The dialog names the sender above the subject, sanitized and reordered.
func TestRemoveConfirm_NamesSenderAndSubject(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.emails[0].FromRaw = fixEHebrew.Name + " <" + fixEHebrew.Email + ">\n"
	b.m.emails[0].Subject = fixEHebrew.Name + "\nsecond\tline"
	b.keys("d")
	plain := stripANSI(b.m.View())
	if !strings.Contains(plain, "From:") {
		t.Fatalf("delete dialog has no sender line:\n%s", plain)
	}
	line := fixELineWith(t, plain, "From:")
	if !strings.Contains(line, fixEFirstWord(fixEHebrew.Name)) {
		t.Errorf("sender line lost the first word in visual order: %q", line)
	}
	fixEAssertCleanCells(t, "sender line", line)
}

// The delete dialog's box fits at every width the TUI is drawn for and names
// its sender, subject and hint row.
func TestRemoveConfirm_LayoutFitsWidths(t *testing.T) {
	for _, width := range []int{120, 80, 60, 40} {
		b := undoFixture(t, "jmap")
		b.m.width, b.m.height = width, 24
		b.keys("d")
		assertDialogFits(t, b.m.View(), width,
			"Delete this message?", "From: S <s@undo.example>", "Note 0",
			"[y] Delete", "[n/Esc] Cancel")
	}
}

// The shared dialog drops body lines before it grows taller than the screen.
func TestRemoveConfirm_DropsBodyBeforeScreenHeight(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.width, b.m.height = 60, 8
	b.keys("d")
	view := b.m.View()
	if got := strings.Count(view, "\n") + 1; got > 8 {
		t.Errorf("dialog screen is %d lines at height 8", got)
	}
	plain := stripANSI(view)
	for _, want := range []string{"Delete this message?", "[y] Delete", "[n/Esc] Cancel"} {
		if !strings.Contains(plain, want) {
			t.Errorf("height-limited dialog lacks %q:\n%s", want, plain)
		}
	}
}

// The three compose dialogs follow the shared key rule.
func TestComposeConfirmDialogs_KeyRule(t *testing.T) {
	cancel := []string{"n", "N", "esc", "enter"}
	t.Run("discard", func(t *testing.T) {
		for _, k := range cancel {
			m, _, _ := setupTestComposeModel(t, false)
			m.mode = modeCompose
			m.compose = &composeState{To: "a@example.com", Subject: "S", Body: "B", DiscardConfirm: true}
			m2, _ := sendComposeKey(m, key(k))
			if m2.compose == nil || m2.compose.DiscardConfirm {
				t.Errorf("discard %s: compose %v confirm %v", k, m2.compose != nil, m2.compose != nil && m2.compose.DiscardConfirm)
			}
		}
		m, _, _ := setupTestComposeModel(t, false)
		m.mode = modeCompose
		m.compose = &composeState{To: "a@example.com", Subject: "S", Body: "B", DiscardConfirm: true}
		m2, _ := sendComposeKey(m, key("j"))
		if m2.compose == nil || !m2.compose.DiscardConfirm {
			t.Errorf("discard unrelated key: compose %v confirm %v", m2.compose != nil, m2.compose != nil && m2.compose.DiscardConfirm)
		}
		m2, _ = sendComposeKey(m2, key("y"))
		if m2.compose != nil || m2.mode != modeIndex {
			t.Errorf("discard y did not discard: compose %v mode %v", m2.compose != nil, m2.mode)
		}
	})
	for _, tc := range []struct {
		name string
		flag func(*composeState) *bool
	}{
		{"send anyway", func(c *composeState) *bool { return &c.WarnEmptySend }},
		{"send", func(c *composeState) *bool { return &c.SendConfirm }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range cancel {
				m, mock, _ := setupTestComposeModel(t, false)
				m.mode = modeCompose
				m.compose = &composeState{To: "a@example.com", Subject: "S", Body: "B"}
				*tc.flag(m.compose) = true
				m2, _ := sendComposeKey(m, key(k))
				if *tc.flag(m2.compose) || len(mock.SentRawEmails) != 0 || m2.compose.sending {
					t.Errorf("%s %s: flag %v sent %d", tc.name, k, *tc.flag(m2.compose), len(mock.SentRawEmails))
				}
			}
			m, mock, _ := setupTestComposeModel(t, false)
			m.mode = modeCompose
			m.compose = &composeState{To: "a@example.com", Subject: "S", Body: "B"}
			*tc.flag(m.compose) = true
			m2, _ := sendComposeKey(m, key("j"))
			if !*tc.flag(m2.compose) || len(mock.SentRawEmails) != 0 {
				t.Errorf("%s unrelated key: flag %v sent %d", tc.name, *tc.flag(m2.compose), len(mock.SentRawEmails))
			}
			m2, cmd := sendComposeKey(m2, key("y"))
			if *tc.flag(m2.compose) || cmd == nil || !m2.compose.sending {
				t.Errorf("%s y did not send: flag %v cmd %v sending %v",
					tc.name, *tc.flag(m2.compose), cmd != nil, m2.compose.sending)
			}
		})
	}
}

func TestComposeConfirmDialogs_LayoutFitsWidths(t *testing.T) {
	for _, width := range []int{120, 80, 60, 40} {
		for _, tc := range []struct {
			name  string
			apply func(*composeState)
			wants []string
		}{
			{"discard", func(c *composeState) { c.DiscardConfirm = true },
				[]string{"Discard draft?", "[y] Discard", "[n/Esc] Cancel"}},
			{"send anyway", func(c *composeState) { c.WarnEmptySend = true; c.WarnEmptyReason = "Subject is empty" },
				[]string{"Send anyway?", "[y] Send anyway", "[n/Esc] Cancel"}},
			{"send", func(c *composeState) { c.SendConfirm = true },
				[]string{"Send this email?", "[y] Send", "[n/Esc] Cancel"}},
		} {
			m, _, _ := setupTestComposeModel(t, false)
			m.mode = modeCompose
			m.width, m.height = width, 24
			m.compose = &composeState{To: "alice@example.com", Subject: "Hello", Body: "Body"}
			tc.apply(m.compose)
			assertDialogFits(t, m.View(), width, tc.wants...)
		}
	}
}

// The quit dialog: y and q/Q quit; n/N/Esc/Enter stay; other keys are ignored.
func TestQuitConfirm_KeyRule(t *testing.T) {
	for _, k := range []string{"n", "N", "esc", "enter"} {
		m := aliasModel(t)
		m.mode = modeIndex
		m.Update(escKey)
		if !m.quitConfirmOpen {
			t.Fatalf("Esc did not open the quit dialog")
		}
		m.Update(key(k))
		if m.done {
			t.Errorf("%s quit the program", k)
		}
		if m.quitConfirmOpen {
			t.Errorf("%s left the quit dialog open", k)
		}
	}
	m := aliasModel(t)
	m.mode = modeIndex
	m.Update(escKey)
	m.Update(key("j"))
	if m.done || !m.quitConfirmOpen {
		t.Errorf("unrelated key: done %v dialog %v; want it ignored", m.done, m.quitConfirmOpen)
	}
	for _, k := range []string{"y", "Y", "q", "Q"} {
		m := aliasModel(t)
		m.mode = modeIndex
		m.Update(escKey)
		_, cmd := m.Update(key(k))
		if !m.done || cmd == nil {
			t.Errorf("%s did not quit: done %v cmd %v", k, m.done, cmd != nil)
		}
	}
}

func TestQuitConfirm_LayoutFitsWidths(t *testing.T) {
	for _, width := range []int{120, 80, 60, 40} {
		m := aliasModel(t)
		m.mode = modeIndex
		m.width, m.height = width, 24
		m.Update(escKey)
		assertDialogFits(t, m.View(), width, "Quit feral?", "[y] Quit", "[n/Esc] Cancel")
	}
}

// Unsubscribe follows the shared key rule and fits every width.
func TestUnsubscribeKey_KeyRuleAndLayout(t *testing.T) {
	checkUnsubscribeKeys(t, []string{"n", "N", "esc", "enter"}, false)
	checkUnsubscribeKeys(t, []string{"j", "q", "c"}, true)
	for _, width := range []int{120, 80, 60, 40} {
		m, _, _ := unsubModel(t, unsubOneClick)
		m.width, m.height = width, 24
		m = unsubPress(t, m, "X")
		assertDialogFits(t, m.View(), width, "Unsubscribe", "[y] Unsubscribe", "[n/Esc] Cancel")
	}
}

// The view editor's one-line confirmations use the same keys and hint text.
func TestViewEditorConfirm_KeyRule(t *testing.T) {
	views := []cfg_g.ListView{triageView(), {Name: "wide", Columns: []cfg_g.ListViewColumn{{Kind: "sender", Width: 20}, {Kind: "subject"}}}}
	for _, k := range []string{"n", "N", "esc", "enter"} {
		m, _ := viewEditorSeededModel(t, views)
		m.listViewName = "triage"
		m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
		e := m.viewEditor
		editorPress(m, "down", " ")
		editorPress(m, "alt+v")
		if e.confirm != viewEditorConfirmDiscard {
			t.Fatal("Alt+v with unsaved edits did not ask")
		}
		if screen := stripANSI(m.View()); !strings.Contains(screen, "y: yes · n/Esc: no") {
			t.Errorf("discard confirm lacks the shared hint text:\n%s", screen)
		}
		editorPress(m, k)
		if e.confirm != viewEditorConfirmNone || e.name != "triage" {
			t.Errorf("%s: confirm %d on %q; want cancelled on triage", k, e.confirm, e.name)
		}
		if _, ok := e.editorColumn("size"); !ok {
			t.Errorf("%s discarded the unsaved edit", k)
		}
	}
	m, _ := viewEditorSeededModel(t, views)
	m.listViewName = "triage"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	e := m.viewEditor
	editorPress(m, "down", " ")
	editorPress(m, "alt+v")
	editorPress(m, "q")
	if e.confirm != viewEditorConfirmDiscard || e.name != "triage" {
		t.Errorf("unrelated q: confirm %d on %q; want it left open", e.confirm, e.name)
	}
	editorPress(m, "y")
	if e.name != "wide" {
		t.Errorf("y did not switch to wide: %q", e.name)
	}
}

// The view editor's delete confirmation also follows the key rule.
func TestViewEditorDeleteConfirm_KeyRule(t *testing.T) {
	wide := cfg_g.ListView{Name: "wide", Columns: []cfg_g.ListViewColumn{{Kind: "sender", Width: 20}, {Kind: "subject"}}}
	for _, k := range []string{"n", "N", "esc", "enter"} {
		m, _ := viewEditorSeededModel(t, []cfg_g.ListView{triageView(), wide})
		m.listViewName = "triage"
		m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
		e := m.viewEditor
		editorPress(m, "alt+v")
		editorPress(m, "d")
		if e.confirm != viewEditorConfirmDelete {
			t.Fatal("d did not ask before deleting the view")
		}
		editorPress(m, k)
		if e.confirm != viewEditorConfirmNone || e.name != "wide" {
			t.Errorf("%s: confirm %d on %q; want cancelled on wide", k, e.confirm, e.name)
		}
	}
	m, _ := viewEditorSeededModel(t, []cfg_g.ListView{triageView(), wide})
	m.listViewName = "triage"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	e := m.viewEditor
	editorPress(m, "alt+v", "d", "q")
	if e.confirm != viewEditorConfirmDelete || e.name != "wide" {
		t.Errorf("unrelated q: confirm %d on %q; want it left open", e.confirm, e.name)
	}
	editorPress(m, "y")
	if e.name != "classic" {
		t.Errorf("y did not delete the view: editing %q", e.name)
	}
}

// The help confirm is the one exception to "other keys are ignored": any
// other key cancels it so typing continues in help search; Enter is no.
func TestHelpConfirm_EnterAndHintText(t *testing.T) {
	for _, k := range []string{"enter", "n", "esc"} {
		m := twoMessageList(t)
		m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
		typeText(m, "snooze")
		press(m, "enter")
		if m.helpConfirm == nil {
			t.Fatal("Enter in help search did not ask to confirm")
		}
		if !strings.Contains(m.View(), "y: yes · n/Esc: no") {
			t.Errorf("help confirm lacks the shared hint text:\n%s", m.View())
		}
		press(m, k)
		if m.helpConfirm != nil || m.inSnoozePrompt || !m.showHelp {
			t.Errorf("%s: helpConfirm %v snooze %v help %v; want the confirm cancelled inside help",
				k, m.helpConfirm != nil, m.inSnoozePrompt, m.showHelp)
		}
	}
}

// ruleApplyPromptModel leaves the rule form on its after-save apply prompt.
func ruleApplyPromptModel(t *testing.T) *ruleFormFixture {
	t.Helper()
	f := ruleFormModel(t)
	openRuleForm(t, f)
	for range 3 {
		pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyTab})
	}
	pressKeys(t, f.m, "Projects")
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyEnter})
	if f.m.ruleForm == nil || !f.m.ruleForm.applyPrompt {
		t.Fatal("Enter did not save into the apply prompt")
	}
	return f
}

// The after-save rule apply prompt is a shared yes/no dialog too.
func TestRuleApplyConfirm_KeyRuleAndLayout(t *testing.T) {
	for _, k := range []string{"n", "N", "esc", "enter"} {
		f := ruleApplyPromptModel(t)
		pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		if f.m.ruleForm != nil || len(f.mock.MovedEmails) != 0 || f.m.saveStatus != "Rule saved; not applied." {
			t.Errorf("%s: form %v moves %d status %q", k, f.m.ruleForm != nil, len(f.mock.MovedEmails), f.m.saveStatus)
		}
	}
	f := ruleApplyPromptModel(t)
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	if f.m.ruleForm == nil || !f.m.ruleForm.applyPrompt || len(f.mock.MovedEmails) != 0 {
		t.Errorf("unrelated key: form %v moves %d; want it left open", f.m.ruleForm != nil, len(f.mock.MovedEmails))
	}
	f = ruleApplyPromptModel(t)
	cmd := pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	settleRule(t, f.m, cmd)
	if f.m.ruleForm != nil || len(f.mock.MovedEmails) == 0 {
		t.Errorf("y did not apply: form %v moves %d", f.m.ruleForm != nil, len(f.mock.MovedEmails))
	}
	for _, width := range []int{120, 80, 60, 40} {
		f = ruleApplyPromptModel(t)
		f.m.width, f.m.height = width, 24
		assertDialogFits(t, f.m.View(), width, "Apply to INBOX now?", "[y] Apply", "[n/Esc] Cancel")
	}
}

// Clicking a hint does what its key does, through the shared zone marks.
func TestConfirmDialog_MouseHints(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.keys("d")
	m := clickOn(t, b.m, "hint:n")
	if m.removeConfirm != nil {
		t.Error("clicking Cancel did not close the delete dialog")
	}
	m = aliasModel(t)
	m.mode = modeIndex
	m.width, m.height = 100, 30
	m.Update(escKey)
	m = clickOn(t, m, "hint:y")
	if !m.done {
		t.Error("clicking Quit did not quit")
	}
	u, _, _ := unsubModel(t, unsubOneClick)
	u = unsubPress(t, u, "X")
	u = clickOn(t, u, "hint:n")
	if u.unsubDialog != nil {
		t.Error("clicking Cancel did not close the unsubscribe dialog")
	}
}
