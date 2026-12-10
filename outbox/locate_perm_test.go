package outbox

import (
	"errors"
	"io/fs"
	"os"
	"testing"
	"time"
)

// locate decides an entry's home with exists(), which treats every Lstat
// error as "not there". When the scheduled directory cannot be stat'ed
// (permission denied), Get must report that permission failure -- not fall
// back to the outbox directory and report the entry as not existing.
func TestLocatePerm(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission bits do not restrict root")
	}
	dir := t.TempDir()
	e, err := EnqueueEntry(dir, Entry{
		Account:   "acct",
		Subject:   "later",
		SendAfter: time.Now().Add(time.Hour),
	}, []byte("body"))
	if err != nil {
		t.Fatal(err)
	}
	sd := scheduledDir(dir)
	if chmodErr := os.Chmod(sd, 0000); chmodErr != nil {
		t.Fatal(chmodErr)
	}
	defer func() { _ = os.Chmod(sd, 0700) }()

	_, _, err = Get(dir, e.ID)
	if err == nil {
		t.Fatal("Get succeeded despite the scheduled directory being unreadable; want a permission error")
	}
	if errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Get error = %v; want the real failure (permission), not ErrNotExist", err)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Get error = %v; want it to wrap fs.ErrPermission", err)
	}
}
