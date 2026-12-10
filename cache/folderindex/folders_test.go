package folderindex

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
)

// TestFolders: the folders an account has indexes for, decoded from their
// keys (case lost, escapes restored), each once across its base and
// deltas halves, in the order keys first appear in the indexes
// directory. Virtual result sets, stray files and directories are not
// server folders and are left out.
func TestFolders(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	for folder, ids := range map[string][]email.ID{
		"INBOX":             {"m1"},
		"Archive":           {"m2"},
		"Lists/Vendor Mail": {"m3"},
		"virtual/search":    {"m4"},
	} {
		if err := ReplaceAll(acct, folder, ids); err != nil {
			t.Fatalf("ReplaceAll %q: %v", folder, err)
		}
	}
	if err := AppendBatch(acct, "INBOX", []email.ID{"m5"}); err != nil {
		t.Fatalf("AppendBatch INBOX: %v", err)
	}
	// A folder held only in a deltas file still has an index.
	deltas, _ := json.Marshal(email.ID("m6"))
	if err := os.WriteFile(deltasPath(dir, "Sent"), deltas, 0600); err != nil {
		t.Fatalf("seed deltas-only index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "indexes", "notes.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "indexes", "folder.json"), 0700); err != nil {
		t.Fatal(err)
	}

	got, err := Folders(acct)
	if err != nil {
		t.Fatalf("Folders: %v", err)
	}
	want := []string{"archive", "inbox", "lists/vendor mail", "sent"}
	if !slices.Equal(got, want) {
		t.Errorf("Folders = %v, want %v (decoded keys, first appearance order, no virtual)", got, want)
	}
}

func TestFoldersNoIndexes(t *testing.T) {
	got, err := Folders(cachedir.At(t.TempDir()))
	if err != nil || len(got) != 0 {
		t.Errorf("Folders(no indexes) = %v, %v; want no folders and no error", got, err)
	}
	if _, err := Folders(cachedir.At("")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Folders(zero account) err = %v, want os.ErrNotExist", err)
	}
}
