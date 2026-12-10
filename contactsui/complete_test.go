package contactsui

import (
	"slices"
	"testing"

	"github.com/sarielhp/feral/contacts"
)

func completerBook() Completer {
	return Completer{Book: &contacts.Book{Contacts: []contacts.Contact{
		{ID: "bogi", Name: "Bogi Kovacs", Emails: []string{"bogi@example.com"}, Aliases: []string{"bk"}},
		{ID: "bobx", Name: "Bob Extended", Emails: []string{"bob@x.company.example"}},
		{
			ID: contacts.GroupID("mutt", "team"), Name: "Group: team",
			Emails:    []string{"alice@example.com", "carol@example.com"},
			Nicknames: []string{"team"}, Groups: []string{"team"}, Source: "mutt",
		},
	}}}
}

// TestCompleter_ExpandIsTheFirstTab: a recipient given on the command line
// becomes what the first Tab in the To field would make it, except that a
// whole address is never swapped for another one that merely contains it.
func TestCompleter_ExpandIsTheFirstTab(t *testing.T) {
	c := completerBook()
	cases := []struct{ in, want string }{
		{"bogi", c.Candidates("bogi")[0]},
		{"bogi", "Bogi Kovacs <bogi@example.com>"},
		{"bk", "Bogi Kovacs <bogi@example.com>"},
		{"Kovacs", "Bogi Kovacs <bogi@example.com>"},
		{"bogi@example.com", "Bogi Kovacs <bogi@example.com>"},
		{"BOGI@example.com", "Bogi Kovacs <bogi@example.com>"},
		{"bob@x.com", "bob@x.com"},
		{"stranger@example.net", "stranger@example.net"},
		{"Someone Else <bogi@example.com>", "Someone Else <bogi@example.com>"},
		{"nobodyatall", "nobodyatall"},
		{"team", "alice@example.com, carol@example.com"},
		{"  bogi  ", "Bogi Kovacs <bogi@example.com>"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := c.Expand(tc.in); got != tc.want {
			t.Errorf("Expand(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestCompleter_ExpandAllSplitsEachArgument: one argument may name several
// recipients, as -c and -b do.
func TestCompleter_ExpandAllSplitsEachArgument(t *testing.T) {
	got := completerBook().ExpandAll([]string{"bogi, stranger@example.net", "bk"})
	want := []string{"Bogi Kovacs <bogi@example.com>", "stranger@example.net", "Bogi Kovacs <bogi@example.com>"}
	if !slices.Equal(got, want) {
		t.Errorf("ExpandAll = %q, want %q", got, want)
	}
}

// TestCompleter_BlacklistedIsNotSuggested: the blacklist that keeps a sender
// out of Tab's suggestions keeps it out of an expansion too.
func TestCompleter_BlacklistedIsNotSuggested(t *testing.T) {
	c := completerBook()
	c.Blacklist = []string{"bogi@example.com"}
	if got := c.Expand("bogi"); got != "bogi" {
		t.Errorf("Expand(bogi) with Bogi blacklisted = %q, want it kept as typed", got)
	}
}
