package tui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/terminal"

	tea "github.com/charmbracelet/bubbletea"
)

// The naming stage's two fields: Name beside Alias, Tab between them, and
// one save for both.

// bobAtNamingStage is a model whose browser stands in the naming stage over
// Bob, who already carries the alias bob-brown.
func bobAtNamingStage(t *testing.T) *tuiModel {
	t.Helper()
	m := aliasModel(t)
	press(m, "f6")
	saveBobAlias(t, m)
	press(m, "esc")
	openBobEntry(t, m)
	press(m, "e")
	if m.aliasView == nil || !m.aliasView.nickStage {
		t.Fatalf("naming stage not open: %+v", m.aliasView)
	}
	return m
}

// savedContactByAddr is the contact holding addr in the book on disk.
func savedContactByAddr(t *testing.T, m *tuiModel, addr string) *contacts.Contact {
	t.Helper()
	book, err := contacts.LoadBook(contacts.DefaultPath(m.cfg))
	if err != nil {
		t.Fatal(err)
	}
	return contacts.FindByAddress(book, addr)
}

// focusNameField puts the cursor on the Name field, from the Alias field
// the stage opens on.
func focusNameField(m *tuiModel) {
	if !m.aliasView.focusedName() {
		m.Update(tea.KeyMsg{Type: tea.KeyTab})
	}
}

// replaceDisplayName clears the Name field and types s into it.
func replaceDisplayName(m *tuiModel, s string) {
	focusNameField(m)
	pressCtrl(m, tea.KeyCtrlU)
	typeInto(m, s)
}

