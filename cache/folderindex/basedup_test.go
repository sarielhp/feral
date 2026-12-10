package folderindex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
)

// TestBasedup: IDs is documented to return the base index unioned
// with the deltas "dropping duplicates", and a folder lists a message once.
// A base file written before writes were de-duplicated (see
// replaceAllLocked: a batch naming a message twice "used to list it twice")
// still holds repeats on disk, and purgeIndexKey rewrites such a base
// without de-duplicating it either. IDs must still list each ID once.
func TestBasedup(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)

	idxDir := filepath.Join(dir, "indexes")
	if err := os.MkdirAll(idxDir, 0700); err != nil {
		t.Fatal(err)
	}
	base, _ := json.Marshal([]email.ID{"m1", "m1", "m2", "m1"})
	if err := os.WriteFile(idsPath(dir, "INBOX"), base, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(deltasPath(dir, "INBOX"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []email.ID{"m2", "m3"} {
		line, _ := json.Marshal(id)
		if _, writeErr := f.Write(append(line, '\n')); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	ids, err := IDs(acct, "INBOX")
	if err != nil {
		t.Fatalf("IDs: %v", err)
	}
	if !slices.Equal(ids, []email.ID{"m1", "m2", "m3"}) {
		t.Errorf("IDs listed base duplicates: got %v, want [m1 m2 m3]", ids)
	}

	// Purging an unrelated ID rewrites the index; the repeats must not
	// survive that rewrite either.
	if purgeErr := PurgeIDs(acct, []email.ID{"m3"}); purgeErr != nil {
		t.Fatalf("PurgeIDs: %v", purgeErr)
	}
	ids, err = IDs(acct, "INBOX")
	if err != nil {
		t.Fatalf("IDs after purge: %v", err)
	}
	if !slices.Equal(ids, []email.ID{"m1", "m2"}) {
		t.Errorf("IDs after purge listed duplicates or lost IDs: got %v, want [m1 m2]", ids)
	}
}
