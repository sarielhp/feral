package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// Undoing a flag change while the message's folder is locked read-only
// must be refused, as flagging in that folder is and as undo into a
// locked folder already is. undoRefusal only checks the batch's `to`
// folder, which a flag batch leaves empty, so z currently reaches the
// server and unflags the message despite the lock.
func TestFlagUndoRefusedWhenFolderLocked(t *testing.T) {
	m, mock := flagFixture(t)
	m = pressFlagKey(t, m) // flags m1 on the server; one undo entry
	if len(mock.FlaggedIDs) != 1 || len(m.undoStack) != 1 {
		t.Fatalf("setup: flagged=%v undo=%d, want the flag change recorded", mock.FlaggedIDs, len(m.undoStack))
	}

	// Lock the current folder, as toggleFolderLock does.
	if m.lockedFolders == nil {
		m.lockedFolders = map[string]bool{}
	}
	m.lockedFolders[strings.ToLower(m.currentF)] = true

	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'z'}})
	if cmd != nil {
		if done := cmd(); done != nil {
			m.Update(done)
		}
	}

	if len(mock.UnflaggedIDs) != 0 || mock.SetFlaggedCalls != 1 {
		t.Errorf("undo under a locked folder reached the server: unflagged=%v calls=%d, want no second call", mock.UnflaggedIDs, mock.SetFlaggedCalls)
	}
	if !m.showError {
		t.Errorf("undo under a locked folder: showError=%v, want the refusal shown", m.showError)
	}
}
