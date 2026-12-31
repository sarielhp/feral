package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/outbox"
)

func TestRemovedAccountReusedName(t *testing.T) {
	cfg_g.ForbidConfigWrites(false)
	session, dir, _, _ := linksSession(t, `, "links":{"go-work":{"account":"work"}}`)
	session.Config.CacheRoot = t.TempDir()
	current := filepath.Join(dir, "token_work.json")
	legacy := filepath.Join(dir, "token_old.json")
	paths := []string{current, current + setAsideSuffix, legacy, legacy + setAsideSuffix}
	session.Deps.Accounts = stubAccounts{TokenFilesFn: func(_ string, acc cfg_acc.AccountConfig) []string {
		if acc.Name == "work" {
			return paths
		}
		return nil
	}}
	for _, path := range paths {
		if err := os.WriteFile(path, []byte("marker"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	queue := outbox.Dir(session.Config.CacheRoot)
	if _, err := outbox.Enqueue(queue, "work", nil, "subject", []byte("body")); err != nil {
		t.Fatal(err)
	}
	if err := runAccountDelete(session, "work"); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("credential remains at %q", path)
		}
	}
	if items, err := outbox.List(queue); err != nil || len(items) != 1 || !items[0].Held {
		t.Fatalf("queued mail was not held: %v, %v", items, err)
	}
	links, _, err := cfg_g.ReadLinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{Accounts: []cfg_acc.AccountConfig{{Name: "work"}}, LinksDeclared: true, Links: links}
	if err := refuseStrayAccountName(cfg, "go-work"); err == nil {
		t.Fatal("disabled link selected a newly added account")
	}
}

func TestStoredLinkCannotSelectBackend(t *testing.T) {
	cfg := &cfg_g.Config{
		Accounts:      []cfg_acc.AccountConfig{{Name: "personal", Type: "gmail", DisplayName: "Old", Aliases: []string{"alias"}}},
		LinksDeclared: true,
	}
	for _, name := range []string{"gmail", "Old", "alias"} {
		cfg.Links = map[string]cfg_g.Link{"launch": {Account: name}}
		if err := refuseStrayAccountName(cfg, "launch"); err == nil {
			t.Errorf("link selected %q", name)
		}
	}
}

func TestTokenRecoveryPrioritizesSetAside(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "current")
	legacy := filepath.Join(dir, "legacy")
	for path, value := range map[string]string{current + setAsideSuffix: "own", legacy: "other"} {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := restoreLegacyToken(current, []string{current, legacy}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(current); !os.IsNotExist(err) {
		t.Error("a legacy token took over during sign-in")
	}
	settleSetAsideToken(current)
	if data, err := os.ReadFile(current); err != nil || string(data) != "own" {
		t.Fatalf("set-aside credential was lost: %v", err)
	}
}
