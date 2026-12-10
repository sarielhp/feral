package contacts

import (
	"slices"
	"strings"
	"testing"
)

func TestPullTakesAliasesAndHandMadeContacts(t *testing.T) {
	book := &Book{Contacts: []Contact{
		{ID: "google:1", Name: "Ann", Emails: []string{"ann@x.example"}, Source: "google"},
		{ID: "manual:bob@x.example", Name: "Bob", Emails: []string{"bob@x.example"}, Aliases: []string{"bob"}, Source: "manual"},
	}}
	remote := &Book{Contacts: []Contact{
		// An imported contact there: only the alias the user gave travels.
		{ID: "google:9", Name: "Ann", Emails: []string{"ann@x.example"}, Aliases: []string{"annie"}, Source: "google"},
		{ID: "google:10", Name: "Dan", Emails: []string{"dan@x.example"}, Source: "google"},
		// A hand-made contact this machine lacks, with an alias.
		{ID: "manual:cy@x.example", Name: "Cy", Emails: []string{"cy@x.example"}, Aliases: []string{"cy"}, Source: "manual"},
		// "bob" already names Bob here, so Eve cannot have it.
		{ID: "manual:eve@x.example", Name: "Eve", Emails: []string{"eve@x.example"}, Aliases: []string{"bob"}, Source: "manual"},
		{ID: "mutt:group:team", Name: "team", Emails: []string{"ann@x.example", "bob@x.example"}, Aliases: []string{"team"}},
	}}

	added, kept := Pull(book, remote)

	ann := FindByAddress(book, "ann@x.example")
	if ann == nil || ann.ID != "google:1" || !slices.Equal(ann.Aliases, []string{"annie"}) {
		t.Errorf("Ann = %+v: want this machine's contact with the alias", ann)
	}
	if FindByAddress(book, "dan@x.example") != nil {
		t.Error("an imported contact with nothing the user made was taken")
	}
	cy := FindByAddress(book, "cy@x.example")
	if cy == nil || cy.Source != "manual" || !slices.Equal(cy.Aliases, []string{"cy"}) {
		t.Errorf("Cy = %+v", cy)
	}
	if eve := FindByAddress(book, "eve@x.example"); eve == nil || len(eve.Aliases) != 0 {
		t.Errorf("Eve = %+v: want the contact, without an alias that names Bob", eve)
	}
	if !slices.ContainsFunc(kept, func(l string) bool { return strings.Contains(l, "alias bob") }) {
		t.Errorf("the refused alias was not reported: %v", kept)
	}
	if FindByID(book, "mutt:group:team") != nil {
		t.Error("a group was taken")
	}

	n := len(book.Contacts)
	again, _ := Pull(book, remote)
	if len(again) != 0 || len(book.Contacts) != n {
		t.Errorf("a second pull added %v", again)
	}
	if len(added) == 0 {
		t.Error("nothing was reported as added")
	}
}
