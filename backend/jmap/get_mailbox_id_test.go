package jmap

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"

	"git.sr.ht/~rockorager/go-jmap"
)

// mailboxListTestClient is a client whose mailbox list starts holding only
// the Inbox, answering through transport.
func mailboxListTestClient(transport http.RoundTripper) *client {
	return &client{
		config:    &cfg_g.Config{},
		account:   cfg_acc.AccountConfig{Name: "test"},
		accID:     "acc-1",
		mailboxID: map[string]jmap.ID{"Inbox": "mb-inbox"},
		rep:       report.Or(nil),
		client: &jmap.Client{
			Session:    newTestMailSession("https://test.local/api"),
			HttpClient: &http.Client{Transport: transport},
		},
	}
}

// When the cached mailbox list misses and the reload itself fails, the
// failure is the reload's -- not "mailbox not found", which asserts the
// mailbox does not exist and sends callers down the create path.
func TestGetMailboxID_ReloadFailure(t *testing.T) {
	transport := mockTransport(func(req *http.Request) *http.Response {
		return &http.Response{
			StatusCode: 500,
			Status:     "500 Internal Server Error",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("boom")),
			Request:    req,
		}
	})

	c := mailboxListTestClient(transport)

	_, err := c.getMailboxID("Nope")
	if err == nil {
		t.Fatal("getMailboxID returned nil error for an unknown mailbox whose reload also failed")
	}
	if !strings.Contains(err.Error(), "retrieve mailboxes") && !strings.Contains(err.Error(), "500") && !strings.Contains(err.Error(), "boom") {
		t.Fatalf("getMailboxID error = %v, want the reload failure reported, not a bare not-found", err)
	}
}
