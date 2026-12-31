package outlook_test

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/backend/outlook"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/outbox"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/runner"
)

// An outbox flush through a real Outlook client whose OAuth token
// cannot be acquired (expired, needs re-authentication, no interactive
// sign-in possible) must leave the entry queued, not held.
//
// AGENTS.md (outbox/): "A failure that says the message was not sent --
// unreachable, a 4xx, a 429 or 503, an expired token -- stays queued as
// before", while only a failure at the step that sends whose outcome is
// unknown is held. Token acquisition happens inside
// oauthTransport.RoundTrip before base.RoundTrip is ever called: no
// request reaches Graph, so the message certainly was not sent.
// SendEmail nevertheless wraps every client.Do error as
// mailclient.ErrSendOutcomeUnknown (messages.go), and
// mailclient.OutcomeUnknown trusts that sentinel (its offline exemption
// rescues dial failures, but nothing rescues a token failure), so the
// flush holds the entry and no later flush attempts it -- the entry sits
// in held/ until manually released even after the user re-authenticates.
//
// Gmail and JMAP return their pre-send auth errors unwrapped; only Outlook
// marks a pre-request token failure as an unknown send outcome.
func TestOutboxFlushTokenFailureStaysQueued(t *testing.T) {
	root := t.TempDir()
	cfgDir := t.TempDir() // no token file: acquiring one needs interactive sign-in
	acc := cfg_acc.AccountConfig{Name: "work", Type: "outlook", Username: "me@example.com", UserEmail: "me@example.com"}
	clientCfg := &cfg_g.Config{
		Paths:        cfg_g.Paths{ConfigDir: cfgDir, CacheRoot: root},
		AccountCache: cachedir.At(t.TempDir()),
	}
	backendClient := outlook.NewClient(acc, clientCfg, report.Discard())

	dir := outbox.Dir(root)
	raw := []byte("From: me@example.com\r\nTo: you@example.com\r\nSubject: hi\r\n\r\nbody\r\n")
	if _, err := outbox.EnqueueEntry(dir, outbox.Entry{Account: acc.Name, Sender: outbox.SenderFor(acc), To: []string{"you@example.com"}, Subject: "hi"}, raw); err != nil {
		t.Fatal(err)
	}

	flushCfg := &cfg_g.Config{Accounts: []cfg_acc.AccountConfig{acc}, Paths: cfg_g.Paths{CacheRoot: root, ConfigDir: cfgDir}}
	svc := runner.OutboxService{
		Rep: report.Discard(),
		SendClient: func(*cfg_g.Config, string, report.Reporter) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
			return backendClient, &acc, nil
		},
	}

	results, err := svc.Flush(flushCfg)
	if err != nil || len(results) != 1 {
		t.Fatalf("flush = %+v, %v; want one failed result", results, err)
	}
	if !strings.Contains(results[0].Err, "account needs re-authentication") {
		t.Fatalf("flush error = %q, want the token re-authentication refusal (no other failure is set up)", results[0].Err)
	}
	if results[0].Held {
		t.Errorf("entry held after a pre-send token failure; want it left queued (an expired token says the message was not sent)")
	}
	entries, listErr := outbox.List(dir)
	if listErr != nil || len(entries) != 1 || entries[0].Held {
		t.Fatalf("outbox after flush = %+v, %v; want the entry still queued, not held", entries, listErr)
	}

	again, err := svc.Flush(flushCfg)
	if err != nil || len(again) != 1 {
		t.Errorf("second flush = %+v, %v; want the queued entry attempted again, not skipped as held", again, err)
	}
}
