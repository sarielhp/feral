package tui

import (
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

// The Flagged view is rebuilt from the cache every time it opens. Opening
// the saved "Flagged" set by name -- as the saved-searches browser (F7)
// does -- must not resurrect a message unflagged since the set was last
// saved: the view holds exactly the currently flagged messages.
func TestFlaggedView_ReopenByNameRebuilds(t *testing.T) {
	m := flaggedViewFixture(t, map[email.ID]bool{"m1": true, "m3": true})
	openFlagged(t, m)

	acc := m.client.Config().AccountCache
	if err := msg.SetFlagged(acc, "m1", false); err != nil {
		t.Fatal(err)
	}

	_, cmd := m.openVirtualMailbox(flaggedViewName)
	drain(t, m, cmd)
	if got := flaggedSubjects(m); !slices.Equal(got, []string{"Flagged two"}) {
		t.Fatalf("reopening the Flagged set by name lists %v, want only [Flagged two]", got)
	}
}
