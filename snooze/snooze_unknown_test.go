package snooze

import (
	"context"
	"fmt"
	"testing"

	"github.com/sarielhp/feral/email"
)

// A move whose answer was lost may have happened. The record used to go with
// the error, and a message that had moved then waited in Snoozed for ever.
func TestSnoozeKeepsItsRecordWhenTheMoveMayHaveHappened(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root, "work")
	c.FailOnMessage = map[email.ID]error{"m": fmt.Errorf("move: %w", context.DeadlineExceeded)}
	if _, err := Snooze(c, request(root), []Item{{ID: "m", Folder: "INBOX"}}); err == nil {
		t.Error("a move with no answer was reported as done")
	}
	if got := load(t, root); len(got) != 1 || got[0].ID != "m" {
		t.Errorf("record = %+v; want m kept, to be woken", got)
	}
}
