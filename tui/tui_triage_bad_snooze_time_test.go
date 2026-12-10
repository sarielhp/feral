package tui

import "testing"

// A mistyped snooze time in triage leaves the message where it is: the
// error is shown, but triage is still on that message and the next key
// must work -- a decision in flight that was never dispatched must not
// freeze triage on the message.
func TestTriage_BadSnoozeTimeDoesNotFreeze(t *testing.T) {
	m, _ := triageTestModel(t, false)
	openTriage(t, m)

	press(m, "H")
	typeLine(m, "next blursday")
	press(m, "enter")
	if !m.showError {
		t.Fatal("an unreadable snooze time reported no error")
	}
	if m.triagePendingID != "" {
		t.Fatalf("bad snooze time left a decision in flight (%q) though nothing was dispatched", m.triagePendingID)
	}

	press(m, "esc") // dismiss the error banner, staying in triage
	drain(t, m, press(m, "n"))
	if m.selectedID != "t2" {
		t.Fatalf("after dismissing the bad-time error, n left triage on %q, want t2", m.selectedID)
	}
}
