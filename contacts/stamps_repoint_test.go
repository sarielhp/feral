package contacts

import (
	"testing"
	"time"
)

// A user Edit that only reorders a contact's addresses stamps nothing: the
// stamp's address is still held, in a new position. An Edit that removes
// the stamped address while keeping the alias on the contact stamps a
// repoint to the new primary address.
func TestAliasStamps_EditReorderAndRepoint(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	stampTestPin(t, now, "reorderhost")
	const first, second = "first@reorder.example", "second@reorder.example"
	const id = "manual:" + first

	seedPath := func(t *testing.T) string {
		t.Helper()
		path := stampTestPath(t)
		book := &Book{Contacts: []Contact{{
			ID: id, Name: "Reorder Person",
			Emails: []string{first, second}, Aliases: []string{"reord"}, Source: SourceManual,
		}}}
		stampTestSeed(t, path, book)
		return path
	}
	editEmails := func(t *testing.T, path string, emails []string) {
		t.Helper()
		if _, err := Update(path, func(b *Book) error {
			_, err := Edit(b, id, Change{Name: "Reorder Person", Emails: emails, Aliases: []string{"reord"}})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(t *testing.T, path string) AliasStamp {
		t.Helper()
		return stampTestOnly(t, path).AliasStamps.Entries["reord"]
	}

	t.Run("reorder stamps nothing", func(t *testing.T) {
		path := seedPath(t)
		before := entry(t, path)
		if before.Address != first || !before.Time.IsZero() {
			t.Fatalf("seed stamp = %+v; want %s at zero time", before, first)
		}
		editEmails(t, path, []string{second, first})
		if got := entry(t, path); got.Address != before.Address || !got.Time.Equal(before.Time) || got.Deleted {
			t.Errorf("reordering the addresses stamped the alias: before %+v after %+v", before, got)
		}
	})

	t.Run("removing stamped address stamps repoint", func(t *testing.T) {
		path := seedPath(t)
		editEmails(t, path, []string{second})
		got := entry(t, path)
		if got.Deleted || got.Alias != "reord" || got.Address != second ||
			got.Name != "Reorder Person" || !got.Time.Equal(now) || got.Host != "reorderhost" {
			t.Errorf("repoint stamp = %+v; want live reord -> %s at %v on reorderhost", got, second, now)
		}
	})
}
