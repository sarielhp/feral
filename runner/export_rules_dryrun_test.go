package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// --dry-run writes no rules file, and says what it would have written.
func TestExportRulesToFileDryRunWritesNothing(t *testing.T) {
	dir := t.TempDir()
	seed := []byte(`{"accounts":[{"name":"Home","type":"gmail","username":"home@home.example",` +
		`"rules":[{"sender":"alice@example.com","label":"Alice"}]}]}`)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), seed, 0o600); err != nil {
		t.Fatal(err)
	}
	config := &cfg_g.Config{
		SelectedAccount: "Home",
		Accounts:        []cfg_acc.AccountConfig{{Name: "Home", Type: "gmail", Username: "home@home.example"}},
		Paths:           cfg_g.Paths{CacheRoot: t.TempDir(), ConfigDir: dir},
	}
	config.DryRun = true
	rep := &captureReporter{}
	out := filepath.Join(t.TempDir(), "rules.json")
	if err := ExportRulesToFile(rep, config, out); err != nil {
		t.Fatalf("ExportRulesToFile: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("--dry-run wrote %s (stat err %v)", out, err)
	}
	if !strings.Contains(rep.text(), "[DRY-RUN] Would export 1 rule(s)") {
		t.Fatalf("--dry-run did not report what it would export:\n%s", rep.text())
	}
}
