package outbox

import (
	"os"
	"path/filepath"
	"testing"
)

// readMeta -- the reader Get, RecordAttempt and Release all go through --
// refuses an entry whose metadata carries no ID matching its filename
// (item.ID != cleanID, empty included): such a file is damaged. readListed
// is lenient where readMeta is strict: it fills in the filename ID and
// returns the entry undamaged with no error, so a null or ID-less file
// loads as an empty/default entry, and Relabel -- which acts on List alone
// -- rewrites a file the strict reader refuses to read at all. Both shapes
// must be listed Damaged with List returning the failure, and Relabel must
// refuse and leave the ID-less file byte-for-byte alone.
func TestListMarksEmptyIDEntryDamaged(t *testing.T) {
	t.Run("null file loads as an entry", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "null1.json"), []byte("null"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "null1.eml"), []byte("body"), 0o600); err != nil {
			t.Fatal(err)
		}
		entries, err := List(dir)
		if err == nil {
			t.Fatalf("List loaded a null entry file as a normal entry with no error: %+v; want Damaged with the failure returned", entries)
		}
		found := false
		for _, e := range entries {
			if e.ID == "null1" {
				found = true
				if !e.Damaged {
					t.Errorf("null entry listed without its Damaged mark: %+v", e)
				}
			}
		}
		if !found {
			t.Errorf("List did not show the null entry: %+v", entries)
		}
	})

	t.Run("ID-less entry is rewritten by Relabel", func(t *testing.T) {
		dir := t.TempDir()
		meta := `{"account":"work","subject":"S","to":["a@example.com"],"created_at":"2026-01-01T00:00:00Z","future_note":"keep-me"}`
		if err := os.WriteFile(filepath.Join(dir, "noid1.json"), []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "noid1.eml"), []byte("body"), 0o600); err != nil {
			t.Fatal(err)
		}
		entries, err := List(dir)
		if err == nil {
			t.Fatalf("List loaded an ID-less entry as undamaged with no error: %+v; readMeta refuses this file, so List must mark it Damaged and return the failure", entries)
		}
		for _, e := range entries {
			if e.ID == "noid1" && !e.Damaged {
				t.Errorf("ID-less entry listed without its Damaged mark: %+v", e)
			}
		}
		if _, relErr := Relabel(dir, "work", "office"); relErr == nil {
			t.Fatalf("Relabel rewrote an entry whose metadata has no ID -- a file readMeta refuses -- instead of refusing it")
		}
		after, readErr := os.ReadFile(filepath.Join(dir, "noid1.json"))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if string(after) != meta {
			t.Errorf("Relabel changed the ID-less entry file:\nbefore: %s\nafter:  %s", meta, after)
		}
	})
}
