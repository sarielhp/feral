package snooze

import (
	"context"
	"errors"
	"testing"
)

// A cancelled context stops wake's loop before the first entry, but the
// cancellation is swallowed: Due and Wake report (nil, nil), as if there
// had been nothing due and nothing failed. The sister checker in followup
// returns ctx.Err() in exactly this spot; a wake that was stopped by its
// context is a partial failure, not a success, and the caller (the
// watcher, which warns on a non-nil Wake error) must hear about it.
func TestWakeReportsCancelledContext(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root, "work")
	seed(t, root, Entry{Account: "work", ID: "m1", Until: t0, Folder: FolderName, Subject: "Lunch"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	w := waker(root, c, &warnings{}, "work")
	woken, err := w.Due(ctx, later)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Due with a cancelled context: woken=%v err=%v; want errors.Is(err, context.Canceled)", woken, err)
	}
	if len(woken) != 0 || len(c.MovedEmails) != 0 {
		t.Fatalf("Due with a cancelled context woke %v, moved %v; want nothing done", woken, c.MovedEmails)
	}
	if got := load(t, root); len(got) != 1 {
		t.Fatalf("record after a cancelled Due = %+v; want the entry kept", got)
	}

	if _, err := w.Wake(ctx, load(t, root)); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wake with a cancelled context: err=%v; want errors.Is(err, context.Canceled)", err)
	}
}
