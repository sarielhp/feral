package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// In the unified inbox a bulk action must refuse the read-only account's
// batch by name (as dispatchBulkFlagged does) instead of counting the
// read-only decorator's simulated move (nil error) as done. AGENTS.md:
// an account's own read_only counts as --read-only on every path, gated
// with mailclient.Refuses per client.
func TestUnifiedBulkMoveSkipsReadOnlyAccount(t *testing.T) {
	m, personal, workBackend := unifiedFixture()
	workRO := mailclient.NewCheckingMailClient(
		mailclient.NewReadOnlyMailClient(workBackend, "Work"), "Work", nil)
	for i := range m.cfg.Accounts {
		if m.cfg.Accounts[i].Name == "Work" {
			m.cfg.Accounts[i].ReadOnly = true
		}
	}
	m.bk.Clients = workStubClients(personal, workRO)
	m.taggedIDs = map[email.ID]bool{"w1": true, "p1": true}

	_, cmd := m.bulkArchiveTagged()
	if cmd == nil {
		t.Fatal("bulk archive dispatched no command")
	}
	done, ok := cmd().(bulkArchiveDoneMsg)
	if !ok {
		t.Fatalf("done message = %T, want bulkArchiveDoneMsg", cmd())
	}
	if len(workBackend.MovedEmails) != 0 {
		t.Fatalf("read-only Work backend was moved from: %+v", workBackend.MovedEmails)
	}
	if !slices.Equal(done.ids, []email.ID{"p1"}) {
		t.Errorf("done ids = %v, want only [p1]: w1's simulated move must not count as done", done.ids)
	}
	if done.err == nil || !strings.Contains(done.err.Error(), "Work") {
		t.Errorf("err = %v, want the Work read-only refusal reported", done.err)
	}
	if len(personal.MovedEmails) != 1 {
		t.Errorf("personal moves = %+v, want p1 archived (one read-only account must not stop the others)", personal.MovedEmails)
	}
}
