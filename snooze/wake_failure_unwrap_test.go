package snooze

import (
	"context"
	"errors"
	"testing"
)

// Wake joins each per-entry failure into the error it returns, but a
// failure formats the underlying error with %v and offers no Unwrap, so
// the chain wakeOne built with %w is severed at the failure: a sentinel
// the backend returned (mailclient.ErrMessageGone, a
// *mailclient.PartialMoveError, ErrReadOnlyOperationBlocked) can no
// longer be matched with errors.Is/As by Wake's caller, even though its
// text survives. Snooze's own per-item errors preserve the chain.
func TestWakeFailureUnwrapsUnderlyingError(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root, "work")
	sentinel := errors.New("server refused the move")
	c.FailOn = map[string]error{"MoveEmail": sentinel}
	seed(t, root, Entry{Account: "work", ID: "m1", Until: t0, Folder: FolderName, Subject: "Lunch"})

	w := waker(root, c, &warnings{}, "work")
	woken, err := w.Wake(context.Background(), load(t, root))
	if len(woken) != 0 {
		t.Fatalf("woke %v through a failing move; want nothing woken", woken)
	}
	if err == nil {
		t.Fatal("Wake through a failing move returned nil error; want the move failure")
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("Wake err = %v; want errors.Is(err, sentinel %q) to hold through the joined failure", err, sentinel)
	}
	if got := load(t, root); len(got) != 1 {
		t.Fatalf("record after a failed Wake = %+v; want the entry kept", got)
	}
}
