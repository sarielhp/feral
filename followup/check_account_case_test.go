package followup

import (
	"context"
	"slices"
	"testing"

	"github.com/sarielhp/feral/email"
)

// One account, however its name is spelled in the record, has one
// "Awaiting reply" view. Account identity is case-folded everywhere else
// in this package (Entry.same, Checker.client, the Only filter) and in
// cfg_g (accountKey: "Work" and "work" are the one account). Grouping due
// entries by the exact spelling splits one account in two, and the second
// group's saveAwaiting overwrites the first group's view.
func TestDueGroupsAccountCaseInsensitively(t *testing.T) {
	f := newThreadFixture(t)

	second := f.sent
	second.Account = "WORK"
	second.ID = "sent-2"
	second.MessageID = "<sent-2@example.com>"
	second.Subject = "Another"
	f.store(t, "sent-2", rawMessage("sent-2", "Me <"+me+">", "Another", t0, ""), "Sent")

	f.seed(t, f.sent)
	f.seed(t, second)

	surfaced, err := f.checker().Due(context.Background(), f.sent.Due)
	if err != nil || len(surfaced) != 2 {
		t.Fatalf("Due = %+v, %v; want both reminders surfaced", surfaced, err)
	}

	view := f.awaitingView(t)
	want := []email.ID{"sent-1", "sent-2"}
	got := slices.Clone(view.MessageIDs)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("awaiting view IDs = %v; want %v -- both spellings are the one \"work\" account, so both belong in its one view", got, want)
	}
}
