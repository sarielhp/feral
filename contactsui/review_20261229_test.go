package contactsui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/contacts"
)

func TestReviewDec29Secondary(t *testing.T) {
	b := contacts.NewBook()
	b.Contacts = []contacts.Contact{{Emails: []string{"a@example.org", "b@example.org"}}}
	got := toChoices(preselected(b, []string{"b@example.org"}), b)
	if len(got) != 1 || got[0].Email != "b@example.org" {
		t.Fatalf("preselected b, returned %+v", got)
	}
}
func TestReviewDec29PickerOutput(t *testing.T) {
	for _, emails := range [][]string{{"a@example.org", "b@example.org"}, {"b@example.org", "a@example.org"}} {
		b := contacts.NewBook()
		b.Contacts = []contacts.Contact{{Name: "Bob", Emails: emails}}
		selected := preselected(b, []string{"Bob <b@example.org>"})
		for _, format := range []string{FormatRFC, FormatAddr, FormatJSON} {
			var out strings.Builder
			if err := WriteChoices(&out, selected, format, false, b); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "b@example.org") || strings.Contains(out.String(), "a@example.org") {
				t.Errorf("%s: %s", format, out.String())
			}
		}
		if b.Contacts[0].PrimaryEmail() != emails[0] || len(b.Contacts[0].Emails) != 2 {
			t.Fatal("mutated address book")
		}
	}
}
