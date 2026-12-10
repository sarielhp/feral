package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/mailclient"
)

// spam sweep under the global --read-only flag reports what it would do and
// returns before purging the Spam senders from the contacts history. On a
// per-account read-only account every step is likewise only simulated by the
// decorator (political handling downgraded, training and the move faked), so
// the purge -- a local record written because the sweep supposedly happened
// -- must not run either.
func TestSpamSweepOnReadOnlyAccountKeepsContactsHistory(t *testing.T) {
	app.FlagReadOnly, app.FlagDryRun = false, false
	t.Cleanup(func() { app.FlagReadOnly, app.FlagDryRun = false, false })

	root := t.TempDir()
	acctDir := filepath.Join(root, "a")
	raw := "From: Spammer <spammer@example.com>\nSubject: Offer\nMessage-ID: <spam1@example.com>\n\nBuy now!"
	if err := msg.Store(cachedir.At(acctDir), "spam1", []byte(raw), time.Now()); err != nil {
		t.Fatalf("msg.Store: %v", err)
	}
	if err := folderindex.Add(cachedir.At(acctDir), "Spam", "spam1"); err != nil {
		t.Fatalf("folderindex.Add: %v", err)
	}
	historyPath := filepath.Join(root, "suggested_contacts.json")
	history := contacts.NewHistoryBook()
	history.Entries = []contacts.ScoredContact{{Contact: contacts.Contact{Emails: []string{"spammer@example.com"}}}}
	if err := contacts.SaveHistory(historyPath, history); err != nil {
		t.Fatalf("SaveHistory: %v", err)
	}

	acctCfg := &cfg_g.Config{
		ReadOnly: true, SelectedAccount: "a",
		Paths:        cfg_g.Paths{CacheRoot: root},
		AccountCache: cachedir.At(acctDir),
	}
	mock := &mailclient.MockMailClient{Cfg: acctCfg}
	client := mailclient.NewCheckingMailClient(mailclient.NewReadOnlyMailClient(mock, "a"), "a", &cache.NoOpCacheStore{})

	var out, errBuf bytes.Buffer
	session := &Session{
		// No global --read-only/--dry-run: only the account is read-only.
		Config: &cfg_g.Config{SelectedAccount: "a", Paths: cfg_g.Paths{CacheRoot: root},
			Accounts: []cfg_acc.AccountConfig{{Name: "a", Type: "gmail", ReadOnly: true}}},
		Out: &out,
		Err: &errBuf,
		Deps: Deps{Clients: stubClients{ForSelectedFn: func(*cfg_g.Config) (mailclient.MailClient, error) {
			return client, nil
		}}},
	}

	if _, err := captureOutput(func() error { return InitCLI(session).Execute([]string{"spam", "sweep"}) }); err != nil {
		t.Fatal(err)
	}
	after, err := contacts.LoadHistory(historyPath)
	if err != nil {
		t.Fatalf("LoadHistory: %v", err)
	}
	for _, e := range after.Entries {
		if strings.EqualFold(e.PrimaryEmail(), "spammer@example.com") {
			return // the sender is still in the history, as it should be
		}
	}
	t.Errorf("contacts history lost spammer@example.com: sweep on a read-only account purged it although training and the move were only simulated (entries=%v)", after.Entries)
}
