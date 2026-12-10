package cli

import (
	"strings"
	"testing"
)

// An IMAP account is read-only by construction and counts as --read-only
// on every path (AGENTS.md), so muting its thread must refuse exactly as
// muting a read_only account does: the watcher could only simulate the
// archiving a muted thread asks for. muteByIDs must therefore gate on
// RefusesChanges(), not the account's ReadOnly field alone, which an
// IMAP account does not set, or it writes muted_threads.json for
// archiving that can never happen.
func TestMsgMuteRefusesIMAPAccount(t *testing.T) {
	session, _ := muteSession(t)
	session.Config.Accounts[0].Type = "imap" // read-only by construction, ReadOnly field unset

	err := muteByIDs(session, []string{"reply1"})
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("mute on an IMAP account: err = %v, want a read-only refusal", err)
	}
	if got := mutedKeys(t, session); len(got) != 0 {
		t.Errorf("mute on an IMAP account wrote muted threads %v; want none", got)
	}
}
