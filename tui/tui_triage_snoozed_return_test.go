package tui

import (
	"slices"
	"testing"

	"github.com/sarielhp/feral/email"
)

// A message snoozed from triage is filed at its done message, so it must
// leave the folder's rows for good: deciding the next message afterwards
// rebuilds the visible list from those rows, and the snoozed message must
// not come back as the message triage lands (and acts) on.
func TestTriage_SnoozedMessageDoesNotReturn(t *testing.T) {
	m, mock := triageTestModel(t, false)
	openTriage(t, m)

	press(m, "H")
	typeLine(m, "+2h")
	drain(t, m, press(m, "enter"))
	if m.selectedID != "t2" {
		t.Fatalf("after snoozing t1: selected %q, want t2", m.selectedID)
	}

	drain(t, m, press(m, "E"))
	if got := mock.MovedEmails; len(got) != 2 || got[1].MessageIDs[0] != "t2" || got[1].DestLabel != "Archive" {
		t.Fatalf("moves = %+v; want t1 snoozed, then t2 archived", got)
	}
	var ids []email.ID
	for _, e := range m.emails {
		ids = append(ids, e.ID)
	}
	if !slices.Equal(ids, []email.ID{"t3"}) {
		t.Fatalf("rows after snooze+archive = %v, want only [t3] (t1 is in Snoozed)", ids)
	}
	if m.selectedID != "t3" {
		t.Fatalf("selected %q, want t3 (the next message triage has not decided)", m.selectedID)
	}
}
