package msg

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
)

// The legacy migration's cleanup must remove only what it supersedes --
// message_index.json, classifications/ and the closed list of legacy names
// -- never a blanket sweep of top-level *.json files. Files current code
// still keeps in the same directory (cache_meta.json, the cache manifest;
// replied_cache.json; trained_uids.json, the training ledger; and the rest)
// must survive a migration that never read them.
func TestMigrateCleanup(t *testing.T) {
	dir := t.TempDir()
	acc := cachedir.At(dir)
	// Empty bin + leftover old index triggers the legacy migration in the loader.
	if err := os.WriteFile(binPath(dir), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "message_index.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "classifications"), 0700); err != nil {
		t.Fatal(err)
	}
	legacy := []string{"folder_index.json", "trained_message_ids.json"}
	for _, name := range legacy {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"x":1}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	keep := []string{"cache_meta.json", "replied_cache.json", "trained_uids.json", "trained_uids_ham.json", "seen_cache.json", "pending_reads.json", "splice_journal.json", "labels_cache.json", "recent_folders.json"}
	for _, name := range keep {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"x":1}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = GetInfo(acc, "anything")
	for _, name := range keep {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("migration deleted %s, a file current code still uses: %v", name, err)
		}
	}
	for _, name := range append(legacy, "message_index.json") {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("migration left %s, a legacy file it supersedes (stat err = %v)", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "classifications")); !os.IsNotExist(err) {
		t.Errorf("migration left classifications/, which it supersedes (stat err = %v)", err)
	}
}
