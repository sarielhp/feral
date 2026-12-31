package contacts

// Adversarial tests of the risky stamping cases, written apart from the
// implementation. Each names the property it checks.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func advClock(t *testing.T, at time.Time) func(time.Duration) {
	t.Helper()
	cur := at
	old := stampNow
	stampNow = func() time.Time { return cur }
	t.Cleanup(func() { stampNow = old })
	return func(d time.Duration) { cur = cur.Add(d) }
}

func advBook(t *testing.T, book *Book) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "contacts.json")
	if err := SaveBook(p, book); err != nil {
		t.Fatal(err)
	}
	return p
}

func advEntries(t *testing.T, p string) map[string]AliasStamp {
	t.Helper()
	b, err := LoadBook(p)
	if err != nil {
		t.Fatal(err)
	}
	if b.AliasStamps == nil {
		return nil
	}
	return b.AliasStamps.Entries
}

func noop(*Book) error { return nil }

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// J1: an alias applied from a sync to a contact that holds the address as
// its SECOND address must not be re-stamped by a later unrelated edit.
func TestStampsAdversarial_SecondaryAddressNotRestamped(t *testing.T) {
	adv := advClock(t, t0)
	p := advBook(t, &Book{Contacts: []Contact{{ID: "m1", Name: "Ana", Emails: []string{"a@x.example", "b@x.example"}, Source: "manual"}}})
	in := map[string]AliasStamp{"ana": {Alias: "ana", Address: "b@x.example", Time: t0, Host: "other"}}
	if _, _, err := UpdateWithStamps(p, in); err != nil {
		t.Fatal(err)
	}
	adv(time.Hour)
	if _, err := Update(p, noop); err != nil {
		t.Fatal(err)
	}
	got := advEntries(t, p)["ana"]
	if !got.Time.Equal(t0) || got.Address != "b@x.example" {
		t.Fatalf("restamped by an unrelated edit: %+v", got)
	}
}

// J2: a re-import that only reorders a contact's addresses stamps nothing,
// then or at the next edit.
func TestStampsAdversarial_ReorderedAddressesNotAnEdit(t *testing.T) {
	adv := advClock(t, t0)
	p := advBook(t, &Book{Contacts: []Contact{{ID: "g1", Name: "Bo", Emails: []string{"a@x.example", "b@x.example"}, Aliases: []string{"bo"}, Source: "google"}}})
	if _, err := Update(p, noop); err != nil { // seeds
		t.Fatal(err)
	}
	seeded := advEntries(t, p)["bo"]
	adv(time.Hour)
	if _, err := UpdateNoStamp(p, func(b *Book) error {
		b.Contacts[0].Emails = []string{"b@x.example", "a@x.example"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	adv(time.Hour)
	if _, err := Update(p, noop); err != nil {
		t.Fatal(err)
	}
	got := advEntries(t, p)["bo"]
	if !got.Time.Equal(seeded.Time) {
		t.Fatalf("reordering the addresses stamped the alias: seeded %+v now %+v", seeded, got)
	}
}

// J3: a re-import that replaces a contact's address parks the alias in
// pending; the next unrelated edit must not stamp it now.
func TestStampsAdversarial_PendingNotRestampedByNextEdit(t *testing.T) {
	adv := advClock(t, t0)
	p := advBook(t, &Book{Contacts: []Contact{{ID: "g1", Name: "Cy", Emails: []string{"old@x.example"}, Aliases: []string{"cy"}, Source: "google"}}})
	if _, err := Update(p, noop); err != nil {
		t.Fatal(err)
	}
	adv(time.Hour)
	if _, err := UpdateNoStamp(p, func(b *Book) error {
		b.Contacts[0].Emails = []string{"new@x.example"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	adv(time.Hour)
	if _, err := Update(p, noop); err != nil {
		t.Fatal(err)
	}
	got := advEntries(t, p)["cy"]
	if !got.Time.IsZero() || got.Address != "old@x.example" {
		t.Fatalf("a re-import's change became a stamped edit: %+v", got)
	}
}

// J4: a stamp table in a newer format is refused, never misread.
func TestStampsAdversarial_NewerTableRefused(t *testing.T) {
	p := filepath.Join(t.TempDir(), "contacts.json")
	raw, _ := json.Marshal(map[string]any{"contacts": []any{}, "alias_stamps": map[string]any{"format": 2, "entries": map[string]any{}}})
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBook(p); err == nil {
		t.Fatal("a format-2 stamp table loaded")
	}
}

// J5: a deletion made on one machine removes the alias on another that
// only had it from before stamping (seeded at zero).
func TestStampsAdversarial_DeletionBeatsSeed(t *testing.T) {
	advClock(t, t0)
	p := advBook(t, &Book{Contacts: []Contact{{ID: "m1", Emails: []string{"d@x.example"}, Aliases: []string{"dee"}, Source: "manual"}}})
	in := map[string]AliasStamp{"dee": {Alias: "dee", Deleted: true, Time: t0, Host: "other"}}
	if _, _, err := UpdateWithStamps(p, in); err != nil {
		t.Fatal(err)
	}
	b, _ := LoadBook(p)
	if len(b.Contacts[0].Aliases) != 0 {
		t.Fatalf("deleted alias still present: %v", b.Contacts[0].Aliases)
	}
}

// J6: applying the same incoming table twice changes nothing the second time.
func TestStampsAdversarial_ApplyIsIdempotent(t *testing.T) {
	advClock(t, t0)
	p := advBook(t, &Book{Contacts: []Contact{{ID: "m1", Emails: []string{"e@x.example"}, Source: "manual"}}})
	in := map[string]AliasStamp{"eve": {Alias: "eve", Address: "e@x.example", Time: t0, Host: "other"}}
	if _, _, err := UpdateWithStamps(p, in); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p)
	changed, _, err := UpdateWithStamps(p, in)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(p)
	var a, b Book
	_ = json.Unmarshal(before, &a)
	_ = json.Unmarshal(after, &b)
	ja, _ := json.Marshal(a.AliasStamps)
	jb, _ := json.Marshal(b.AliasStamps)
	if len(changed) != 0 || string(ja) != string(jb) {
		t.Fatalf("second apply changed %v; table %s -> %s", changed, ja, jb)
	}
}

// J7: a source nickname that answers to an incoming alias for another
// person: refused, kept pending, and not turned into a deletion by the next
// edit.
func TestStampsAdversarial_RefusedNotTombstoned(t *testing.T) {
	adv := advClock(t, t0)
	p := advBook(t, &Book{Contacts: []Contact{
		{ID: "g1", Emails: []string{"q@x.example"}, Nicknames: []string{"fay"}, Source: "google"},
		{ID: "m1", Emails: []string{"f@x.example"}, Source: "manual"},
	}})
	in := map[string]AliasStamp{"fay": {Alias: "fay", Address: "f@x.example", Time: t0, Host: "other"}}
	if _, _, err := UpdateWithStamps(p, in); err != nil {
		t.Fatal(err)
	}
	adv(time.Hour)
	if _, err := Update(p, noop); err != nil {
		t.Fatal(err)
	}
	got := advEntries(t, p)["fay"]
	if got.Deleted || !got.Time.Equal(t0) {
		t.Fatalf("refused winner turned into a local edit: %+v", got)
	}
}
