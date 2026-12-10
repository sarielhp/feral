package tui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
)

// Triage shows one message: the body on screen must be the message its
// cursor names. When a folder reload lands in triage (the periodic
// recheck) and the message being shown is no longer listed, triage must
// not keep showing that gone message's body over a cursor that now
// names another -- a decision key would act on the cursor's message,
// not the one the person read.
func TestTriage_ReloadReshowsCursorMessage(t *testing.T) {
	m, _ := triageTestModel(t, false)
	openTriage(t, m)
	if view := m.View(); !strings.Contains(view, "Body one.") {
		t.Fatalf("triage did not show t1 first:\n%s", view)
	}

	rest := []email.Email{m.rawEmails[1], m.rawEmails[2]}
	_, cmd := m.Update(emailsLoadedMsg{
		folder: "INBOX", emails: rest, flagGen: m.flagGen,
	})
	drain(t, m, cmd)

	if len(m.emails) == 0 || m.selectedID != m.emails[m.eIdx].ID {
		t.Fatalf("selection %q at %d is not the row shown", m.selectedID, m.eIdx)
	}
	if m.triageOpen && !strings.Contains(m.View(), "Body three.") {
		t.Fatalf("triage still shows the gone message over cursor %q:\n%s", m.selectedID, m.View())
	}
}
