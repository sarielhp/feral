package contactsui

import (
	"slices"
	"testing"

	"github.com/sarielhp/feral/contacts"
)

func exactCompleter() Completer {
	book := &contacts.Book{Contacts: []contacts.Contact{
		{ID: "p1", Name: "Pankaj One", Emails: []string{"p1@x.example"}, Aliases: []string{"pankaj"}},
		{ID: "dc", Name: "Dana Cole", Emails: []string{"dana@x.example"}, Aliases: []string{"dc"}},
		{ID: "js", Name: "Smith, John", Emails: []string{"john@x.example"}},
		{ID: "noaddr", Name: "Noaddr Person", Aliases: []string{"noaddr"}},
		{
			ID: contacts.GroupID("mutt", "team"), Name: "Group: team",
			Emails:    []string{"alice@x.example", "carol@x.example"},
			Nicknames: []string{"team"}, Source: "mutt",
		},
	}}
	history := &contacts.HistoryBook{Entries: []contacts.ScoredContact{
		{Contact: contacts.Contact{Name: "History Only", Emails: []string{"hist@x.example"}}},
	}}
	return Completer{Book: book, History: history}
}

func TestCompleter_ExpandExact(t *testing.T) {
	c := exactCompleter()
	cases := []struct{ name, in, want, wantErr string }{
		{name: "alias exact ignoring case", in: "PANKAJ", want: "Pankaj One <p1@x.example>"},
		{name: "alias is not a prefix", in: "pank", wantErr: "\"pank\" is not an alias, a contact's name or an email address.\nDid you mean the alias \"pankaj\" (Pankaj One <p1@x.example>)?"},
		{name: "alias is not a substring of a name", in: "ankaj", wantErr: "\"ankaj\" is not an alias, a contact's name or an email address.\nDid you mean the alias \"pankaj\" (Pankaj One <p1@x.example>)?"},
		{name: "group alias joins its addresses", in: "TEAM", want: "alice@x.example, carol@x.example"},
		{name: "full name with extra spaces", in: "  dana   cole ", want: "Dana Cole <dana@x.example>"},
		{name: "one whole word of a name", in: "Cole", want: "Dana Cole <dana@x.example>"},
		{name: "name word before a comma", in: "Smith", want: `"Smith, John" <john@x.example>`},
		{name: "address gains the exact contact's name", in: "dana@x.example", want: "Dana Cole <dana@x.example>"},
		{name: "unknown address kept as typed", in: "new@x.example", want: "new@x.example"},
		{name: "explicit name and address kept", in: "Someone Else <dana@x.example>", want: "Someone Else <dana@x.example>"},
		{name: "unknown word", in: "zelda", wantErr: "\"zelda\" is not an alias, a contact's name or an email address.\nSearch the contacts with: feral contacts lookup zelda"},
		{name: "contact with no address by alias", in: "noaddr", wantErr: "\"noaddr\" is not an alias, a contact's name or an email address.\nSearch the contacts with: feral contacts lookup noaddr"},
		{name: "contact with no address by name word", in: "Noaddr", wantErr: "\"Noaddr\" is not an alias, a contact's name or an email address.\nSearch the contacts with: feral contacts lookup Noaddr"},
		{name: "history only person by name word", in: "History", wantErr: "\"History\" is not an alias, a contact's name or an email address.\nSearch the contacts with: feral contacts lookup History"},
		{name: "history only person by full name", in: "History Only", wantErr: "\"History Only\" is not an alias, a contact's name or an email address.\nSearch the contacts with: feral contacts lookup 'History Only'"},
		{name: "empty", in: "  ", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.ExpandExact(tc.in)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Errorf("ExpandExact(%q) err = %v, want %q", tc.in, err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("ExpandExact(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
		})
	}
}

func TestCompleter_ExpandExactAmbiguousNameWord(t *testing.T) {
	c := Completer{Book: &contacts.Book{Contacts: []contacts.Contact{
		{ID: "d1", Name: "Dana One", Emails: []string{"d1@x.example"}},
		{ID: "d2", Name: "Dana Two", Emails: []string{"d2@x.example"}},
	}}}
	_, err := c.ExpandExact("Dana")
	want := `"Dana" matches 2 contacts: Dana One <d1@x.example>, Dana Two <d2@x.example>; use an alias or the address`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestCompleter_ExpandExactAmbiguousAlias(t *testing.T) {
	c := Completer{Book: &contacts.Book{Contacts: []contacts.Contact{
		{ID: "s1", Name: "Shared One", Emails: []string{"s1@x.example"}, Aliases: []string{"shared"}},
		{ID: "s2", Name: "Shared Two", Emails: []string{"s2@x.example"}, Aliases: []string{"shared"}},
	}}}
	_, err := c.ExpandExact("SHARED")
	want := `"SHARED" matches 2 contacts: Shared One <s1@x.example>, Shared Two <s2@x.example>; use an alias or the address`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestCompleter_ExpandExactUnknownSuggestion(t *testing.T) {
	// Both start from exactCompleter with one alias changed: "pa" then
	// matches two contacts, and "pank" matches two aliases of one.
	twoContacts := exactCompleter()
	twoContacts.Book.Contacts[1].Aliases = []string{"paula"}
	severalAliases := exactCompleter()
	severalAliases.Book.Contacts[0].Aliases = []string{"panky", "pankaj"}
	cases := []struct {
		name      string
		completer Completer
		in        string
		wantErr   string
	}{
		{name: "suggestion is case-insensitive", completer: exactCompleter(), in: "PANK", wantErr: "\"PANK\" is not an alias, a contact's name or an email address.\nDid you mean the alias \"pankaj\" (Pankaj One <p1@x.example>)?"},
		{name: "aliases of two contacts give the lookup line", completer: twoContacts, in: "pa", wantErr: "\"pa\" is not an alias, a contact's name or an email address.\nSearch the contacts with: feral contacts lookup pa"},
		{name: "group alias suggestion counts its addresses", completer: exactCompleter(), in: "tea", wantErr: "\"tea\" is not an alias, a contact's name or an email address.\nDid you mean the group alias \"team\" (2 addresses)?"},
		{name: "input with a space is quoted for the shell", completer: exactCompleter(), in: "two words", wantErr: "\"two words\" is not an alias, a contact's name or an email address.\nSearch the contacts with: feral contacts lookup 'two words'"},
		{name: "several matching aliases name the first", completer: severalAliases, in: "pank", wantErr: "\"pank\" is not an alias, a contact's name or an email address.\nDid you mean the alias \"panky\" (Pankaj One <p1@x.example>)?"},
		{name: "a name substring is not suggested", completer: exactCompleter(), in: "col", wantErr: "\"col\" is not an alias, a contact's name or an email address.\nSearch the contacts with: feral contacts lookup col"},
		{name: "no match gives the lookup line", completer: exactCompleter(), in: "nobody", wantErr: "\"nobody\" is not an alias, a contact's name or an email address.\nSearch the contacts with: feral contacts lookup nobody"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.completer.ExpandExact(tc.in)
			if got != "" {
				t.Errorf("ExpandExact(%q) = %q, want no auto-selected recipient", tc.in, got)
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("ExpandExact(%q) err = %v, want %q", tc.in, err, tc.wantErr)
			}
		})
	}
}

func TestCompleter_ExpandAllExact(t *testing.T) {
	c := exactCompleter()
	got, err := c.ExpandAllExact([]string{"pankaj, dc", "new@x.example"})
	want := []string{"Pankaj One <p1@x.example>", "Dana Cole <dana@x.example>", "new@x.example"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("ExpandAllExact = %q, %v; want %q", got, err, want)
	}
	if _, err := c.ExpandAllExact([]string{"pankaj", "zelda"}); err == nil {
		t.Error("ExpandAllExact with an unknown recipient succeeded")
	}
}
