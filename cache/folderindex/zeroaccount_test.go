package folderindex

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
)

// TestZeroacct: an empty cachedir.Account is "no cache", never the
// current directory (cachedir.Account.Path). ReplaceAll, Add, MoveBatch,
// PurgeIDs and FindKeyForID all honour that; IDs, HasStructure and
// MigrateSanitizedNames do not -- with an empty account they build
// "indexes/<folder>.json" relative to the working directory, so they read
// (and, for migration, rename) whatever indexes happen to be there.
func TestZeroacct(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)

	idxDir := filepath.Join(cwd, "indexes")
	if err := os.MkdirAll(idxDir, 0700); err != nil {
		t.Fatal(err)
	}
	phantom, _ := json.Marshal([]email.ID{"phantom"})
	if err := os.WriteFile(filepath.Join(idxDir, "inbox.json"), phantom, 0600); err != nil {
		t.Fatal(err)
	}

	zero := cachedir.At("")
	ids, err := IDs(zero, "INBOX")
	if !errors.Is(err, os.ErrNotExist) || len(ids) != 0 {
		t.Errorf("IDs(zero account) = %v, %v; want no IDs and os.ErrNotExist (cwd indexes are not an account cache)", ids, err)
	}
	if HasStructure(zero) {
		t.Errorf("HasStructure(zero account) = true; want false")
	}

	folder := "inbox.2026"
	oldKey := cfg_g.LegacySanitizeLabelForCache(folder)
	newKey := cfg_g.SanitizeLabelForCache(folder)
	legacy, _ := json.Marshal([]email.ID{"m1"})
	legacyPath := filepath.Join(idxDir, oldKey+".json")
	if writeErr := os.WriteFile(legacyPath, legacy, 0600); writeErr != nil {
		t.Fatal(writeErr)
	}
	moved, err := MigrateSanitizedNames(zero, []string{folder})
	if err != nil || moved != 0 {
		t.Errorf("MigrateSanitizedNames(zero account) moved = %d, %v; want 0, nil", moved, err)
	}
	if _, statErr := os.Stat(legacyPath); statErr != nil {
		t.Errorf("zero-account migration renamed a cwd file: legacy index gone (%v)", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(idxDir, newKey+".json")); !os.IsNotExist(statErr) {
		t.Errorf("zero-account migration created %s.json in cwd (stat err = %v)", newKey, statErr)
	}
}
