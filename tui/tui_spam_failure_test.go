package tui

import (
	"errors"
	"strings"
	"testing"
)

// A spam mark whose server move is refused (after the local training
// already happened) must be reported, exactly as a refused archive is.
// cmdSpam currently logs the failure and returns a success-shaped
// spamDoneMsg, so triage silently advances past a message that never
// reached the spam folder, with no error shown.
func TestFailedSpamMarkIsReported(t *testing.T) {
	b := undoFixture(t, "jmap") // installs the fake bogofilter
	openTriage(t, b.m)
	b.mock.FailOn = map[string]error{"ReportSpam": errors.New("move refused")}

	press(b.m, "S")
	drain(t, b.m, press(b.m, "y"))

	if !b.m.showError || b.m.err == nil || !strings.Contains(b.m.err.Error(), "refused") {
		t.Errorf("failed spam move: showError=%v err=%v, want the refusal reported (as a failed archive is)", b.m.showError, b.m.err)
	}
	if len(b.m.undoStack) != 0 {
		t.Errorf("failed spam move recorded %d undo entries, want none", len(b.m.undoStack))
	}
}
