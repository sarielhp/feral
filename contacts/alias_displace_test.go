package contacts

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"
)

func displaceBook() *Book {
	b := NewBook()
	b.Contacts = []Contact{
		{ID: "dror", Name: "Dror Cohen", Emails: []string{"dror@example.com"}, Aliases: []string{"dror"}, Source: "manual"},
		{ID: "bob", Name: "Bob Brown", Emails: []string{"bob@example.com"}, Source: "manual"},
	}
	return b
}

func TestDisplaceAlias_RenamesToOld(t *testing.T) {
	book := displaceBook()
	renamedTo, holder, err := DisplaceAlias(book, "DROR")
	if err != nil {
		t.Fatal(err)
	}
	if renamedTo != "DROR_old" {
		t.Errorf("renamedTo = %q, want DROR_old (the nickname as given, suffixed)", renamedTo)
	}
	if holder == nil || holder.PrimaryEmail() != "dror@example.com" {
		t.Fatalf("holder = %+v, want Dror Cohen", holder)
	}
	if !reflect.DeepEqual(book.Contacts[0].Aliases, []string{"DROR_old"}) {
		t.Fatalf("holder aliases = %v, want [DROR_old]", book.Contacts[0].Aliases)
	}
}

func TestDisplaceAlias_RenamesToOld2WhenOldTaken(t *testing.T) {
	book := displaceBook()
	book.Contacts = append(book.Contacts, Contact{ID: "old", Name: "Olga Old", Emails: []string{"olga@example.com"}, Aliases: []string{"dror_old"}, Source: "manual"})
	book.Contacts = append(book.Contacts, Contact{ID: "old2", Name: "Omar Older", Emails: []string{"omar@example.com"}, Aliases: []string{"dror_old2"}, Source: "manual"})

	renamedTo, holder, err := DisplaceAlias(book, "dror")
	if err != nil {
		t.Fatal(err)
	}
	if renamedTo != "dror_old3" {
		t.Errorf("renamedTo = %q, want dror_old3, the first free _old name", renamedTo)
	}
	if holder == nil || !reflect.DeepEqual(holder.Aliases, []string{"dror_old3"}) {
		t.Fatalf("holder = %+v", holder)
	}
	if got := book.Contacts[2].Aliases; !reflect.DeepEqual(got, []string{"dror_old"}) {
		t.Errorf("the contact already holding dror_old was renamed: %v", got)
	}
}

func TestDisplaceAlias_RefusesSourceNickname(t *testing.T) {
	book := NewBook()
	book.Contacts = []Contact{
		{ID: "alice", Name: "Alice Adams", Emails: []string{"alice@example.com"}, Nicknames: []string{"ali"}, Source: "google"},
	}
	renamedTo, holder, err := DisplaceAlias(book, "ALI")
	if err == nil {
		t.Fatal("a source-only nickname was displaced")
	}
	if renamedTo != "" || holder != nil {
		t.Errorf("renamedTo = %q, holder = %+v; want both empty on refusal", renamedTo, holder)
	}
	if !strings.Contains(err.Error(), `"ALI" comes from google and cannot be renamed here`) {
		t.Errorf("error = %q, want it to name the source", err)
	}
	if len(book.Contacts[0].Aliases) != 0 || !reflect.DeepEqual(book.Contacts[0].Nicknames, []string{"ali"}) {
		t.Errorf("a refused displacement changed the contact: %+v", book.Contacts[0])
	}
}

func TestDisplaceAlias_NoHolderIsAnError(t *testing.T) {
	renamedTo, holder, err := DisplaceAlias(displaceBook(), "nobody")
	if err == nil || !strings.Contains(err.Error(), `no contact answers to "nobody"`) {
		t.Fatalf("err = %v, want a no-holder error naming the nickname", err)
	}
	if renamedTo != "" || holder != nil {
		t.Errorf("renamedTo = %q, holder = %+v", renamedTo, holder)
	}
}

func TestSetAliasDisplacing_SavesBothTogetherThroughUpdate(t *testing.T) {
	path := t.TempDir() + "/contacts.json"
	if err := SaveBook(path, displaceBook()); err != nil {
		t.Fatal(err)
	}
	var renamedTo string
	var created bool
	if _, err := Update(path, func(book *Book) error {
		_, isNew, displaced, err := SetAliasDisplacing(book, "bob@example.com", "Bob Brown", "", "dror")
		renamedTo, created = displaced, isNew
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if renamedTo != "dror_old" {
		t.Errorf("renamedTo = %q, want dror_old", renamedTo)
	}
	if created {
		t.Error("Bob was already a contact")
	}
	book, err := LoadBook(path)
	if err != nil {
		t.Fatal(err)
	}
	dror := FindByAddress(book, "dror@example.com")
	bob := FindByAddress(book, "bob@example.com")
	if dror == nil || !reflect.DeepEqual(dror.Aliases, []string{"dror_old"}) {
		t.Errorf("Dror after save = %+v, want dror_old", dror)
	}
	if bob == nil || !reflect.DeepEqual(bob.Aliases, []string{"dror"}) {
		t.Errorf("Bob after save = %+v, want dror", bob)
	}
	// Without a collision nothing is displaced.
	if _, _, displaced, err := SetAliasDisplacing(book, "bob@example.com", "", "dror", "bobby"); err != nil || displaced != "" {
		t.Errorf("an uncollided set displaced %q (err %v)", displaced, err)
	}
}

func TestSetAliasDisplacing_FailureLeavesBookUnchangedOnDisk(t *testing.T) {
	// Dror answers to dror both as his own alias and as a source nickname:
	// displacing the alias still leaves the source nickname colliding, so
	// the set that follows is refused.
	book := displaceBook()
	book.Contacts[0].Nicknames = []string{"dror"}
	book.Contacts[0].Source = "google"
	path := t.TempDir() + "/contacts.json"
	if err := SaveBook(path, book); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, updErr := Update(path, func(b *Book) error {
		_, _, _, setErr := SetAliasDisplacing(b, "bob@example.com", "", "", "dror")
		return setErr
	}); updErr == nil {
		t.Fatal("setting an alias a source nickname still holds was accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("a failed displacing set rewrote the book on disk:\n%s\nwant\n%s", after, before)
	}
	// In memory the displacement is rolled back too.
	loaded, err := LoadBook(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, setErr := SetAliasDisplacing(loaded, "bob@example.com", "", "", "dror"); setErr == nil {
		t.Fatal("accepted in memory")
	}
	if got := FindByAddress(loaded, "dror@example.com"); got == nil || !reflect.DeepEqual(got.Aliases, []string{"dror"}) {
		t.Errorf("in-memory book after failure = %+v, want dror restored", got)
	}
}
