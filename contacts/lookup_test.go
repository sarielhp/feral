package contacts

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// lookupBook holds twelve contacts that mention "dror" only in an address,
// listed before the one whose alias is exactly "dror".
func lookupBook() *Book {
	book := NewBook()
	for i := range 12 {
		book.Contacts = append(book.Contacts, Contact{
			Name:   fmt.Sprintf("Zed %02d", i),
			Emails: []string{fmt.Sprintf("list%02d-dror@example.org", i)},
		})
	}
	book.Contacts = append(book.Contacts,
		Contact{Name: "Someone Else", Emails: []string{"se@example.org"}, Nicknames: []string{"drorhelper"}},
		Contact{Name: "Dror Example", Emails: []string{"d1@example.org", "d2@example.net"}, Aliases: []string{"dror"}},
		Contact{Name: "Avi Drori", Emails: []string{"avi@example.org"}},
	)
	return book
}

func TestLookup_RanksBeforeCapping(t *testing.T) {
	shown, total := Lookup(lookupBook(), nil, "Dror", DefaultLookupLimit)
	if total != 15 {
		t.Fatalf("total = %d, want 15", total)
	}
	if len(shown) != DefaultLookupLimit {
		t.Fatalf("shown %d, want %d", len(shown), DefaultLookupLimit)
	}
	want := []string{"Dror Example", "Someone Else", "Avi Drori", "Zed 00"}
	for i, name := range want {
		if shown[i].Name != name {
			t.Errorf("shown[%d] = %q, want %q", i, shown[i].Name, name)
		}
	}
}

func TestLookup_NoLimitShowsAll(t *testing.T) {
	shown, total := Lookup(lookupBook(), nil, "dror", 0)
	if len(shown) != total || total != 15 {
		t.Errorf("shown %d of %d, want all 15", len(shown), total)
	}
}

func TestLookup_NoMatch(t *testing.T) {
	shown, total := Lookup(lookupBook(), nil, "nobody", DefaultLookupLimit)
	if total != 0 || len(shown) != 0 {
		t.Errorf("got %d of %d, want none", len(shown), total)
	}
}

func TestLookup_DoesNotReorderBook(t *testing.T) {
	book := lookupBook()
	Lookup(book, nil, "dror", 3)
	if book.Contacts[0].Name != "Zed 00" {
		t.Errorf("book reordered: first is %q", book.Contacts[0].Name)
	}
}

func TestFormatCards(t *testing.T) {
	var buf bytes.Buffer
	FormatCards(&buf, []Contact{
		{Name: "Dror Example", Emails: []string{"d1@example.org", "d2@example.net"}, Aliases: []string{"dror"},
			Groups: []string{"algo"}, Source: "mutt", Notes: "met at\nSoCG"},
		{ID: GroupID("mutt", "team"), Emails: []string{"a@example.org", "b@example.org"}},
	})
	out := buf.String()
	for _, want := range []string{
		"Dror Example\n", "  d1@example.org\n", "  d2@example.net\n", "aliases: dror\n",
		"groups:  algo\n", "source:  mutt\n", "notes:   met at SoCG\n",
		"a@example.org  [group]\n", "  b@example.org\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestLookup_HarvestedAddresses(t *testing.T) {
	book := NewBook()
	book.Contacts = []Contact{
		{Name: "Dror Book", Emails: []string{"book@example.org"}},
		{ID: GroupID("mutt", "geo"), Name: "Group: geo", Emails: []string{"member@example.org"}},
	}
	history := &HistoryBook{Entries: []ScoredContact{
		{Contact: Contact{Name: "Dror Rare", Emails: []string{"rare@example.org"}}, Frequency: 1},
		{Contact: Contact{Name: "Dror Book", Emails: []string{"BOOK@example.org"}}, Frequency: 9},
		{Contact: Contact{Name: "Dror Member", Emails: []string{"member@example.org"}}, Frequency: 2},
		{Contact: Contact{Name: "Dror Often", Emails: []string{"often@example.org"}}, Frequency: 7},
		{Contact: Contact{Name: "Nobody", Emails: []string{"x@example.org"}}, Frequency: 50},
	}}
	shown, total := Lookup(book, history, "dror", 0)
	var got []string
	for _, c := range shown {
		got = append(got, c.PrimaryEmail())
	}
	want := []string{"book@example.org", "often@example.org", "member@example.org", "rare@example.org"}
	if total != len(want) || strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("got %v (total %d), want %v", got, total, want)
	}
}
