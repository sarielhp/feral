package contacts

import (
	"strings"
	"testing"
)

// brokenMutt is the shapes the mutt importer misreads, as they appear in a
// real alias file.
const brokenMutt = `alias micha  Micha Sharir <micha@example.org>alias sarahw Sarah W <sarah@example.org>
alias sarahww Sarah W <sarah@example.org>
alias geo <a@example.org> <b@example.org> <c@example.org>
alias judith \"judith@example.org\" <judith@example.org>
alias fine Fine Person <fine@example.org>
`

// brokenBook imports brokenMutt into a book, as import-mutt would.
func brokenBook(t *testing.T) (*Book, []Contact) {
	t.Helper()
	imported, err := ParseMuttAliases(strings.NewReader(brokenMutt), "mutt")
	if err != nil {
		t.Fatalf("ParseMuttAliases: %v", err)
	}
	book := NewBook()
	UpdateSource(book, "mutt", imported)
	return book, imported
}

func fixable(problems []Problem) []string {
	var ids []string
	for _, p := range problems {
		if p.Fixable() {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

func TestCheck_FindsWhatTheImporterMisread(t *testing.T) {
	book, _ := brokenBook(t)
	got := strings.Join(fixable(Check(book)), " ")
	if got != "mutt:geo mutt:judith mutt:micha" {
		t.Errorf("fixable problems %q, want geo, judith and micha", got)
	}
}

func TestFix_RepairsAndSurvivesReimport(t *testing.T) {
	book, imported := brokenBook(t)
	for _, o := range Fix(book) {
		if o.Fixable() && !o.Fixed {
			t.Fatalf("%s not fixed: %v", o.ID, o.Err)
		}
	}
	check := func(when string) {
		t.Helper()
		if left := Check(book); len(left) != 0 {
			t.Fatalf("%s: problems left: %+v", when, left)
		}
		micha := FindByID(book, "mutt:micha")
		if micha.Name != "Micha Sharir" || strings.Join(micha.Emails, ",") != "micha@example.org" {
			t.Errorf("%s: micha is %q %v", when, micha.Name, micha.Emails)
		}
		if h := AliasHolder(book, "sarahw", ""); h == nil || h.PrimaryEmail() != "sarah@example.org" {
			t.Errorf("%s: sarahw names %+v, want sarah", when, h)
		}
		geo := AliasHolder(book, "geo", "")
		if geo == nil || !geo.IsGroup() || len(geo.Emails) != 3 {
			t.Errorf("%s: geo is %+v, want a group of three", when, geo)
		}
		if j := FindByID(book, "mutt:judith"); j.Name != "judith@example.org" {
			t.Errorf("%s: judith named %q", when, j.Name)
		}
	}
	check("after the fix")
	// The source still says the wrong thing; the repairs are the user's.
	UpdateSource(book, "mutt", imported)
	check("after a re-import")
}

func TestFix_KeepsAliasesAndNotes(t *testing.T) {
	book := NewBook()
	book.Contacts = []Contact{{ID: "mutt:x", Name: "X Person <x@example.org>", Emails: []string{"x@example.org"},
		Nicknames: []string{"x"}, Aliases: []string{"exx"}, Notes: "keep me", Source: "mutt"}}
	Fix(book)
	c := FindByID(book, "mutt:x")
	if c.Name != "X Person" || c.Notes != "keep me" || strings.Join(c.Aliases, ",") != "exx" {
		t.Errorf("got %+v", c)
	}
}

func TestFix_FailedRepairLeavesBookUnchanged(t *testing.T) {
	book := NewBook()
	book.Contacts = []Contact{
		{ID: "mutt:geo", Name: "<a@example.org> <b@example.org>", Emails: []string{"b@example.org"},
			Nicknames: []string{"geo"}, Source: "mutt"},
		// Holds "geo" too, so the group cannot take it.
		{ID: "manual:g@example.org", Name: "G", Emails: []string{"g@example.org"}, Aliases: []string{"geo"}, Source: SourceManual},
	}
	outcomes := Fix(book)
	var geo Outcome
	for _, o := range outcomes {
		if o.ID == "mutt:geo" {
			geo = o
		}
	}
	if geo.Fixed || geo.Err == nil {
		t.Fatalf("want the geo repair to fail, got %+v", geo)
	}
	if len(book.Contacts) != 2 || len(book.Hidden) != 0 || FindByID(book, "mutt:geo") == nil {
		t.Errorf("book changed by a failed repair: %+v hidden %+v", book.Contacts, book.Hidden)
	}
}

func TestCheck_ReportsWhatOnlyTheUserCanFix(t *testing.T) {
	book := NewBook()
	book.Contacts = []Contact{
		{ID: "manual:a", Name: "A", Emails: []string{"not an address"}, Aliases: []string{"same"}, Source: SourceManual},
		{ID: "manual:b", Name: "B", Emails: []string{"b@example.org"}, Aliases: []string{"Same"}, Source: SourceManual},
		{ID: "manual:c", Name: "C", Source: SourceManual},
	}
	problems := Check(book)
	if len(problems) != 3 || len(fixable(problems)) != 0 {
		t.Fatalf("want three report-only problems, got %+v", problems)
	}
	before := len(book.Contacts)
	Fix(book)
	if len(book.Contacts) != before || book.Contacts[0].Emails[0] != "not an address" {
		t.Errorf("Fix touched a report-only problem: %+v", book.Contacts)
	}
}
