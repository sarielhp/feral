package cfghandler

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// `config check` prints a user list view's problems as warnings and
// changes nothing: the view stays in the file as written, unknown column
// and all, for the TUI to skip or repair when drawn.
func TestConfigCheckPrintsListViewWarnings(t *testing.T) {
	dir := t.TempDir()
	accounts := []cfg_acc.AccountConfig{{Name: "work", Type: "outlook", Username: "me@example.com",
		SpamFolder: "Junk", ReceivedFolder: "Inbox"}}
	fc := &cfg_g.FileConfig{
		DownloadDir: dir,
		Accounts:    &accounts,
		ListViews: []cfg_g.ListView{{Name: "triage", Columns: []cfg_g.ListViewColumn{
			{Kind: "bogus"}, {Kind: "sender", Width: 99, Form: "wide"},
		}}},
	}
	configPath := filepath.Join(dir, "config.json")
	if err := cfg_g.SaveConfigFile(configPath, fc); err != nil {
		t.Fatal(err)
	}
	before, err := cfg_g.LoadConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	config := &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: dir}}
	var out bytes.Buffer
	_ = PerformConfigValidation(&out, config)
	for _, want := range []string{
		`unknown column kind "bogus"`,
		"sender column width 99 is outside its 8-40",
		`sender column form "wide" is unknown`,
		"no subject column",
	} {
		if !strings.Contains(out.String(), "[WARN]") || !strings.Contains(out.String(), want) {
			t.Errorf("config check output lacks warning %q:\n%s", want, out.String())
		}
	}

	after, err := cfg_g.LoadConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.ListViews) != 1 || len(after.ListViews[0].Columns) != len(before.ListViews[0].Columns) ||
		after.ListViews[0].Columns[0].Kind != "bogus" {
		t.Errorf("config check changed the views: before %+v, after %+v", before.ListViews, after.ListViews)
	}
}
