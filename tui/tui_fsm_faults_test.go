package tui

import (
	"errors"
	"math/rand/v2"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// fsmFaultMethods are the mutating, search and folder methods that the
// fault-injected walk fails at random, leaving reads and listing intact so
// every target screen stays reachable.
var fsmFaultMethods = []string{
	"MoveEmail",
	"CopyEmail",
	"DeleteMessages",
	"MarkAsRead",
	"MarkAsUnread",
	"SetFlagged",
	"ReportSpam",
	"SearchEmails",
	"EnsureLabelExists",
	"RenameLabel",
	"DeleteLabel",
	"UploadRawEmail",
	"SendEmail",
}

// From every screen, random keys against a backend that randomly fails
// mutating, search and folder operations never leave the model in a state it
// cannot be in, and nothing panics.
func TestFSM_RandomWalkUnderBackendFaults(t *testing.T) {
	fsmIsolate(t)
	walkFromEveryScreen(t, 45, func(rng *rand.Rand) *fsmDriver {
		d := newFSMDriver(t, newFSMMailbox(t))
		installFSMFaults(t, d.m.client, rng)
		d.late = rng
		return d
	})
}

// installFSMFaults configures deterministic seeded failures on the fresh mock
// before the walk starts, plus one per-message refusal so batch operations
// produce a PartialMoveError.
func installFSMFaults(t *testing.T, client mailclient.MailClient, rng *rand.Rand) {
	t.Helper()
	mock, ok := client.(*mailclient.MockMailClient)
	if !ok {
		t.Errorf("walk client is %T, want *mailclient.MockMailClient", client)
		return
	}
	mock.FailOn = make(map[string]error)
	for _, method := range fsmFaultMethods {
		if rng.IntN(100) < 40 {
			mock.FailOn[method] = errors.New("injected 503 service unavailable")
		}
	}
	mock.FailOnMessage = map[email.ID]error{
		"m2": errors.New("injected partial refusal"),
	}
}
