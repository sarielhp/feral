package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

func TestAccountScreenerSetsAndClears(t *testing.T) {
	configDir := t.TempDir()
	configPath := filepath.Join(configDir, "config.json")
	data, err := json.Marshal(cfg_g.FileConfig{Accounts: &[]cfg_acc.AccountConfig{{Name: "relay", Type: "outlook"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(configPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	session := &Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: configDir, CacheRoot: t.TempDir()}}}
	stored := func() bool {
		fc, loadErr := cfg_g.LoadConfigFile(configPath)
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		return (*fc.Accounts)[0].Screener
	}

	if err = InitCLI(session).Execute([]string{"account", "screener", "relay", "yes"}); !errors.Is(err, app.ErrUsage) {
		t.Errorf("yes: want a usage error, got %v", err)
	}
	if stored() {
		t.Error("an invalid value turned the screener on")
	}
	if err = InitCLI(session).Execute([]string{"account", "screener", "relay", "on"}); err != nil {
		t.Fatalf("on: %v", err)
	}
	if !stored() {
		t.Error("on stored false")
	}
	raw, err := os.ReadFile(filepath.Join(cfg_g.AccountDir(configDir, "relay"), "account.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"screener": true`) {
		t.Errorf("account.json lacks the screener setting:\n%s", raw)
	}
	if err = InitCLI(session).Execute([]string{"account", "screener", "nosuch", "off"}); err == nil {
		t.Error("an unknown account was accepted")
	}
	if !stored() {
		t.Error("an unknown account turned the screener off")
	}
	if err = InitCLI(session).Execute([]string{"account", "screener", "relay", "OFF"}); err != nil {
		t.Fatalf("off: %v", err)
	}
	if stored() {
		t.Error("off stored true")
	}
}
