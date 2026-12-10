package draft

import (
	"os"
	"path/filepath"
	"testing"
)

// A missing root is an empty list, but a regular file where the drafts
// root should be is damaged on-disk state: List must stop with an error
// instead of loading as empty.
func TestListRootFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "drafts")
	if err := os.WriteFile(root, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := Store{Root: root}.List()
	if err == nil {
		t.Fatalf("List() = %v entries %+v, nil error; want an error for a regular-file root", entries, entries)
	}
}
