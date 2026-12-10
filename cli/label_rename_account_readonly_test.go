package cli

import (
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
)

// A per-account read-only account's label rename is only simulated by the
// read-only decorator inside the checking client, exactly as under the global
// --read-only flag. The rules in config must therefore keep pointing at the
// old label, as TestLabelRenameSavesNoRulesUnderReadOnly pins for the global
// flag; gating that save on the session's global flag alone rewrites them.
func TestLabelRenameOnReadOnlyAccountSavesNoRules(t *testing.T) {
	cfg_g.ForbidConfigWrites(false)
	t.Cleanup(func() { cfg_g.ForbidConfigWrites(false) })
	app.FlagReadOnly, app.FlagDryRun = false, false
	t.Cleanup(func() { app.FlagReadOnly, app.FlagDryRun = false, false })

	cfgDir := t.TempDir()
	path := filepath.Join(cfgDir, "config.json")
	accounts := []cfg_acc.AccountConfig{{Name: "a", Type: "gmail", Username: "a@example.com", ReadOnly: true,
		Rules: []cfg_acc.Rule{{Sender: "news@example.com", Label: "Old"}}}}
	if err := cfg_g.SaveConfigFile(path, &cfg_g.FileConfig{Accounts: &accounts}); err != nil {
		t.Fatal(err)
	}
	// A writable session records the configuration directory's manifest at
	// startup, before any command runs (the global-flag test above never
	// reaches it: its session is read-only). Record it here too, so the
	// snapshot measures what the rename does, not the startup.
	if err := meta.OpenDir(cfgDir, meta.ConfigDirFile, app.Version, true); err != nil {
		t.Fatal(err)
	}
	before := snapshotDir(t, cfgDir)

	acctCfg := &cfg_g.Config{ReadOnly: true, SelectedAccount: "a", Paths: cfg_g.Paths{ConfigDir: cfgDir}}
	mock := &mailclient.MockMailClient{Labels: []string{"Old"}, Cfg: acctCfg}
	// The production stack for a read-only account: Checking(ReadOnly(backend)).
	client := mailclient.NewCheckingMailClient(mailclient.NewReadOnlyMailClient(mock, "a"), "a", &cache.NoOpCacheStore{})
	session := &Session{
		// No global --read-only/--dry-run: only the account is read-only.
		Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: cfgDir}, Accounts: accounts, SelectedAccount: "a"},
		Deps: Deps{Clients: stubClients{ForSelectedFn: func(*cfg_g.Config) (mailclient.MailClient, error) {
			return client, nil
		}}},
	}
	if _, err := captureOutput(func() error { return InitCLI(session).Execute([]string{"label", "rename", "Old", "New"}) }); err != nil {
		t.Fatal(err)
	}
	after := snapshotDir(t, cfgDir)
	for p, data := range before {
		if after[p] != data {
			t.Errorf("%s changed for a simulated rename on a read-only account", p)
		}
	}
	if len(after) != len(before) {
		t.Errorf("files under the config directory went from %d to %d", len(before), len(after))
	}
}
