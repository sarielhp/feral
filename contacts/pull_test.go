package contacts

import (
	"slices"
	"testing"
)

func TestPullAddsOnlyHandMadeContactsWithoutAliases(t *testing.T) {
	book := &Book{Contacts: []Contact{
		{ID: "google:1", Name: "Ann", Emails: []string{"ann@x.example"}, Source: "google"},
		{ID: "manual:bob@x.example", Name: "Bob", Emails: []string{"bob@x.example"}, Aliases: []string{"bob"}, Source: "manual"},
	}}
	remote := &Book{Contacts: []Contact{
		// An imported contact there: neither it nor its alias is taken.
		{ID: "google:9", Name: "Ann", Emails: []string{"ann@x.example"}, Aliases: []string{"annie"}, Source: "google"},
		{ID: "google:10", Name: "Dan", Emails: []string{"dan@x.example"}, Source: "google"},
		// A hand-made contact this machine lacks arrives without its alias.
		{ID: "manual:cy@x.example", Name: "Cy", Emails: []string{"cy@x.example"}, Aliases: []string{"cy"}, Source: "manual"},
		{ID: "manual:eve@x.example", Name: "Eve", Emails: []string{"eve@x.example"}, Aliases: []string{"bob"}, Source: "manual"},
		{ID: "mutt:group:team", Name: "team", Emails: []string{"ann@x.example", "bob@x.example"}, Aliases: []string{"team"}},
	}}

	added, kept := Pull(book, remote)

	ann := FindByAddress(book, "ann@x.example")
	if ann == nil || ann.ID != "google:1" || len(ann.Aliases) != 0 {
		t.Errorf("Ann = %+v: want this machine's contact with no alias added", ann)
	}
	if FindByAddress(book, "dan@x.example") != nil {
		t.Error("an imported contact with nothing the user made was taken")
	}
	for _, name := range []string{"cy@x.example", "eve@x.example"} {
		c := FindByAddress(book, name)
		if c == nil || c.Source != "manual" || len(c.Aliases) != 0 {
			t.Errorf("%s = %+v: want a manual contact with no alias", name, c)
		}
	}
	if len(kept) != 0 {
		t.Errorf("kept = %v; no alias travels any more", kept)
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
	if !slices.ContainsFunc(added, func(s string) bool { return s == "contact Cy <cy@x.example>" }) {
		t.Errorf("added = %v; want Cy's contact reported", added)
	}
}
