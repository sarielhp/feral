package runner

import (
	"fmt"
	"net/url"
	"syscall"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/outbox"
	"github.com/sarielhp/feral/report"
)

// A flush must hold, never resend, a message whose send failed after the
// connection was made with the outcome unknown (AGENTS.md, outbox/):
// "a reset, cut-off answer or timeout after connecting". ECONNABORTED --
// the connection aborted/reset by the peer after the request went out --
// is that failure exactly like ECONNRESET, which mailclient.OutcomeUnknown
// already holds for. Leaving it unheld makes the next flush (every watch
// poll) send the message again, delivering it twice.
func TestOutboxFlushHoldsConnectionAbortedSend(t *testing.T) {
	dir := t.TempDir()
	config := &cfg_g.Config{Accounts: []cfg_acc.AccountConfig{{Name: "acct"}}, Paths: cfg_g.Paths{CacheRoot: dir}}
	aborted := &url.Error{Op: "Post", URL: "https://example.com/send", Err: fmt.Errorf("read: %w", syscall.ECONNABORTED)}
	queueFlushFixture(t, config)
	mock := &mailclient.MockMailClient{FailOn: map[string]error{"SendEmail": aborted}}
	calls := 0
	svc := OutboxService{Rep: report.Discard(), SendClient: func(*cfg_g.Config, string, report.Reporter) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
		calls++
		return mock, &cfg_acc.AccountConfig{Name: "acct"}, nil
	}}
	results, err := svc.Flush(config)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Success || !results[0].Held {
		t.Fatalf("flush with a connection-aborted send = %+v, want one failure held as may-have-been-sent", results)
	}
	again, _ := svc.Flush(config)
	if len(again) != 0 {
		t.Errorf("second flush attempted a held entry (%+v, %d client builds); a may-have-been-sent message must never be resent", again, calls)
	}
}

func queueFlushFixture(t *testing.T, config *cfg_g.Config) {
	t.Helper()
	acc := config.Accounts[0]
	entry := outbox.Entry{Account: acc.Name, Sender: outbox.SenderFor(acc), To: []string{"b@example.com"}, Subject: "hello"}
	if _, err := outbox.EnqueueEntry(outbox.Dir(config.CacheRoot), entry, []byte("Subject: hello\r\n\r\nbody")); err != nil {
		t.Fatal(err)
	}
}
