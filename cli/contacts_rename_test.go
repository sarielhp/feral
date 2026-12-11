package cli

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/sarielhp/feral/contacts"
)

func TestContactsAliasSet_NameRenamesExistingContact(t *testing.T) {
	session, _, errBuf := aliasSession(t, aliasBookWithDrorAndBob())
	if err := execAlias(t, session, "contacts", "alias", "set", "bob@example.com", "bobby", "--name", "Bob Cohen"); err != nil {
		t.Fatalf("set --name: %v\n%s", err, errBuf)
	}
	got := contacts.FindByAddress(savedBook(t, session), "bob@example.com")
	if got == nil || got.Name != "Bob Cohen" || !reflect.DeepEqual(got.Aliases, []string{"bobby"}) {
		t.Fatalf("Bob after set --name = %+v", got)
	}
	if !strings.Contains(errBuf.String(), `Alias "bobby" saved for bob@example.com`) ||
		!strings.Contains(errBuf.String(), `Name of bob@example.com changed to "Bob Cohen"`) {
		t.Errorf("output = %q, want the alias and the name said", errBuf)
	}
}

func TestContactsAliasSet_NameCollisionSavesNeither(t *testing.T) {
	session, _, _ := aliasSession(t, aliasBookWithDrorAndBob())
	path := contacts.DefaultPath(session.Config)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	err = execAlias(t, session, "contacts", "alias", "set", "bob@example.com", "dror", "--name", "Bob Cohen")
	if err == nil || !strings.Contains(err.Error(), "already names Dror Cohen") {
		t.Fatalf("err = %v, want the collision", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("a colliding set --name rewrote contacts.json")
	}
	if got := contacts.FindByAddress(savedBook(t, session), "bob@example.com"); got == nil || got.Name != "Bob Brown" {
		t.Errorf("Bob after the refused set = %+v, want his name kept", got)
	}
}

func TestContactsRename_ByAddressAndByAlias(t *testing.T) {
	session, _, errBuf := aliasSession(t, aliasBookWithDrorAndBob())
	if err := execAlias(t, session, "contacts", "rename", "dror@example.com", "Dror One"); err != nil {
		t.Fatalf("rename by address: %v\n%s", err, errBuf)
	}
	got := contacts.FindByAddress(savedBook(t, session), "dror@example.com")
	if got == nil || got.Name != "Dror One" || !reflect.DeepEqual(got.Aliases, []string{"dror"}) {
		t.Fatalf("Dror after rename by address = %+v", got)
	}
	if !strings.Contains(errBuf.String(), `Name of dror@example.com changed to "Dror One"`) {
		t.Errorf("output = %q, want what changed", errBuf)
	}

	session2, _, errBuf2 := aliasSession(t, aliasBookWithDrorAndBob())
	if err := execAlias(t, session2, "contacts", "rename", "dror", "Dror One"); err != nil {
		t.Fatalf("rename by alias: %v\n%s", err, errBuf2)
	}
	if got := contacts.FindByAddress(savedBook(t, session2), "dror@example.com"); got == nil || got.Name != "Dror One" {
		t.Fatalf("Dror after rename by alias = %+v", got)
	}
	if !strings.Contains(errBuf2.String(), `Name of dror@example.com changed to "Dror One"`) {
		t.Errorf("output = %q, want what changed", errBuf2)
	}
}

func TestContactsRename_RefusalsAndUnchanged(t *testing.T) {
	book := aliasBookWithDrorAndBob()
	book.Contacts = append(book.Contacts, contacts.Contact{
		ID: contacts.GroupID("mutt", "team"), Name: "team",
		Emails: []string{"a@example.com", "b@example.com"}, Nicknames: []string{"team"},
	})
	session, _, errBuf := aliasSession(t, book)
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"contacts", "rename", "dror@example.com", ""}, "the name is empty"},
		{[]string{"contacts", "rename", "nobody@example.com", "Nobody"}, "no contact for"},
		{[]string{"contacts", "rename", "nobody", "Nobody"}, "is not an address or a known alias"},
		{[]string{"contacts", "rename", "team", "New Team"}, "is a group alias"},
		{[]string{"contacts", "rename", "a@example.com", "New Name"}, "a group's name comes from its source"},
	}
	for _, tc := range cases {
		errBuf.Reset()
		if err := execAlias(t, session, tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: err = %v, want %q named", tc.args, err, tc.want)
		}
	}
	if err := execAlias(t, session, "contacts", "rename", "dror@example.com", "Dror Cohen"); err != nil {
		t.Fatalf("rename to the same name: %v\n%s", err, errBuf)
	}
	if !strings.Contains(errBuf.String(), "unchanged") {
		t.Errorf("same-name output = %q, want it said", errBuf)
	}
}

func TestContactsRename_DryRunWritesNothingAndReadOnlySaves(t *testing.T) {
	session, _, errBuf := aliasSession(t, aliasBookWithDrorAndBob())
	path := contacts.DefaultPath(session.Config)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	err = execAlias(t, session, "--dry-run", "contacts", "rename", "dror", "Dror One")
	if err != nil {
		t.Fatalf("rename under --dry-run: %v\n%s", err, errBuf)
	}
	if !strings.Contains(errBuf.String(), "Dry run, not saved") ||
		!strings.Contains(errBuf.String(), `Name of dror@example.com changed to "Dror One"`) {
		t.Errorf("dry-run output = %q, want the reported change", errBuf)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("rename under --dry-run rewrote contacts.json")
	}
	if got := contacts.FindByAddress(savedBook(t, session), "dror@example.com"); got == nil || got.Name != "Dror Cohen" {
		t.Fatalf("Dror after the dry run = %+v, want his name kept", got)
	}

	session2, _, errBuf2 := aliasSession(t, aliasBookWithDrorAndBob())
	if err := execAlias(t, session2, "--read-only", "contacts", "rename", "dror@example.com", "Dror One"); err != nil {
		t.Fatalf("rename under --read-only: %v\n%s", err, errBuf2)
	}
	if got := contacts.FindByAddress(savedBook(t, session2), "dror@example.com"); got == nil || got.Name != "Dror One" {
		t.Fatalf("Dror after the read-only rename = %+v, want the new name", got)
	}
}
