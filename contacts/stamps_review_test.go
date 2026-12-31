package contacts

import (
	"slices"
	"testing"
	"time"
)

var reviewNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func reviewAliases(t *testing.T, path, id string) []string {
	t.Helper()
	book, err := LoadBook(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range book.Contacts {
		if c.ID == id {
			return c.Aliases
		}
	}
	t.Fatalf("no contact %s", id)
	return nil
}

// A group's name is local: neither a deletion nor a person given the same
// alias elsewhere takes it, and the person waits in Pending.
func TestStampsNeverTakeAGroupsAlias(t *testing.T) {
	stampTestPin(t, reviewNow, "here")
	group := Contact{ID: "manual:group:team", Name: "team", Emails: []string{"a@x.example", "b@x.example"}, Aliases: []string{"team"}}
	for name, tc := range map[string]struct {
		stamp   AliasStamp
		pending bool
	}{
		"deleted": {AliasStamp{Alias: "team", Deleted: true, Time: reviewNow}, false},
		"live":    {AliasStamp{Alias: "team", Address: "p@x.example", Time: reviewNow}, true},
	} {
		t.Run(name, func(t *testing.T) {
			path := stampTestPath(t)
			stampTestSeed(t, path, &Book{Contacts: []Contact{group}})
			if _, _, err := UpdateWithStamps(path, map[string]AliasStamp{"team": tc.stamp}); err != nil {
				t.Fatal(err)
			}
			if got := reviewAliases(t, path, group.ID); !slices.Equal(got, []string{"team"}) {
				t.Errorf("the group's aliases = %q, want its name kept", got)
			}
			book, _ := LoadBook(path)
			if _, pending := book.AliasStamps.Pending["team"]; pending != tc.pending {
				t.Errorf("pending = %v, want %v", pending, tc.pending)
			}
		})
	}
}

// A winner that differs only in its name asks nothing of the book: an alias
// parked in Pending stays on its contact rather than moving to the dead
// address the entry still names.
func TestNameOnlyWinnerLeavesAPendingAliasAlone(t *testing.T) {
	stampTestPin(t, reviewNow, "here")
	path := stampTestPath(t)
	stampTestSeed(t, path, &Book{Contacts: []Contact{{ID: "google:p1", Name: "Cy", Emails: []string{"old@x.example"}, Aliases: []string{"cy"}}}})
	if _, err := UpdateNoStamp(path, func(b *Book) error {
		b.Contacts[0].Emails = []string{"new@x.example"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	changed, refused, err := UpdateWithStamps(path, map[string]AliasStamp{"cy": {Alias: "cy", Address: "old@x.example", Name: "Cyrus"}})
	if err != nil || len(changed)+len(refused) != 0 {
		t.Errorf("changed %q, refused %q, err %v; want nothing", changed, refused, err)
	}
	if got := reviewAliases(t, path, "google:p1"); !slices.Equal(got, []string{"cy"}) {
		t.Errorf("aliases = %q, want cy kept", got)
	}
	book, _ := LoadBook(path)
	if len(book.Contacts) != 1 || book.AliasStamps.Entries["cy"].Name != "Cyrus" || book.AliasStamps.Pending["cy"].Name != "Cyrus" {
		t.Errorf("contacts %d, table %+v", len(book.Contacts), book.AliasStamps)
	}
}

// A first address that is no address does not re-stamp the alias every run,
// so a deletion made elsewhere since still wins.
func TestUnusableFirstAddressIsStampedOnce(t *testing.T) {
	stampTestPin(t, reviewNow, "here")
	path := stampTestPath(t)
	stampTestSeed(t, path, &Book{Contacts: []Contact{{ID: "google:p1", Emails: []string{"bob at x", "bob@x.example"}, Aliases: []string{"bob"}}}})
	book, err := Update(path, func(*Book) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if e := book.AliasStamps.Entries["bob"]; e.Address != "bob@x.example" || !e.Time.IsZero() {
		t.Fatalf("entry = %+v, want the usable address at the seed time", e)
	}
	if _, _, err := UpdateWithStamps(path, map[string]AliasStamp{"bob": {Alias: "bob", Deleted: true, Time: reviewNow.Add(-time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	if got := reviewAliases(t, path, "google:p1"); len(got) != 0 {
		t.Errorf("aliases = %q, want the deletion applied", got)
	}
}

// An alias on a contact whose addresses are all unusable is not a deletion to
// send to the other machines.
func TestAliasWithNoUsableAddressIsNotADeletion(t *testing.T) {
	stampTestPin(t, reviewNow, "here")
	path := stampTestPath(t)
	book := stampTestSeed(t, path, &Book{Contacts: []Contact{stampTestContact("manual:p1", "bob@x.example", "bob")}})
	book.Contacts[0].Emails = []string{"bob at x"} // a hand edit
	if err := SaveBook(path, book); err != nil {
		t.Fatal(err)
	}
	book, err := Update(path, func(*Book) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if e := book.AliasStamps.Entries["bob"]; e.Deleted {
		t.Errorf("entry = %+v, want no deletion", e)
	}
}

// Σ lower-cases to σ, never ς, so a respelling can be a deletion and an
// addition under two keys; the deletion must not take the new spelling too.
func TestRenameAcrossFinalSigmaKeepsTheAlias(t *testing.T) {
	stampTestPin(t, reviewNow, "here")
	path := stampTestPath(t)
	stampTestSeed(t, path, &Book{Contacts: []Contact{stampTestContact("manual:p1", "n@x.example", "ΝΙΚΟΣ")}})
	_, refused, err := UpdateWithStamps(path, map[string]AliasStamp{
		"νικοσ": {Alias: "ΝΙΚΟΣ", Deleted: true, Time: reviewNow},
		"νικος": {Alias: "Νικος", Address: "n@x.example", Time: reviewNow},
	})
	if err != nil || len(refused) != 0 {
		t.Fatalf("refused %q, err %v", refused, err)
	}
	if got := reviewAliases(t, path, "manual:p1"); !slices.Equal(got, []string{"Νικος"}) {
		t.Errorf("aliases = %q, want the new spelling", got)
	}
}

// The case an address is written in is no change of mailbox.
func TestAddressCaseIsNotARepoint(t *testing.T) {
	old := AliasStamp{Alias: "bob", Address: "Bob@X.example"}
	cur := AliasStamp{Alias: "bob", Address: "bob@x.example"}
	if change, ok := classifyStampChange("bob", old, true, cur, true); ok {
		t.Errorf("classified as %q, want no change", change.Kind)
	}
	cur.Address = "bob@y.example"
	if change, _ := classifyStampChange("bob", old, true, cur, true); change.Kind != "repoint" {
		t.Errorf("classified as %q, want repoint", change.Kind)
	}
}
