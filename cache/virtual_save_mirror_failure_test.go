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

// TestVirtualSaveReportsMirrorFailure: virtual.Save writes the mailbox file and then
// mirrors it into the folder index -- the mirror is the only reason show and
// the TUI can browse a saved set like a folder. Save discards the mirror
// write's error (`_ = folderindex.ReplaceAll`), so when the mirror cannot be
// written Save reports success with the mailbox file and its index out of
// step: the folder index still lists the previous set. A failed mirror write
// must be reported, as folderindex.ReplaceAll itself now does when it cannot
// discard pending deltas.
func TestVirtualSaveReportsMirrorFailure(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)

	// Make the mirror's deltas impossible to discard: a non-empty directory
	// where the deltas file belongs. Writing the mirror's base still succeeds.
	deltas := filepath.Join(dir, "indexes",
		cfg_g.SanitizeLabelForCache("virtual/search")+".deltas.jsonl")
	if err := os.MkdirAll(deltas, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deltas, "blocker"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}

	err := virtual.Save(acct, &virtual.Mailbox{Name: "search", MessageIDs: []email.ID{"m1"}})
	if err == nil {
		t.Fatal("Save reported success although the folder-index mirror could not be written")
	}
}
