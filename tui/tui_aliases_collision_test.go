package tui

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/terminal"

	tea "github.com/charmbracelet/bubbletea"
)

// The naming stage warns while a typed nickname collides, refuses it on
// Enter, and on Ctrl+O renames the other holder's alias away and saves.

// collisionModel is aliasModel with Dror Cohen holding the alias dror and
// Bob Brown holding none, its book saved and the browser opened on Bob's
// entry in the naming stage.
func collisionModel(t *testing.T) *tuiModel {
	t.Helper()
	m := aliasModel(t)
	book, err := contacts.LoadBook(contacts.DefaultPath(m.cfg))
	if err != nil {
		t.Fatal(err)
	}
	book.Contacts = append(book.Contacts, contacts.Contact{
		ID: "3", Name: "Dror Cohen", Emails: []string{"dror@example.com"},
		Aliases: []string{"dror"}, Source: "manual",
	})
	if saveErr := contacts.SaveBook(contacts.DefaultPath(m.cfg), book); saveErr != nil {
		t.Fatal(saveErr)
	}
	openBobEntry(t, m)
	press(m, "e")
	if m.aliasView == nil || !m.aliasView.nickStage {
		t.Fatalf("naming stage not open: %+v", m.aliasView)
	}
	return m
}

func pressCtrl(m *tuiModel, kt tea.KeyType) {
	m.Update(tea.KeyMsg{Type: kt})
}

func aliasesOf(t *testing.T, m *tuiModel, addr string) []string {
	t.Helper()
	book, err := contacts.LoadBook(contacts.DefaultPath(m.cfg))
	if err != nil {
		t.Fatal(err)
	}
	if c := contacts.FindByAddress(book, addr); c != nil {
		return c.Aliases
	}
	return nil
}

func TestAliasCollision_WarningWhileTypingAndGoneWhenClear(t *testing.T) {
	m := collisionModel(t)
	m.width = 130
	retypeNickname(m, "dror")
	view := stripANSI(m.View())
	if !strings.Contains(view, `⚠ "dror" already names Dror Cohen`) {
		t.Fatalf("no collision warning while typing dror:\n%s", view)
	}
	if !strings.Contains(view, "Ctrl+O: rename theirs to dror_old") {
		t.Fatalf("warning does not offer the rename:\n%s", view)
	}
	retypeNickname(m, "bobby")
	if view := stripANSI(m.View()); strings.Contains(view, "already names") {
		t.Fatalf("warning stayed after the collision cleared:\n%s", view)
	}
	// Ctrl+O without a collision does nothing: the stage stays, unsaved.
	before := bookBytes(t, m)
	pressCtrl(m, tea.KeyCtrlO)
	if !m.aliasView.nickStage || m.aliasView.nickname != "bobby" {
		t.Fatalf("stage = %+v, want it still naming bobby", m.aliasView)
	}
	if !bytes.Equal(bookBytes(t, m), before) {
		t.Fatal("Ctrl+O without a collision wrote contacts.json")
	}
}

func TestAliasCollision_EnterRefusesAndStays(t *testing.T) {
	m := collisionModel(t)
	retypeNickname(m, "dror")
	before := bookBytes(t, m)
	press(m, "enter")
	b := m.aliasView
	if !b.nickStage {
		t.Fatal("Enter on a collision closed the naming stage")
	}
	if !strings.Contains(b.status, "already names Dror Cohen") {
		t.Fatalf("status = %q, want the collision named", b.status)
	}
	if !bytes.Equal(bookBytes(t, m), before) {
		t.Fatal("Enter on a collision wrote contacts.json")
	}
}

func TestAliasCollision_CtrlOSavesBothAndShowsStatus(t *testing.T) {
	m := collisionModel(t)
	retypeNickname(m, "dror")
	pressCtrl(m, tea.KeyCtrlO)
	b := m.aliasView
	if b == nil || b.nickStage {
		t.Fatalf("after Ctrl+O: %+v, want back at Bob's entry", b)
	}
	want := `Alias "dror" saved for bob@example.com; Dror Cohen's alias renamed to "dror_old"`
	if b.status != want {
		t.Fatalf("status = %q, want %q", b.status, want)
	}
	if got := aliasesOf(t, m, "bob@example.com"); !slices.Equal(got, []string{"dror"}) {
		t.Errorf("Bob's aliases = %v, want [dror]", got)
	}
	if got := aliasesOf(t, m, "dror@example.com"); !slices.Equal(got, []string{"dror_old"}) {
		t.Errorf("Dror's aliases = %v, want [dror_old]", got)
	}
}

func TestAliasCollision_CtrlODryRunSavesNothing(t *testing.T) {
	m := collisionModel(t)
	retypeNickname(m, "dror")
	m.cfg.DryRun = true
	before := bookBytes(t, m)
	pressCtrl(m, tea.KeyCtrlO)
	if !bytes.Equal(bookBytes(t, m), before) {
		t.Fatal("Ctrl+O under --dry-run wrote contacts.json")
	}
	b := m.aliasView
	if !b.nickStage {
		t.Fatal("a dry run closed the naming stage")
	}
	if !strings.Contains(b.status, "Dry run, not saved") || !strings.Contains(b.status, "dror_old") {
		t.Fatalf("status = %q, want the dry-run report naming the rename", b.status)
	}
}

