package runner

import (
	"testing"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/snooze"
)

// Waking through a client whose moves are only simulated (the read-only
// decorator around a backend whose config flags are clear, as the factory
// builds for imap) must keep the snooze record: removing it would strand
// the message in the snooze folder with nothing left to bring it back,
// while claiming it is back in the inbox unread.
func TestSnoozeWakeOnReadOnlyDecoratorKeepsEntry(t *testing.T) {
	root := t.TempDir()
	account := cachedir.ForAccount(root, "work")
	id := email.ID("msg-1")
	if err := msg.Store(account, id, []byte("From: a@example.com\r\nSubject: hi\r\n\r\nbody\r\n"), time.Now()); err != nil {
		t.Fatal(err)
	}
	clientCfg := &cfg_g.Config{SelectedAccount: "work", AccountCache: account}
	clientCfg.CacheRoot = root
	clientCfg.ConfigDir = root
	mock := &mailclient.MockMailClient{Cfg: clientCfg, Labels: []string{"INBOX", "Snoozed"}}
	client := mailclient.NewCheckingMailClient(mailclient.NewReadOnlyMailClient(mock, "work"), "work", &cache.NoOpCacheStore{})

	now := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	if _, err := snooze.Put(root, snooze.Entry{
		Account: "work", ID: id, Until: now.Add(-time.Hour),
		FromFolder: "INBOX", Folder: "Snoozed", Subject: "hi", SnoozedAt: now.Add(-2 * time.Hour),
	}, false); err != nil {
		t.Fatal(err)
	}

	config := &cfg_g.Config{
		SelectedAccount: "work",
		Accounts:        []cfg_acc.AccountConfig{{Name: "work", Type: "imap"}},
	}
	config.CacheRoot = root
	config.ConfigDir = root

	svc := SnoozeService{Rep: report.Discard(), Now: func() time.Time { return now },
		ClientFor: func(cfg_acc.AccountConfig, *cfg_g.Config) (snooze.WakeClient, error) { return client, nil }}
	woken, _ := svc.Wake(config, nil)
	if len(woken) != 0 {
		t.Errorf("woke %+v through a simulating client; want nothing woken", woken)
	}
	entries, err := svc.List(config)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("snooze record after a simulated wake = %+v; want the entry kept", entries)
	}
}
