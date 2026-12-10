package tui

import (
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

// The Flagged view is rebuilt from the cache index, which can hold a
// flagged record for a message deleted on the server (no cached body,
// nothing to fetch). One such ID must not block the whole view: the
// batch-summaries contract is partial results with nils, and the view
// should open listing the flagged messages that can be read, with the
// deleted one absent.
func TestFlaggedViewListsReadableWhenOneIsGone(t *testing.T) {
	m := flaggedViewFixture(t, map[email.ID]bool{"m1": true, "m3": true})
	acc := m.client.Config().AccountCache
	// A flagged index record with no body anywhere: deleted on the
	// server, so its summary cannot be retrieved.
	if err := msg.SetFlagged(acc, "ghostdel", true); err != nil {
		t.Fatal(err)
	}

	_, cmd := m.openFlaggedView()
	drain(t, m, cmd)

	if want := virtualFolderPrefix + flaggedViewName; m.currentF != want {
		t.Fatalf("Flagged view did not open: currentF=%q err=%v, want %q listing the readable flagged mail", m.currentF, m.err, want)
	}
	if got := flaggedSubjects(m); !slices.Equal(got, []string{"Flagged one", "Flagged two"}) {
		t.Errorf("subjects = %v, want [Flagged one Flagged two] (deleted ghost absent)", got)
	}
}
