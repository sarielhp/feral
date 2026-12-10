package tui

import (
	"testing"

	"github.com/sarielhp/feral/email"
)

// The cached folder load overlays the stored classification on each row,
// and the flag is part of that stored state: a flagged message loaded
// from the cache must show its star (and * must unflag it, not flag it
// again), exactly as the server-loaded rows and the unified inbox rows do.
func TestLoadCachedEmail_OverlaysFlagged(t *testing.T) {
	m := flaggedViewFixture(t, map[email.ID]bool{"m1": true})
	m.loadCachedEmailsForFolder("INBOX")

	if row := visibleRow(t, m, "m1"); !row.Flagged {
		t.Errorf("cached row m1 flagged = %v, want true (its cache index carries the flag)", row.Flagged)
	}
	if row := visibleRow(t, m, "m2"); row.Flagged {
		t.Errorf("cached row m2 flagged = %v, want false", row.Flagged)
	}
}
