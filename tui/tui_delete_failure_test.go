package tui

import (
	"errors"
	"strings"
	"testing"
)

// A delete the server refuses must be reported, exactly as a refused
// archive is (errMsg -> the error banner over triage). cmdDelete
// currently discards the move error and returns a success-shaped
// deleteDoneMsg, so triage silently advances past a message that is
// still in the folder, with no error and no undo entry.
func TestFailedDeleteIsReported(t *testing.T) {
	m, mock := triageTestModel(t, false)
	mock.FailOn = map[string]error{"MoveEmail": errors.New("move refused")}
	openTriage(t, m)

	press(m, "d")
	drain(t, m, press(m, "y"))

	if len(mock.MovedEmails) != 0 {
		t.Fatalf("setup: moves = %+v, want none accepted", mock.MovedEmails)
	}
	if !m.showError || m.err == nil || !strings.Contains(m.err.Error(), "refused") {
		t.Errorf("failed delete: showError=%v err=%v, want the refusal reported (as a failed archive is)", m.showError, m.err)
	}
	if len(m.undoStack) != 0 {
		t.Errorf("failed delete recorded %d undo entries, want none", len(m.undoStack))
	}
}
