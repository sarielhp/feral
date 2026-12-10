package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// B (block sender) on an account that is read-only only through its
// decorator (an imap account: Config.ReadOnly and the account's read_only
// are both false, the factory's ReadOnlyMailClient is the only barrier)
// must refuse, as the TUI block key does under --read-only. Instead the
// modal opens and cmdBlockSender writes the blacklist/rule to config.json
// and purges the contacts history before ExportRules and the move are
// simulated/blocked -- a local record of a block that never reached the
// server.
func TestBlockSenderOnReadOnlyDecoratorWritesNothing(t *testing.T) {
	cfgDir := t.TempDir()
	cacheRoot := t.TempDir()
	configPath := filepath.Join(cfgDir, "config.json")
	seed := []byte(`{"accounts":[{"name":"imapacct","type":"imap","username":"u@example.com","imap_host":"imap.example.com"}]}`)
	if err := os.WriteFile(configPath, seed, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg_g.ForbidConfigWrites(false)

	cfg := &cfg_g.Config{
		SelectedAccount: "imapacct",
		Accounts: []cfg_acc.AccountConfig{
			{Name: "imapacct", Type: "imap", Username: "u@example.com"},
		},
		Paths:        cfg_g.Paths{CacheRoot: cacheRoot, ConfigDir: cfgDir},
		AccountCache: cachedir.At(t.TempDir()),
	}
	backend := &mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"}
	client := mailclient.NewReadOnlyMailClient(backend, "imapacct")

	m := newTuiModel(client, "INBOX", nil)
	m.cfg = cfg
	const id = email.ID("b1")
	m.emails = []email.Email{{ID: id, FromRaw: "Spammer <spammer@bad.example>", FromEmail: "spammer@bad.example"}}
	m.rawEmails = m.emails
	m.eIdx, m.selectedID = 0, id

	m.promptBlockSender()
	if _, cmd := m.executeBlock(blockDestTrash); cmd != nil {
		cmd()
	}

	fc, err := cfg_g.LoadConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, acc := range *fc.Accounts {
		for _, r := range acc.Rules {
			if r.Sender == "spammer@bad.example" {
				t.Errorf("config gained a block rule for %s (%+v) although the account is read-only and ExportRules/move were simulated", r.Sender, r)
			}
		}
		for _, b := range acc.Blacklist {
			if b == "spammer@bad.example" {
				t.Errorf("config blacklist gained %s although the account is read-only", b)
			}
		}
	}
}
