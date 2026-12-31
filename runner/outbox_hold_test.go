package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"syscall"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/outbox"
	"github.com/sarielhp/feral/report"
)

// TestOutboxFlush_HoldsWhatMayHaveBeenSent: feral watch flushes on every
// poll, and an entry whose send failed used to stay queued whatever the
// failure, so a send whose answer was lost was sent again by the next poll.
// A failure that leaves the outcome unknown now holds the entry -- the next
// flush does not attempt it -- while one that says the message was not sent
// keeps it queued for the next flush, as before.
func TestOutboxFlush_HoldsWhatMayHaveBeenSent(t *testing.T) {
	cases := []struct {
		name string
		err  error
		held bool
	}{
		{"backend says the outcome is unknown", fmt.Errorf("send draft: %w: status 500", mailclient.ErrSendOutcomeUnknown), true},
		{"connection reset after sending", &url.Error{Op: "Post", URL: "https://example.com/send", Err: syscall.ECONNRESET}, true},
		{"answer cut off", fmt.Errorf("reading answer: %w", io.ErrUnexpectedEOF), true},
		{"deadline after connecting", fmt.Errorf("send: %w", context.DeadlineExceeded), true},
		{"server unreachable", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}, false},
		{"refused with an answer", errors.New("send draft returned status 403: forbidden"), false},
		{"read-only", mailclient.ErrReadOnlyOperationBlocked, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			config := &cfg_g.Config{Accounts: []cfg_acc.AccountConfig{{Name: "acct"}}, Paths: cfg_g.Paths{CacheRoot: dir}}
			e, err := outbox.EnqueueEntry(outbox.Dir(dir), outbox.Entry{Account: "acct", Sender: outbox.SenderFor(config.Accounts[0]), To: []string{"b@example.com"}, Subject: "hello"}, []byte("Subject: hello\r\n\r\nbody"))
			if err != nil {
				t.Fatal(err)
			}
			mock := &mailclient.MockMailClient{FailOn: map[string]error{"SendEmail": tc.err}}
			svc := OutboxService{Rep: report.Discard(), SendClient: func(*cfg_g.Config, string, report.Reporter) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
				return mock, &cfg_acc.AccountConfig{Name: "acct"}, nil
			}}

			results, err := svc.Flush(config)
			if err != nil || len(results) != 1 || results[0].Success || results[0].Held != tc.held {
				t.Fatalf("first flush = %+v, %v; want one failure, held %v", results, err, tc.held)
			}
			again, _ := svc.Flush(config)
			if attempted := len(again) == 1; attempted == tc.held {
				t.Errorf("second flush attempted the entry: %v; want %v", attempted, !tc.held)
			}
			entries, _ := outbox.List(outbox.Dir(dir))
			if len(entries) != 1 || entries[0].ID != e.ID || entries[0].Held != tc.held {
				t.Errorf("outbox after the flushes = %+v; want the entry kept, held %v", entries, tc.held)
			}
		})
	}
}
