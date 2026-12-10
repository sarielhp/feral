package followup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A Put whose lock cannot be taken must not leak the record's lock for
// every later writer in this process: a failed dirlock.GuardFile still
// holds its in-process mutex, so the caller must release it on error.
func TestFailedPutDoesNotLeakRecordLock(t *testing.T) {
	rootFile := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(rootFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := Entry{Account: "work", ID: "m1", Due: t0}

	// The download directory is a plain file, so taking the lock fails
	// (its directory cannot be created). Put must report that, promptly.
	if err := Put(rootFile, e); err == nil {
		t.Fatal("setup: Put under a file as download directory unexpectedly succeeded")
	}

	// A second writer, on another goroutine, must also come back promptly
	// with the lock error -- not block forever on a lock the first Put
	// failed to release.
	done := make(chan error, 1)
	go func() { done <- Put(rootFile, e) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("second Put succeeded; want the same lock error the first returned")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second Put blocks: the first Put leaked the follow-up record lock when GuardFile failed")
	}
}
