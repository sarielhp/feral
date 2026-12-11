package contacts

import (
	"reflect"
	"strings"
	"testing"
)

func TestRename_ManualInPlace(t *testing.T) {
	book := NewBook()
	if _, err := AddContact(book, "Dror One", []string{"dror@example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SetAlias(book, "dror@example.com", "", "", "dror"); err != nil {
		t.Fatal(err)
	}
	c, err := Rename(book, "dror@example.com", "  Dror Cohen  ")
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "Dror Cohen" || c.Origin != nil || c.Edits != nil {
		t.Errorf("renamed = %+v, want an in-place manual rename", c)
	}
	if !reflect.DeepEqual(c.Aliases, []string{"dror"}) || !reflect.DeepEqual(c.Emails, []string{"dror@example.com"}) {
		t.Errorf("rename changed more than the name: %+v", c)
	}
}

func TestRename_ImportedSurvivesReimport(t *testing.T) {
	book := &Book{Contacts: []Contact{googleAlice()}}
	c, err := Rename(book, "alice@example.com", "Alice A. Adams")
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "Alice A. Adams" || !c.IsEdited() || c.Origin == nil || c.Origin.Name != "Alice Adams" {
		t.Fatalf("renamed imported contact = %+v", c)
	}
	if !reflect.DeepEqual(c.Emails, []string{"alice@example.com"}) || !reflect.DeepEqual(c.Groups, []string{"friends"}) {
		t.Errorf("rename changed more than the name: %+v", c)
	}
	UpdateSource(book, "google:work", []Contact{googleAlice()})
	got := FindByAddress(book, "alice@example.com")
	if got == nil || got.Name != "Alice A. Adams" {
		t.Fatalf("after re-import of the same source data = %+v, want the new name kept", got)
	}
}

func TestRename_Refusals(t *testing.T) {
	book := NewBook()
	if _, err := AddContact(book, "Dror One", []string{"dror@example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := AddGroup(book, "Team", []string{"a@example.com", "b@example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Rename(book, "a@example.com", "New Name"); err == nil ||
		!strings.Contains(err.Error(), "a group's name comes from its source") {
		t.Errorf("renaming a group member err = %v, want the group refusal", err)
	}
	if _, err := Rename(book, "dror@example.com", "   "); err == nil ||
		!strings.Contains(err.Error(), "the name is empty") {
		t.Errorf("empty rename err = %v, want the empty refusal", err)
	}
	if _, err := Rename(book, "nobody@example.com", "Nobody"); err == nil ||
		!strings.Contains(err.Error(), "nobody@example.com") {
		t.Errorf("unknown address err = %v, want it named", err)
	}
	if got := FindByAddress(book, "dror@example.com"); got == nil || got.Name != "Dror One" {
		t.Errorf("a refused rename changed the contact: %+v", got)
	}
}

func TestRename_SameNameIsNoOp(t *testing.T) {
	manual := NewBook()
	if _, err := AddContact(manual, "Dror One", []string{"dror@example.com"}); err != nil {
		t.Fatal(err)
	}
	before := manual.Contacts[0]
	c, err := Rename(manual, "dror@example.com", " Dror One ")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*c, before) {
		t.Errorf("same-name rename changed the manual contact: %+v", c)
	}

	imported := &Book{Contacts: []Contact{googleAlice()}}
	c, err = Rename(imported, "alice@example.com", "Alice Adams")
	if err != nil {
		t.Fatal(err)
	}
	if c.IsEdited() || c.Origin != nil || c.Edits != nil {
		t.Errorf("same-name rename left an overlay on the imported contact: %+v", c)
	}
}
