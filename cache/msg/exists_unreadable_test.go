package msg

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
)

// Exists must distinguish "no cache entry" from "the index exists but cannot
// be read": its contract returns a stat failure other than "not exist", and
// answering (false, nil) for an unreadable index sends callers down the
// not-cached path (a re-download, a blank listing) as if the user's cached
// state had been read and found empty.
func TestExistsUnreadable(t *testing.T) {
	dir := t.TempDir()
	acc := cachedir.At(dir)
	mustStore(t, dir, "present", time.Date(2025, 4, 4, 0, 0, 0, 0, time.UTC))
	binFile := binPath(dir)
	if err := os.Chmod(binFile, 0o200); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(binFile, 0o600) })
	dirCaches.Delete(filepath.Clean(dir))
	exists, err := Exists(acc, "present")
	if err == nil {
		t.Fatalf("Exists on an unreadable index = (%v, nil); a read failure must be reported, not answered as a cache miss", exists)
	}
}
