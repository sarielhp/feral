package jmap

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// nestedOnlyClient is an account whose only Spam and Receipts are inside other
// folders. sent collects every request but the mailbox listing.
func nestedOnlyClient(t *testing.T) (c *client, sent *[]string) {
	t.Helper()
	sent = &[]string{}
	c = mailboxListTestClient(mockTransport(func(req *http.Request) *http.Response {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
		}
		answer := `{"sessionState":"s","methodResponses":[["Mailbox/get",{"accountId":"acc-1","list":[
			{"id":"in","name":"Inbox","role":"inbox"},{"id":"res","name":"Research"},{"id":"fin","name":"Finance"},
			{"id":"rs","name":"Spam","parentId":"res"},{"id":"fr","name":"Receipts","parentId":"fin"}]},"0"]]}`
		if !strings.Contains(string(body), "Mailbox/get") {
			*sent = append(*sent, string(body))
			answer = `{"sessionState":"s","methodResponses":[["Mailbox/set",{"accountId":"acc-1","created":{"new-mb":{"id":"new"}}},"0"]]}`
		}
		return &http.Response{
			StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(answer)), Request: req,
		}
	}))
	c.account = cfg_acc.AccountConfig{Name: "test", SpamFolder: "Spam"}
	c.config.SpamFolder = "Spam"
	if err := c.loadMailboxes(); err != nil {
		t.Fatal(err)
	}
	return c, sent
}

// Research/Spam stood in for a missing Spam, and emptying the spam folder
// deleted it for good.
func TestNestedFolderNeverStandsInForATopLevelOne(t *testing.T) {
	acts := map[string]func(*client) error{
		"empty spam": (*client).DeleteAllSpam,
		"move": func(c *client) error {
			return c.MoveEmail([]email.ID{"m"}, label.FromServer("Inbox"), label.FromServer("Receipts"))
		},
		"copy": func(c *client) error {
			return c.CopyEmail([]email.ID{"m"}, label.FromServer("Inbox"), label.FromServer("Receipts"))
		},
		"delete a label": func(c *client) error { return c.DeleteLabel(label.FromServer("Receipts")) },
	}
	for name, act := range acts {
		t.Run(name, func(t *testing.T) {
			c, sent := nestedOnlyClient(t)
			backendtest.RefusesNestedNamesake(t, func() error { return act(c) }, sent)
		})
	}
}

// Asked for outright, the folder is made at the top.
func TestEnsureLabelExistsIgnoresANestedNamesake(t *testing.T) {
	c, sent := nestedOnlyClient(t)
	if err := c.EnsureLabelExists(label.FromServer("Receipts")); err != nil {
		t.Fatal(err)
	}
	if len(*sent) != 1 || !strings.Contains((*sent)[0], `"name":"Receipts"`) || strings.Contains((*sent)[0], "parentId") {
		t.Errorf("requests = %v; want one top-level create", *sent)
	}
}

// The inbox is asked for as "Inbox" whatever the account's language calls it.
func TestInboxIsFoundByItsRole(t *testing.T) {
	c, _ := nestedOnlyClient(t)
	c.mailboxID["Posteingang"] = c.mailboxID["Inbox"]
	delete(c.mailboxID, "Inbox")
	if id, err := c.findMailboxID("Inbox"); err != nil || id != "in" {
		t.Errorf("Inbox = %q, %v; want the mailbox whose role is inbox", id, err)
	}
}
