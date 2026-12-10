package tui

import (
	"testing"
)

// Marking spam from a remote-search result set must not record an undo
// that moves the message to the literal search-view folder. Search-view
// moves are refused (refuseInSearchView: the view carries no source
// folder), as archive and delete already are; at minimum, if the mark
// does happen, its undo must return the message to the folder it came
// from (INBOX here), never to "%search:...".
func TestSpamMarkRefusedInSearchView(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.currentF = "%search:Note"

	press(b.m, "S")
	drain(t, b.m, press(b.m, "y"))

	if len(b.m.undoStack) == 0 {
		// Refused in the search view: nothing moved, nothing to undo.
		// That is the archive/delete behaviour and is correct here.
		return
	}
	top := b.m.undoStack[len(b.m.undoStack)-1]
	for _, batch := range top.batches {
		if batch.to.String() != "INBOX" {
			t.Fatalf("spam undo destination = %q, want INBOX (the folder the message came from); undo would move it to the search-view pseudo-folder", batch.to.String())
		}
	}
	// And the undo itself must land there.
	drain(t, b.m, press(b.m, "z"))
	last := b.mock.MovedEmails[len(b.mock.MovedEmails)-1]
	if last.DestLabel != "INBOX" {
		t.Errorf("undo moved %v to %q, want INBOX", last.MessageIDs, last.DestLabel)
	}
}
