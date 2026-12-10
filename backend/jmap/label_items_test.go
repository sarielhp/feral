package jmap

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"

	"git.sr.ht/~rockorager/go-jmap"
)

// TestGetLabelItems_CarriesTheMailboxRole: a folder listing says what the
// server says each mailbox is for. Snooze reads it to keep out of Fastmail's
// own Snoozed mailbox (role "snoozed"), checked live on 2026-11-24.
func TestGetLabelItems_CarriesTheMailboxRole(t *testing.T) {
	const body = `{"sessionState":"state","methodResponses":[["Mailbox/get",{"accountId":"acc-1","state":"s","list":[` +
		`{"id":"mb-1","name":"Snoozed","role":"snoozed","totalEmails":0,"unreadEmails":0},` +
		`{"id":"mb-2","name":"Projects","totalEmails":3,"unreadEmails":1}` +
		`],"notFound":[]},"0"]]}`
	c := &client{
		config:  &cfg_g.Config{},
		account: cfg_acc.AccountConfig{Name: "test"},
		accID:   "acc-1",
		client: &jmap.Client{
			Session: newTestMailSession("https://test.local/api"),
			HttpClient: &http.Client{Transport: mockTransport(func(*http.Request) *http.Response {
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
			})},
		},
	}
	items, err := c.GetLabelItems()
	if err != nil {
		t.Fatalf("GetLabelItems: %v", err)
	}
	roles := map[string]string{}
	for _, it := range items {
		roles[it.FullName] = it.Role
	}
	if roles["Snoozed"] != "snoozed" || roles["Projects"] != "" || len(roles) != 2 {
		t.Errorf("roles = %v; want Snoozed:snoozed and Projects with none", roles)
	}
}

// A Mailbox/get answered with a method-level serverFail lists no mailbox.
// GetLabelItems must report that failure: returning an empty listing with a
// nil error is taken by the checking decorator as a successful listing and
// persisted as the cached label listing, although the server holds
// mailboxes the empty cache now denies exist.
func TestGetLabelItems_MethodError(t *testing.T) {
	c := labelMethodErrorClient(map[string]jmap.ID{"Inbox": "mb-inbox"})

	items, err := c.GetLabelItems()
	if err == nil {
		t.Fatalf("GetLabelItems returned %v items and nil error after a Mailbox/get serverFail", len(items))
	}
	if !strings.Contains(err.Error(), "serverFail") {
		t.Fatalf("GetLabelItems error = %v, want it to name the serverFail", err)
	}
}
