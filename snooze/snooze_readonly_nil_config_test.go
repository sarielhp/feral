package snooze

import (
	"testing"

	"github.com/sarielhp/feral/mailclient"
)

// writable returns nil as soon as Config() is nil, before it ever asks
// mailclient.ClientRefuses -- yet ClientRefuses detects the read-only
// decorator by walking the wrappers, config or no config, and wakeOne
// in this same package checks it unconditionally. A read-only decorator
// over a client whose Config() is nil (a zero-value MockMailClient is
// such a client) therefore slips past prepare: EnsureLabelExists and
// MoveEmail are only simulated, but Snooze records the entry and
// reports success, leaving the record claiming a move that never
// happened -- the exact outcome writable's comment and the existing
// decorator test exist to refuse.
func TestSnoozeRefusesReadOnlyClientWithNilConfig(t *testing.T) {
	root := t.TempDir()
	raw := &mailclient.MockMailClient{
		Labels:          []string{"INBOX", "Archive"},
		BackendTypeVal:  "jmap",
		CapabilitiesVal: mailclient.Capabilities{FoldersHaveRoles: true},
	}
	if raw.Config() != nil {
		t.Fatalf("precondition: raw.Config() = %v; want nil for this test", raw.Config())
	}
	decorated := mailclient.NewCheckingMailClient(
		mailclient.NewReadOnlyMailClient(raw, "work"), "work", nil)
	if decorated.Config() != nil {
		t.Fatalf("precondition: decorated.Config() = %v; want nil", decorated.Config())
	}
	if !mailclient.Refuses(decorated) {
		t.Fatal("precondition: decorated client does not refuse mutations")
	}

	done, err := Snooze(decorated, request(root), []Item{{ID: "m1", Folder: "INBOX", Subject: "Lunch", From: "a@example.com"}})
	if err == nil {
		t.Fatalf("snoozed through a simulating read-only client with nil config: done=%v err=nil; want a refusal before anything is recorded", done)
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
