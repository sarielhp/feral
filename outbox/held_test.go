package outbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestHold_SetsAnEntryAsideUntilReleased: a held entry is listed, marked
// Held, and kept out of the outbox directory, where older builds -- which
// check no format and read only outbox/*.json -- would send it. Release puts
// it back where EnqueueEntry would have, and Remove finds it in either place.
func TestHold_SetsAnEntryAsideUntilReleased(t *testing.T) {
	dir := t.TempDir()
	now, err := Enqueue(dir, "acct", []string{"b@example.com"}, "now", []byte("Subject: now\r\n\r\nbody"))
	if err != nil {
		t.Fatal(err)
	}
	later, err := EnqueueEntry(dir, Entry{Account: "acct", Subject: "later", SendAfter: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)}, []byte("Subject: later\r\n\r\nbody"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []*Entry{now, later} {
		if holdErr := Hold(dir, e.ID); holdErr != nil {
			t.Fatalf("Hold(%s): %v", e.Subject, holdErr)
		}
	}
	if top, _ := filepath.Glob(filepath.Join(dir, "*.json")); len(top) != 0 {
		t.Errorf("a held entry is still where older builds send from: %v", top)
	}
	entries, err := List(dir)
	if err != nil || len(entries) != 2 || !entries[0].Held || !entries[1].Held {
		t.Fatalf("List = %+v, %v; want both entries, held", entries, err)
	}
	if _, raw, err := Get(dir, now.ID); err != nil || len(raw) == 0 {
		t.Errorf("a held entry cannot be read: %v", err)
	}
	if err := RecordAttempt(dir, now.ID, os.ErrDeadlineExceeded); err != nil {
		t.Errorf("RecordAttempt on a held entry: %v", err)
	}

	if err := Release(dir, now.ID); err != nil {
		t.Fatal(err)
	}
	if err := Release(dir, later.ID); err != nil {
		t.Fatal(err)
	}
	nowThere, nowErr := exists(filepath.Join(dir, now.ID+".json"))
	laterThere, laterErr := exists(filepath.Join(scheduledDir(dir), later.ID+".json"))
	if nowErr != nil || laterErr != nil || !nowThere || !laterThere {
		t.Errorf("Release did not return each entry to where EnqueueEntry places it (now %v/%v, later %v/%v)", nowThere, nowErr, laterThere, laterErr)
	}
	if err := Release(dir, now.ID); err == nil {
		t.Error("releasing an entry that is not held succeeded")
	}

	if err := Hold(dir, now.ID); err != nil {
		t.Fatal(err)
	}
	if err := Remove(dir, now.ID); err != nil {
		t.Fatal(err)
	}
	if entries, _ := List(dir); len(entries) != 1 || entries[0].ID != later.ID {
		t.Errorf("after removing the held entry, List = %+v", entries)
	}
}
