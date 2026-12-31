package runner

import (
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/outbox"
	"github.com/sarielhp/feral/report"
)

// dyingClient sends and then ends the goroutine, as a kill between the
// server's answer and the outbox's bookkeeping does.
type dyingClient struct {
	*mailclient.MockMailClient
	sent *int
}

func (c dyingClient) SendEmail([]byte) error {
	*c.sent++
	panic("killed")
}

// A flush killed once the server had the message left it queued, and the next
// one sent it again.
func TestOutboxFlushKilledAfterTheSendDoesNotSendTwice(t *testing.T) {
	dir := t.TempDir()
	config := &cfg_g.Config{Accounts: []cfg_acc.AccountConfig{{Name: "acct"}}, Paths: cfg_g.Paths{CacheRoot: dir}}
	queueFlushFixture(t, config)
	sent := 0
	svc := OutboxService{Rep: report.Discard(), SendClient: func(*cfg_g.Config, string, report.Reporter) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
		return dyingClient{&mailclient.MockMailClient{}, &sent}, &cfg_acc.AccountConfig{Name: "acct"}, nil
	}}
	for range 2 {
		func() {
			defer func() { _ = recover() }()
			_, _ = svc.Flush(config)
		}()
	}
	if sent != 1 {
		t.Errorf("sent %d times, want once", sent)
	}
	entries, err := outbox.List(outbox.Dir(dir))
	if err != nil || len(entries) != 1 || !entries[0].Held {
		t.Errorf("outbox = %+v, %v; want the entry held for the user to check", entries, err)
	}
}