func TestAliasList_CtrlEEditsHighlightedRow(t *testing.T) {
	m := aliasModel(t)
	press(m, "f6")
	press(m, "down") // Bob, after Alice
	pressCtrl(m, tea.KeyCtrlE)
	b := m.aliasView
	if b == nil || !b.nickStage || b.picked.PrimaryEmail() != "bob@example.com" {
		t.Fatalf("Ctrl+E = %+v, want the naming stage for Bob", b)
	}
	if b.renaming != "" || b.nickname != "bob-brown" {
		t.Fatalf("renaming %q nickname %q, want an add starting from bob-brown", b.renaming, b.nickname)
	}
	// Saving returns to the list, not to an entry window.
	press(m, "enter")
	if b.nickStage || b.detail != nil || b.adding {
		t.Fatalf("after save: stage %v detail %v adding %v", b.nickStage, b.detail != nil, b.adding)
	}
	if got := bobAliases(t, m); !slices.Equal(got, []string{"bob-brown"}) {
		t.Fatalf("Bob's aliases = %v, want [bob-brown]", got)
	}
	// A row holding an alias edits that alias, starting from it.
	pressCtrl(m, tea.KeyCtrlE)
	if b.renaming != "bob-brown" || b.nickname != "bob-brown" {
		t.Fatalf("Ctrl+E on an aliased row = renaming %q nickname %q", b.renaming, b.nickname)
	}

	// A harvested-history row is not in the book: Ctrl+E adds for it.
	m2 := aliasModel(t)
	press(m2, "f6")
	m2.aliasView.results = []contacts.Contact{
		{Name: "Harriet Harvest", Emails: []string{"harriet@example.com"}, Source: "history"},
	}
	m2.aliasView.cursor = 0
	pressCtrl(m2, tea.KeyCtrlE)
	b2 := m2.aliasView
	if !b2.nickStage || b2.renaming != "" || b2.picked.PrimaryEmail() != "harriet@example.com" {
		t.Fatalf("Ctrl+E on a harvested row = %+v, want an add for it", b2)
	}
}

func TestAliasAdd_PrefillAndEmptyWhenColliding(t *testing.T) {
	// Uncollided: the name as an alias, and Ctrl+U clears it as prompts do.
	m := aliasModel(t)
	press(m, "f6")
	press(m, "ctrl+n")
	press(m, "down") // Bob
	press(m, "enter")
	if got := m.aliasView.nickname; got != "bob-brown" {
		t.Fatalf("prefilled nickname = %q, want bob-brown", got)
	}
	pressCtrl(m, tea.KeyCtrlU)
	if got := m.aliasView.nickname; got != "" {
		t.Fatalf("Ctrl+U left %q, want it cleared", got)
	}
	typeInto(m, "bobby")
	if got := m.aliasView.nickname; got != "bobby" {
		t.Fatalf("nickname after Ctrl+U and typing = %q", got)
	}

	// Colliding suggestion: the prompt starts empty.
	m2 := aliasModel(t)
	book, err := contacts.LoadBook(contacts.DefaultPath(m2.cfg))
	if err != nil {
		t.Fatal(err)
	}
	book.Contacts[0].Aliases = []string{"bob-brown"} // Alice takes bob-brown
	book.Contacts[0].Source = "manual"
	if saveErr := contacts.SaveBook(contacts.DefaultPath(m2.cfg), book); saveErr != nil {
		t.Fatal(saveErr)
	}
	press(m2, "f6")
	press(m2, "ctrl+n")
	press(m2, "down") // Bob
	press(m2, "enter")
	if got := m2.aliasView.nickname; got != "" {
		t.Fatalf("colliding suggestion prefilled %q, want empty", got)
	}

	// No name: the address's local part.
	m3 := aliasModel(t)
	book3, err := contacts.LoadBook(contacts.DefaultPath(m3.cfg))
	if err != nil {
		t.Fatal(err)
	}
	book3.Contacts = append(book3.Contacts, contacts.Contact{ID: "9", Emails: []string{"noname@example.com"}})
	if saveErr := contacts.SaveBook(contacts.DefaultPath(m3.cfg), book3); saveErr != nil {
		t.Fatal(saveErr)
	}
	press(m3, "f6")
	press(m3, "ctrl+n")
	typeInto(m3, "noname")
	press(m3, "enter")
	if got := m3.aliasView.nickname; got != "noname" {
		t.Fatalf("a nameless contact prefilled %q, want its local part noname", got)
	}
}

func TestAliasCollision_WarningFitsSixtyColumnsWithHebrewHolder(t *testing.T) {
	m := aliasModel(t)
	m.width = 60
	book, err := contacts.LoadBook(contacts.DefaultPath(m.cfg))
	if err != nil {
		t.Fatal(err)
	}
	book.Contacts = append(book.Contacts, contacts.Contact{
		ID: "3", Name: "דרור כהן", Emails: []string{"dror@example.com"},
		Aliases: []string{"dror"}, Source: "manual",
	})
	if saveErr := contacts.SaveBook(contacts.DefaultPath(m.cfg), book); saveErr != nil {
		t.Fatal(saveErr)
	}
	openBobEntry(t, m)
	press(m, "e")
	retypeNickname(m, "dror")
	view := stripANSI(m.View())
	if !strings.Contains(view, "already names") {
		t.Fatalf("no warning for the Hebrew holder:\n%s", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if w := terminal.Cells(line); w > 60 {
			t.Errorf("line is %d cells wide at 60 columns: %q", w, line)
		}
	}
}
