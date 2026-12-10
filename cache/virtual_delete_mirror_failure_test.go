package cache_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
)

// TestVirtualDeleteReportsMirrorFailure: Delete removes a mailbox's file and clears its
// folder-index mirror so it stops appearing as a folder. It returns the file
// removal's error but discards the mirror clear's (`_ = folderindex.ReplaceAll`):
// when the mirror cannot be cleared Delete reports success while the index
// still lists the deleted mailbox's messages under virtual/<name>.
func TestVirtualDeleteReportsMirrorFailure(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	if err := virtual.Save(acct, &virtual.Mailbox{Name: "search", MessageIDs: []email.ID{"m1"}}); err != nil {
		t.Fatal(err)
	}

	// Make the mirror's pending deltas impossible to discard, as in
	// TestVirtualSaveReportsMirrorFailure: clearing the mirror writes its base, then
	// fails removing the deltas.
	deltas := filepath.Join(dir, "indexes",
		cfg_g.SanitizeLabelForCache("virtual/search")+".deltas.jsonl")
	if err := os.MkdirAll(deltas, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deltas, "blocker"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := virtual.Delete(acct, "search"); err == nil {
		t.Fatal("Delete reported success although the folder-index mirror could not be cleared")
	}
}
