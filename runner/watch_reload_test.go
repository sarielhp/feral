package runner

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// A sender whitelisted while a watch runs, or a screener turned off, used to
// count only after the watcher was started again.
func TestAccountReloadSeesAnotherRunsChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	accounts := []cfg_acc.AccountConfig{{Name: "work", Type: "jmap", Screener: true}}
	if err := cfg_g.SaveConfigFile(path, &cfg_g.FileConfig{Accounts: &accounts}); err != nil {
		t.Fatal(err)
	}
	disk := newAccountReload(dir)
	if _, changed, err := disk.changed(); changed || err != nil {
		t.Fatalf("changed = %v, %v before anything changed", changed, err)
	}

	fc, err := cfg_g.LoadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	(*fc.Accounts)[0].Screener = false
	(*fc.Accounts)[0].Whitelist = []string{"new@example.com"}
	if err = cfg_g.SaveConfigFile(path, fc); err != nil {
		t.Fatal(err)
	}
	got, changed, err := disk.changed()
	if err != nil || !changed || got[0].Screener || !slices.Contains(got[0].Whitelist, "new@example.com") {
		t.Errorf("after the change: %+v, %v, %v", got, changed, err)
	}
	if _, changed, _ := disk.changed(); changed {
		t.Error("one change was reported twice")
	}

	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := disk.changed(); changed || err == nil {
		t.Errorf("a damaged file: changed = %v, err = %v; want the error alone", changed, err)
	}
}
