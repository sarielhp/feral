package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// --dry-run promises no writes at all. The other commands that export
// mail to a named file honour it: label download previews and writes no
// file under --read-only/--dry-run, and msg export previews under
// --dry-run. `search -o` must do the same instead of writing the archive
// file anyway.
func TestSearchOutputDryRunWritesNothing(t *testing.T) {
	resetSearchFlags(t)
	mock := threeMatchMock()
	session := searchSession(t, mock)
	session.Config.DryRun = true

	for id, raw := range mock.RawMessages {
		if err := storeForExport(t, session.Config.AccountCache.Path(), string(id), raw); err != nil {
			t.Fatalf("seeding %s: %v", id, err)
		}
	}
	dest := filepath.Join(t.TempDir(), "results.mbox")
	flagSearchOutput = dest

	withQuietStdout(t, func() {
		_ = runSearch(session, "anything")
	})

	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Errorf("search -o under --dry-run wrote %s (stat err = %v); want no file written", dest, err)
	}
}
