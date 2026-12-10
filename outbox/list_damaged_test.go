package outbox

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// A damaged or unreadable entry file is queued user mail. List must show it,
// marked Damaged under the ID its filename names, and report the failure --
// never load the outbox as if that entry did not exist: List is also the
// enumeration a flush and an account rename act on, so skipping it there
// strands the message silently. A flush reports a damaged entry as a failure
// and never sends it.
func TestListDamagedEntry(t *testing.T) {
	t.Run("damaged", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := Enqueue(dir, "work", []string{"a@example.com"}, "good", []byte("good body")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "zzdamaged.json"),
			[]byte(`{"id":"zzdamaged","account":"work","subject":"x","created_at":`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "zzdamaged.eml"), []byte("damaged body"), 0600); err != nil {
			t.Fatal(err)
		}
		entries, err := List(dir)
		if err == nil {
			t.Fatalf("List on a damaged entry returned %d entries and no error; want a fail-closed error naming the damaged file", len(entries))
		}
		found := false
		for _, e := range entries {
			if e.ID == "zzdamaged" {
				found = true
				if !e.Damaged {
					t.Errorf("the damaged entry is listed without its Damaged mark: %+v", e)
				}
			}
		}
		if !found {
			t.Errorf("List did not show the damaged entry zzdamaged: %+v", entries)
		}
	})

	// An entry whose metadata cannot be read (here: permission denied) is not
	// a file that "does not parse": List must report the failure instead of
	// silently omitting the entry and reporting a successful, partial listing.
	t.Run("unreadable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("permission bits do not restrict root")
		}
		dir := t.TempDir()
		if _, err := Enqueue(dir, "acct", []string{"a@example.com"}, "readable", []byte("body one")); err != nil {
			t.Fatal(err)
		}
		bad, err := Enqueue(dir, "acct", []string{"b@example.com"}, "unreadable", []byte("body two"))
		if err != nil {
			t.Fatal(err)
		}
		meta := filepath.Join(dir, bad.ID+".json")
		if chmodErr := os.Chmod(meta, 0000); chmodErr != nil {
			t.Fatal(chmodErr)
		}
		defer func() { _ = os.Chmod(meta, 0600) }()

		entries, err := List(dir)
		if err == nil {
			t.Fatalf("List returned %d entries and no error; want a permission error for unreadable entry %s", len(entries), bad.ID)
		}
		if !errors.Is(err, fs.ErrPermission) {
			t.Errorf("List error = %v; want it to wrap fs.ErrPermission", err)
		}
		found := false
		for _, e := range entries {
			if e.ID == bad.ID {
				found = true
				if !e.Damaged {
					t.Errorf("the unreadable entry is listed without its Damaged mark: %+v", e)
				}
			}
		}
		if !found {
			t.Errorf("List did not show the unreadable entry %s: %+v", bad.ID, entries)
		}
	})
}
