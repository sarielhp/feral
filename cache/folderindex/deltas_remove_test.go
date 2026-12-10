package folderindex

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
)

// TestRmdelta: ReplaceAll is documented to replace the whole index
// "discarding any pending deltas". It writes the new base, then removes the
// deltas file -- but ignores that removal's error and reports success. When
// the removal fails, the pending deltas were not discarded: the old delta
// IDs still union into every later read (here the deltas path cannot even
// be read back), so the replacement the caller was told succeeded did not
// happen. The same ignored removal in purgeIndexKey lets purged delta IDs
// resurrect. A failure to discard must be reported, as a failed base write
// is (see TestMoveBatch_DestinationWriteFailureLeavesSourceIntact).
func TestRmdelta(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)

	if err := ReplaceAll(acct, "INBOX", []email.ID{"old1", "old2"}); err != nil {
		t.Fatal(err)
	}
	if err := AppendBatch(acct, "INBOX", []email.ID{"old3"}); err != nil {
		t.Fatal(err)
	}

	// Make the pending deltas impossible to remove: a non-empty directory
	// where the deltas file belongs. Removing it fails, while writing the
	// base (a different path) still succeeds.
	dp := deltasPath(dir, "INBOX")
	if err := os.Remove(dp); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dp, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dp, "blocker"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}

	err := ReplaceAll(acct, "INBOX", []email.ID{"new1"})
	if err == nil {
		t.Fatal("ReplaceAll reported success although the pending deltas could not be discarded")
	}
}
