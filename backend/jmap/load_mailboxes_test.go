package jmap

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"

	"git.sr.ht/~rockorager/go-jmap"
)

// A Mailbox/get answered with a method-level serverFail names no mailbox at
// all. It is a failed load, not an account with no mailboxes: loadMailboxes
// must report the failure and keep the mailbox map it already holds -- wiping
// the map to empty while returning nil makes init believe the (empty)
// mailbox list is loaded, so a later get-or-create creates a second copy of
// a folder the server already holds instead of finding the one that is
// there.
func TestLoadMailboxes_MethodErrorKeepsPreviousMap(t *testing.T) {
	c := &client{
		config:  &cfg_g.Config{},
		account: cfg_acc.AccountConfig{Name: "test"},
		accID:   "acc-1",
		mailboxID: map[string]jmap.ID{
			"Inbox": "mb-inbox", "Archive": "mb-archive",
		},
		rep: report.Or(nil),
		client: &jmap.Client{
			Session:    newTestMailSession("https://test.local/api"),
			HttpClient: jsonTransportClient(`{"sessionState":"s","methodResponses":[["error",{"type":"serverFail","description":"boom"},"0"]]}`),
		},
	}

	err := c.loadMailboxes()
	if err == nil {
		t.Fatal("loadMailboxes returned nil after a Mailbox/get serverFail; it must report the failure")
	} else if !strings.Contains(err.Error(), "serverFail") {
		t.Fatalf("loadMailboxes error = %v, want it to name the serverFail", err)
	}
	if id, ok := c.mailboxID["Inbox"]; !ok || id != "mb-inbox" {
		t.Errorf("mailboxID after the failed load = %v, want the previously loaded Inbox kept", c.mailboxID)
	}
	if id, ok := c.mailboxID["Archive"]; !ok || id != "mb-archive" {
		t.Errorf("mailboxID after the failed load = %v, want the previously loaded Archive kept", c.mailboxID)
	}
	if !c.needMailboxesRetry {
		t.Error("needMailboxesRetry after the failed load = false, want true so the next init reloads")
	}
}