func TestAliasName_TabMovesFocusBetweenFields(t *testing.T) {
	m := aliasModel(t)
	openBobEntry(t, m)
	press(m, "e")
	b := m.aliasView
	if b.focusedName() || b.displayName != "Bob Brown" || b.nickname != "bob-brown" {
		t.Fatalf("stage opens on Alias with Bob's name = %+v", b)
	}
	typeInto(m, "X") // the Alias field holds the cursor
	if b.nickname != "bob-brownX" || b.displayName != "Bob Brown" {
		t.Fatalf("typing went to %+v", b)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if !b.focusedName() {
		t.Fatal("Tab did not focus the Name field")
	}
	typeInto(m, "X")
	if b.displayName != "Bob BrownX" || b.nickname != "bob-brownX" {
		t.Fatalf("typing after Tab went to %+v", b)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	typeInto(m, "Y")
	if b.nickname != "bob-brownXY" || b.displayName != "Bob BrownX" {
		t.Fatalf("typing after Shift+Tab went to %+v", b)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	typeInto(m, "Z")
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	typeInto(m, "W")
	if b.displayName != "Bob BrownXZ" || b.nickname != "bob-brownXYW" {
		t.Fatalf("arrows did not move between the fields: name %q alias %q", b.displayName, b.nickname)
	}
}

func TestAliasName_EditingOnlyTheNameKeepsTheAlias(t *testing.T) {
	m := bobAtNamingStage(t)
	replaceDisplayName(m, "Bob Cohen")
	press(m, "enter")
	b := m.aliasView
	if b.nickStage || b.detail == nil || b.detail.Name != "Bob Cohen" {
		t.Fatalf("after save: stage %v entry %+v, want the refreshed entry", b.nickStage, b.detail)
	}
	if want := `Name of bob@example.com changed to "Bob Cohen"`; b.status != want {
		t.Fatalf("status = %q, want %q", b.status, want)
	}
	got := savedContactByAddr(t, m, "bob@example.com")
	if got == nil || got.Name != "Bob Cohen" || len(got.Aliases) != 1 || got.Aliases[0] != "bob-brown" {
		t.Fatalf("saved Bob = %+v, want the new name and the kept alias", got)
	}
}

func TestAliasName_EditingBothSavesBoth(t *testing.T) {
	m := bobAtNamingStage(t)
	replaceDisplayName(m, "Bob Cohen")
	focusNameField(m)
	m.Update(tea.KeyMsg{Type: tea.KeyTab}) // back to Alias
	retypeNickname(m, "bb")
	press(m, "enter")
	got := savedContactByAddr(t, m, "bob@example.com")
	if got == nil || got.Name != "Bob Cohen" || len(got.Aliases) != 1 || got.Aliases[0] != "bb" {
		t.Fatalf("saved Bob = %+v, want both changes", got)
	}
	status := m.aliasView.status
	if !strings.Contains(status, `"bob-brown" renamed to "bb"`) ||
		!strings.Contains(status, `Name of bob@example.com changed to "Bob Cohen"`) {
		t.Fatalf("status = %q, want the alias and the name said", status)
	}
}

func TestAliasName_FailingAliasSavesNeither(t *testing.T) {
	m := collisionModel(t)
	replaceDisplayName(m, "Bob Cohen")
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	retypeNickname(m, "dror")
	before := bookBytes(t, m)
	press(m, "enter")
	b := m.aliasView
	if !b.nickStage || !strings.Contains(b.status, "already names Dror Cohen") {
		t.Fatalf("stage %v status %q, want the collision with the stage open", b.nickStage, b.status)
	}
	if !bytes.Equal(bookBytes(t, m), before) {
		t.Fatal("a refused alias rewrote contacts.json")
	}
	if got := savedContactByAddr(t, m, "bob@example.com"); got == nil || got.Name != "Bob Brown" || len(got.Aliases) != 0 {
		t.Errorf("Bob after the refusal = %+v, want neither change saved", got)
	}
}

func TestAliasName_CtrlOWithNewNameSavesAllThree(t *testing.T) {
	m := collisionModel(t)
	replaceDisplayName(m, "Bob Cohen")
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	retypeNickname(m, "dror")
	pressCtrl(m, tea.KeyCtrlO)
	b := m.aliasView
	if b.nickStage {
		t.Fatal("Ctrl+O did not save")
	}
	if got := savedContactByAddr(t, m, "bob@example.com"); got == nil || got.Name != "Bob Cohen" ||
		len(got.Aliases) != 1 || got.Aliases[0] != "dror" {
		t.Errorf("Bob after Ctrl+O = %+v, want the name and the alias", got)
	}
	if got := savedContactByAddr(t, m, "dror@example.com"); got == nil || len(got.Aliases) != 1 || got.Aliases[0] != "dror_old" {
		t.Errorf("Dror after Ctrl+O = %+v, want dror_old", got)
	}
	if !strings.Contains(b.status, `Dror Cohen's alias renamed to "dror_old"`) ||
		!strings.Contains(b.status, `Name of bob@example.com changed to "Bob Cohen"`) {
		t.Errorf("status = %q, want the displacement and the name said", b.status)
	}
}

func TestAliasName_DryRunSavesNothing(t *testing.T) {
	m := bobAtNamingStage(t)
	m.cfg.DryRun = true
	replaceDisplayName(m, "Bob Cohen")
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	retypeNickname(m, "bb")
	before := bookBytes(t, m)
	press(m, "enter")
	if !bytes.Equal(bookBytes(t, m), before) {
		t.Fatal("a dry run rewrote contacts.json")
	}
	b := m.aliasView
	if !b.nickStage || !strings.Contains(b.status, "Dry run, not saved") ||
		!strings.Contains(b.status, `Name of bob@example.com changed to "Bob Cohen"`) {
		t.Fatalf("stage %v status %q, want the dry-run report with the stage open", b.nickStage, b.status)
	}
}

func TestAliasName_ClearingTheNameIsRefused(t *testing.T) {
	m := aliasModel(t)
	openBobEntry(t, m)
	press(m, "e")
	replaceDisplayName(m, "")
	before := bookBytes(t, m)
	press(m, "enter")
	b := m.aliasView
	if !b.nickStage || !strings.Contains(b.status, "The name cannot be empty") {
		t.Fatalf("stage %v status %q, want the empty-name refusal", b.nickStage, b.status)
	}
	if !bytes.Equal(bookBytes(t, m), before) {
		t.Fatal("the refused save rewrote contacts.json")
	}
}

func TestAliasName_NewContactIsCreatedWithTheTypedName(t *testing.T) {
	m := senderModel(t, "dana@corp.example", "Dana Diaz <dana@corp.example>")
	press(m, "a")
	if m.aliasView == nil || !m.aliasView.nickStage || m.aliasView.displayName != "Dana Diaz" {
		t.Fatalf("naming stage = %+v, want Dana's name from the message", m.aliasView)
	}
	replaceDisplayName(m, "Dana Cohen")
	press(m, "enter")
	if m.aliasView != nil {
		t.Fatal("saving the quick flow did not close the overlay")
	}
	got := savedContactByAddr(t, m, "dana@corp.example")
	if got == nil || got.Name != "Dana Cohen" || len(got.Aliases) != 1 || got.Aliases[0] != "dana-diaz" {
		t.Fatalf("created contact = %+v, want the typed name and the alias", got)
	}
	if !strings.Contains(m.saveStatus, "(new contact)") {
		t.Errorf("status = %q, want the new contact said", m.saveStatus)
	}
}

func TestAliasName_GroupNameIsNotEditable(t *testing.T) {
	m := aliasModel(t)
	book, err := contacts.LoadBook(contacts.DefaultPath(m.cfg))
	if err != nil {
		t.Fatal(err)
	}
	book.Contacts = append(book.Contacts, contacts.Contact{
		ID: contacts.GroupID("mutt", "team"), Name: "team",
		Emails: []string{"a@example.com", "b@example.com"}, Aliases: []string{"team"}, Source: "mutt",
	})
	if err := contacts.SaveBook(contacts.DefaultPath(m.cfg), book); err != nil {
		t.Fatal(err)
	}
	press(m, "f6")
	typeInto(m, "team")
	press(m, "enter")
	press(m, "e")
	b := m.aliasView
	if b == nil || !b.nickStage {
		t.Fatalf("e on a group = %+v, want the naming stage", b)
	}
	if b.displayName != "team" || !strings.Contains(m.View(), "(from its source)") {
		t.Fatalf("group name field = %q, view must say it is from its source", b.displayName)
	}
	for _, kt := range []tea.KeyType{tea.KeyTab, tea.KeyShiftTab, tea.KeyUp, tea.KeyDown} {
		m.Update(tea.KeyMsg{Type: kt})
		typeInto(m, "X")
		if b.displayName != "team" || b.focusedName() {
			t.Fatalf("a key reached the group's name: %q focused %v", b.displayName, b.focusedName())
		}
	}
	if b.nickname != "teamXXXX" {
		t.Errorf("alias field = %q, want every typed X in it", b.nickname)
	}
}

func TestAliasName_LongHebrewNameFitsSixtyColumns(t *testing.T) {
	m := aliasModel(t)
	m.width = 60
	book, err := contacts.LoadBook(contacts.DefaultPath(m.cfg))
	if err != nil {
		t.Fatal(err)
	}
	for i := range book.Contacts {
		if book.Contacts[i].PrimaryEmail() == "bob@example.com" {
			book.Contacts[i].Name = "דרור כהן הוא אדם עם שם ארוך מאוד לבדיקת רוחב השורות במסך קטן"
		}
	}
	if err := contacts.SaveBook(contacts.DefaultPath(m.cfg), book); err != nil {
		t.Fatal(err)
	}
	openBobEntry(t, m)
	press(m, "e")
	for _, focus := range []bool{false, true} {
		if focus {
			focusNameField(m)
		}
		view := stripANSI(m.View())
		if !strings.Contains(view, "Name:") {
			t.Fatalf("no Name field at 60 columns:\n%s", view)
		}
		for _, line := range strings.Split(view, "\n") {
			if w := terminal.Cells(line); w > 60 {
				t.Errorf("line is %d cells wide at 60 columns: %q", w, line)
			}
		}
	}
}
