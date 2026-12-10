package jmap

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// TestGetDraftsMailboxIDReportsReloadFailure: getDraftsMailboxID may fall back to the Inbox
// only when the server's mailbox list does not hold a Drafts mailbox
// (errMailboxNotFound) -- the sentinel errMailboxNotFound exists so callers
// act on "not there" and never on "could not be read". Here the first reload
// of the mailbox list fails transiently and the next one succeeds -- with a
// list that does hold Drafts. The fallback fires on the first failure
// anyway and files the draft in the Inbox: a read failure is reported as a
// missing mailbox.
func TestGetDraftsMailboxIDReportsReloadFailure(t *testing.T) {
	var calls atomic.Int32
	transport := mockTransport(func(req *http.Request) *http.Response {
		if calls.Add(1) == 1 {
			return &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"type":"invalidArguments","status":400,"detail":"boom"}`)),
				Request:    req,
			}
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"sessionState":"state","methodResponses":[["Mailbox/get",{"accountId":"acc-1","list":[{"id":"mb-drafts","name":"Drafts"},{"id":"mb-inbox","name":"Inbox"}]},"0"]]}`)),
			Request:    req,
		}
	})
	c := mailboxListTestClient(transport)

	id, err := c.getDraftsMailboxID()
	if err == nil {
		t.Fatalf("getDraftsMailboxID = %q, nil although the Drafts lookup's mailbox reload failed and its fallback (the Inbox, mb-inbox) was taken without re-checking Drafts; want the read failure reported", id)
	}
}
