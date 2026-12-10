package cache

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
)

// TestStoreBatchRefusesBeforeWritingWhenIndexUnreadable: msg.Store fails before writing a body when the
// message index cannot be loaded, because "a body with no record is an orphan
// no listing shows". StoreBatch writes bodies as it goes and only touches
// the index at Close, with no loaded check at open or store time: against an
// unreadable index it writes the .eml, then Close fails -- leaving the orphan
// body Store exists to avoid, now without even the error reaching the caller
// who stored through msgstore's batch writer as a per-message failure.
func TestStoreBatchRefusesBeforeWritingWhenIndexUnreadable(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)

	// An unreadable index for a reason other than damage: a directory where
	// message_info.bin belongs.
	if err := os.MkdirAll(filepath.Join(dir, "message_info.bin"), 0700); err != nil {
		t.Fatal(err)
	}

	batch, err := msg.NewStoreBatch(acct)
	if err == nil {
		if storeErr := batch.Store("m1", []byte("From: a@example.com\r\n\r\nbody\r\n"), time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)); storeErr != nil {
			t.Fatalf("Store: %v", storeErr)
		}
		if closeErr := batch.Close(); closeErr == nil {
			t.Fatal("Close succeeded against an unreadable message index")
		}
	}

	// No body may be left behind for a message the index never recorded.
	var bodies []string
	if walkErr := filepath.Walk(filepath.Join(dir, "messages"), func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			bodies = append(bodies, path)
		}
		return nil
	}); walkErr != nil {
		t.Fatal(walkErr)
	}
	if len(bodies) != 0 {
		t.Errorf("orphan bodies left by a failed batch store: %v", bodies)
	}
}
