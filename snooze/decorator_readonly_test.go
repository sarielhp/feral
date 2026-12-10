package snooze

import (
	"testing"

	"github.com/sarielhp/feral/mailclient"
)

// A client wrapped in the read-only decorator -- the factory's
// Checking(ReadOnly(backend)) stack when the account refuses writes only
// through that decorator -- simulates MoveEmail and EnsureLabelExists
// without touching the server. Snoozing through it must refuse before
// anything is recorded: a snooze record for a move that never happened
// strands the message in its real folder while the record claims it waits
// in Snoozed.
func TestSnoozeRefusesReadOnlyDecorator(t *testing.T) {
	root := t.TempDir()
	raw := newClient(t, root, "work")
	// The factory's stack, with config flags that do not mirror the
	// decorator (as for an always-read-only backend): ReadOnly and DryRun
	// are both false on the underlying config.
	if raw.Cfg.ReadOnly || raw.Cfg.DryRun {
		t.Fatalf("precondition: cfg ReadOnly=%v DryRun=%v; want both false", raw.Cfg.ReadOnly, raw.Cfg.DryRun)
	}
	decorated := mailclient.NewCheckingMailClient(
		mailclient.NewReadOnlyMailClient(raw, "work"), "work", nil)
	if !mailclient.Refuses(decorated) {
		t.Fatal("precondition: decorated client does not refuse mutations")
	}

	done, err := Snooze(decorated, request(root), []Item{{ID: "m1", Folder: "INBOX", Subject: "Lunch", From: "a@example.com"}})
	if err == nil {
		t.Fatalf("snoozed through a simulating read-only client: done=%v err=nil; want a refusal before anything is recorded", done)
	}
	if len(done) != 0 {
		t.Fatalf("reported snoozed %v through a simulating client; want none", done)
	}
	if got := load(t, root); len(got) != 0 {
		t.Fatalf("record claims a snooze that did not happen: %+v; want no entries", got)
	}
	if len(raw.EnsuredLabels) != 0 || len(raw.MovedEmails) != 0 {
		t.Fatalf("server mutated: ensured %v moved %+v; want untouched", raw.EnsuredLabels, raw.MovedEmails)
	}
}
