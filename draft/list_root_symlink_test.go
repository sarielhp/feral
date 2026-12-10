package draft

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// List returns every draft. When the drafts root itself is a symlink to
// the real drafts directory, Create and Resolve work through it, so List
// must return the drafts under it instead of silently returning empty.
func TestListRootSymlink(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "real")
	day := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	p, err := Store{Root: realRoot}.Create(day, []byte("draft body"))
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(p); statErr != nil {
		t.Fatal(statErr)
	}
	linkRoot := filepath.Join(base, "drafts-link")
	if linkErr := os.Symlink(realRoot, linkRoot); linkErr != nil {
		t.Fatal(linkErr)
	}
	entries, err := Store{Root: linkRoot}.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("List() through symlinked root = %d entries %+v, want the 1 draft under it", len(entries), entries)
	}
	if entries[0].ID != "2026/09/30/1" {
		t.Errorf("entry ID = %q, want %q", entries[0].ID, "2026/09/30/1")
	}
}
