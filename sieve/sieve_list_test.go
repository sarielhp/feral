package sieve

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

type bufferReporter struct{ text strings.Builder }

func (r *bufferReporter) Infof(f string, a ...any)    { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Successf(f string, a ...any) { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Warnf(f string, a ...any)    { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Errorf(f string, a ...any)   { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Printf(f string, a ...any)   { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Progress(int, int, string)   {}

// A list rule makes no Sieve entry — it has no sender or subject to match in
// the script, and feral applies it itself — and is never mistaken for a
// sender rule with an empty sender.
func TestGenerateSieveScriptSkipsListRules(t *testing.T) {
	script := generateSieveScript([]cfg_acc.Rule{
		{List: "dev.lists.example.org", Label: "Lists/Dev"},
		{Sender: "alice@example.com", Label: "Alice"},
	})
	if strings.Contains(script, "dev.lists.example.org") || strings.Contains(script, "Lists/Dev") {
		t.Fatalf("script holds the list rule:\n%s", script)
	}
	if !strings.Contains(script, "alice@example.com") {
		t.Fatalf("script lost the sender rule:\n%s", script)
	}
}

// listRulesConfig is an account with two list rules and one sender rule.
func listRulesConfig(t *testing.T) *cfg_g.Config {
	t.Helper()
	cfg_g.ForbidConfigWrites(false)
	t.Cleanup(func() { cfg_g.ForbidConfigWrites(false) })
	dir := t.TempDir()
	seed := []byte(`{"accounts":[{"name":"Home","type":"gmail","username":"home@home.example",` +
		`"rules":[{"list":"dev.lists.example.org","label":"Lists/Dev"},` +
		`{"list":"ops.lists.example.org","label":"Lists/Ops"},` +
		`{"sender":"alice@example.com","label":"Alice"}]}]}`)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), seed, 0o600); err != nil {
		t.Fatal(err)
	}
	config := &cfg_g.Config{
		SelectedAccount: "Home",
		Accounts:        []cfg_acc.AccountConfig{{Name: "Home", Type: "gmail", Username: "home@home.example"}},
		Paths:           cfg_g.Paths{CacheRoot: t.TempDir(), ConfigDir: dir},
	}
	return config
}

func TestExportScriptReportsSkippedListRulesOnce(t *testing.T) {
	config := listRulesConfig(t)
	rep := &bufferReporter{}
	out := filepath.Join(t.TempDir(), "rules.sieve")
	if err := ExportScript(rep, config, out); err != nil {
		t.Fatalf("ExportScript: %v", err)
	}
	script, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(script), "dev.lists.example.org") {
		t.Fatalf("written script holds a list rule:\n%s", script)
	}
	if n := strings.Count(rep.text.String(), "list rules are applied by feral, not exported to the server"); n != 1 {
		t.Fatalf("list-skip note reported %d times:\n%s", n, rep.text.String())
	}
}

// --dry-run writes no script, and says what it would have written.
func TestExportScriptDryRunWritesNothing(t *testing.T) {
	config := listRulesConfig(t)
	config.DryRun = true
	rep := &bufferReporter{}
	out := filepath.Join(t.TempDir(), "rules.sieve")
	if err := ExportScript(rep, config, out); err != nil {
		t.Fatalf("ExportScript: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("--dry-run wrote %s (stat err %v)", out, err)
	}
	if !strings.Contains(rep.text.String(), "[DRY-RUN] Would write") {
		t.Fatalf("--dry-run did not report what it would write:\n%s", rep.text.String())
	}
}
