package jmap

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"

	"git.sr.ht/~rockorager/go-jmap"
)

// TestGetOrCreateMailboxDoesNotResendCreateWhenRecheckFails: createMailboxLevel's contract is that before each
// retry of an ambiguously-failed Mailbox/set Create it re-checks whether the
// mailbox now exists, so a create whose response was lost is discovered
// instead of duplicated. When that re-check itself fails (the mailbox list
// cannot be read), existence is unknown -- the code must not resend the
// create, yet recheckMailboxExists swallows the load error as "not there"
// and the loop creates again.
func TestGetOrCreateMailboxDoesNotResendCreateWhenRecheckFails(t *testing.T) {
	noRetryDelay(t)
	var getCalls, setCalls atomic.Int32

	problem := func(req *http.Request, status int, body string) *http.Response {
		return &http.Response{
			StatusCode: status,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}
	}
	transport := mockTransport(func(req *http.Request) *http.Response {
		body, _ := io.ReadAll(req.Body)
		switch {
		case strings.Contains(string(body), "Mailbox/set"):
			setCalls.Add(1)
			// Ambiguous failure: the create may have landed.
			return problem(req, http.StatusServiceUnavailable, `{"type":"serviceUnavailable","status":503,"detail":"retry later"}`)
		case strings.Contains(string(body), "Mailbox/get"):
			n := getCalls.Add(1)
			if n <= 2 {
				// The existence checks before the first create:
				// the mailbox genuinely is not there yet.
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"sessionState":"state","methodResponses":[["Mailbox/get",{"list":[]},"0"]]}`)),
					Request:    req,
				}
			}
			// Every later read -- the re-check before a retry --
			// fails, so existence cannot be established.
			return problem(req, http.StatusServiceUnavailable, `{"type":"serviceUnavailable","status":503,"detail":"retry later"}`)
		default:
			t.Fatalf("unexpected JMAP method call: %s", body)
			return nil
		}
	})

	c := &client{
		config:    &cfg_g.Config{},
		account:   cfg_acc.AccountConfig{Name: "test"},
		accID:     "acc-1",
		mailboxID: map[string]jmap.ID{},
		rep:       report.Or(nil),
		client:    &jmap.Client{Session: newTestMailSession("https://test.local/api"), HttpClient: &http.Client{Transport: transport}},
	}
	// init() must not join the request stream: the client is preset.
	c.needMailboxesRetry = false

	_, err := c.getOrCreateMailbox("keep")
	if err == nil {
		t.Fatal("getOrCreateMailbox returned nil although the create failed and its existence could not be re-checked")
	}
	if got := setCalls.Load(); got != 1 {
		t.Errorf("Mailbox/set create was sent %d times; after an ambiguous failure whose re-check failed it must not be resent (existence unknown), want exactly 1", got)
	}
}
