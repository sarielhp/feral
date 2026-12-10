package draft

import (
	"os"
	"path/filepath"
	"testing"
)

// A draft slot whose draft.eml is a directory is damaged state, not a
// container directory to descend into: List must stop with an error
// instead of silently omitting the slot and presenting a partial
// listing as complete.
func TestListDirDraft(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "2026", "09", "30", "1", FileName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := Store{Root: root}.List()
	if err == nil {
		t.Fatalf("List() = %+v, nil error; want an error for a draft.eml that is a directory", entries)
	}
}
