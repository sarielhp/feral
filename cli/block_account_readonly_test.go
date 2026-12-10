package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
)

// msg block under the global --read-only flag is refused outright
// (refuseLocalWrite), because its blacklist, rules and contacts purge would
// describe a move the decorator only simulated. A per-account read-only
// account refuses the same way: its client's move is simulated too, so
// blockByIDs must refuse instead of writing the Trash rule/blacklist to
// config for a move that never happened.
func TestBlockRefusesReadOnlyAccount(t *testing.T) {
	session, configPath, acctDir := setupTestBlockSession(t)

	mock := &mailclient.MockMailClient{Labels: blockTestFolders}
	session.Deps.Clients = stubClients{
		ForSelectedFn: func(c *cfg_g.Config) (mailclient.MailClient, error) {
			acctCfg := *c
			acctCfg.CacheRoot = acctDir
			acctCfg.AccountCache = cachedir.At(acctDir)
			// The account itself is read-only, independent of the session's
			// global flag, and the client is the production stack for that:
			// Checking(ReadOnly(backend)).
			acctCfg.ReadOnly = true
			mock.Cfg = &acctCfg
			return mailclient.NewCheckingMailClient(
				mailclient.NewReadOnlyMailClient(mock, "default"), "default", &cache.NoOpCacheStore{}), nil
		},
	}

	raw := "From: Sales Bot <bot@vendor.example>\nSubject: Special Offer\nMessage-ID: <offer123@vendor.example>\n\nBuy now!"
	if err := msg.Store(cachedir.At(acctDir), "offer123", []byte(raw), time.Now()); err != nil {
		t.Fatalf("msg.Store: %v", err)
	}
	if err := folderindex.Add(cachedir.At(acctDir), "INBOX", "offer123"); err != nil {
		t.Fatalf("folderindex.Add: %v", err)
	}

	err := blockByIDs(session, []string{"offer123"}, true, false)
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("blockByIDs on a read-only account: err = %v, want a refusal (nothing may be recorded for a simulated move)", err)
	}
	loaded, loadErr := cfg_g.LoadConfigFile(configPath)
	if loadErr != nil {
		t.Fatalf("load config: %v", loadErr)
	}
	if rules := (*loaded.Accounts)[0].Rules; len(rules) != 0 {
		t.Errorf("rules written for a block that did not happen on a read-only account: %+v", rules)
	}
}
