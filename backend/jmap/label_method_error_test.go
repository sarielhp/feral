package jmap

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"

	"git.sr.ht/~rockorager/go-jmap"
)

// labelMethodErrorClient builds a client answered with a method-level
// serverFail, for the rename and delete tests below and the GetLabelItems
// test in label_items_test.go.
func labelMethodErrorClient(mailboxID map[string]jmap.ID) *client {
	return &client{
		config:    &cfg_g.Config{},
		account:   cfg_acc.AccountConfig{Name: "test"},
		accID:     "acc-1",
		mailboxID: mailboxID,
		rep:       report.Or(nil),
		client: &jmap.Client{
			Session:    newTestMailSession("https://test.local/api"),
			HttpClient: jsonTransportClient(`{"sessionState":"s","methodResponses":[["error",{"type":"serverFail","description":"boom"},"0"]]}`),
		},
	}
}

// A Mailbox/set method-level error refuses the rename as a whole:
// RenameLabel must return it instead of reporting the mailbox renamed.
func TestRenameLabel_MethodError(t *testing.T) {
	c := labelMethodErrorClient(map[string]jmap.ID{"Old": "mb-old"})

	err := c.RenameLabel(label.FromServer("Old"), label.FromServer("New"))
	if err == nil {
		t.Fatal("RenameLabel returned nil after Mailbox/set answered serverFail")
	} else if !strings.Contains(err.Error(), "serverFail") {
		t.Fatalf("RenameLabel error = %v, want it to name the serverFail", err)
	}
}

// A Mailbox/set method-level error refuses the deletion as a whole:
// DeleteLabel must return it instead of reporting the mailbox deleted.
func TestDeleteLabel_MethodError(t *testing.T) {
	c := labelMethodErrorClient(map[string]jmap.ID{"Old": "mb-old"})

	err := c.DeleteLabel(label.FromServer("Old"))
	if err == nil {
		t.Fatal("DeleteLabel returned nil after Mailbox/set answered serverFail")
	} else if !strings.Contains(err.Error(), "serverFail") {
		t.Fatalf("DeleteLabel error = %v, want it to name the serverFail", err)
	}
}
