package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// Under --dry-run no command writes config.json (SaveConfigFile refuses), so
// a blacklist addition is not saved. Its contacts-history purge is a second,
// unguarded local write that runs before that save is even attempted: the
// sender disappears from the suggestion history for a blacklist entry that
// was never recorded.
func TestSpamBlockAddDryRunDoesNotPurgeContacts(t *testing.T) {
	app.FlagReadOnly, app.FlagDryRun = false, false
	flagBlockTrash, flagBlockPush = false, false
	t.Cleanup(func() {
		app.FlagReadOnly, app.FlagDryRun = false, false
		flagBlockTrash, flagBlockPush = false, false
		cfg_g.ForbidConfigWrites(false)
	})

	cfgDir := t.TempDir()
	accounts := []cfg_acc.AccountConfig{{Name: "a", Type: "gmail", Username: "a@example.com"}}
	data, err := json.Marshal(&cfg_g.FileConfig{Accounts: &accounts})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	purged := 0
	var out, errBuf bytes.Buffer
	session := &Session{
		Config: &cfg_g.Config{
			SelectedAccount: "a",
			Paths:           cfg_g.Paths{ConfigDir: cfgDir, CacheRoot: t.TempDir()},
			Accounts:        accounts,
		},
		Out: &out,
		Err: &errBuf,
		Deps: Deps{Contacts: stubContacts{PurgeFn: func(*cfg_g.Config, string) error {
			purged++
			return nil
		}}},
	}
	// The dry-run save failing is expected and not the assertion: what must
	// not happen is the purge that precedes it.
	_, _ = captureOutput(func() error {
		return InitCLI(session).Execute([]string{"--dry-run", "spam", "block", "add", "spammer@example.com"})
	})
	if purged != 0 {
		t.Errorf("contacts purge ran %d time(s) under --dry-run, before the refused config save; want no local writes at all", purged)
	}
}
