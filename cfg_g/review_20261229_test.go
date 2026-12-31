package cfg_g

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
)

func TestReviewDec29FirstSyncIdentity(t *testing.T) {
	shared := t.TempDir()
	machine := func(user, sender string) syncMachine {
		m := syncMachine{t: t, dir: t.TempDir()}
		accounts := []cfg_acc.AccountConfig{{Name: "work", Type: "jmap", Username: user, Whitelist: []string{sender}}}
		mustSave(t, filepath.Join(m.dir, "config.json"), &FileConfig{Accounts: &accounts})
		return m
	}
	a := machine("a@example.org", "first@example.org")
	b := machine("b@example.org", "second@example.org")
	a.sync(shared, SyncOptions{})
	rep := b.sync(shared, SyncOptions{})
	got := account(t, mustLoad(t, filepath.Join(b.dir, "config.json")), "work")
	if !slices.Equal(got.Whitelist, []string{"second@example.org"}) {
		t.Errorf("different users merged: username=%q whitelist=%v skipped=%v conflicts=%v", got.Username, got.Whitelist, rep.Skipped, rep.Conflicts)
	}
}

func TestReviewDec29NullSync(t *testing.T) {
	for _, doc := range []string{"null", "{}", `{"accounts":[null]}`, `{"accounts":[`, `{"format":1,"limit":50,"accounts":null}`} {
		_, b, shared := twoMachines(t)
		before := accountsOf(b.doc("config.json"))
		base := filepath.Join(b.dir, SyncBaseDir, "config.json")
		baseline, err := os.ReadFile(base)
		if err != nil {
			t.Fatal(err)
		}
		if writeErr := os.WriteFile(filepath.Join(shared, "config.json"), []byte(doc), 0600); writeErr != nil {
			t.Fatal(writeErr)
		}
		_, err = SyncConfig(b.dir, shared, SyncOptions{})
		after := accountsOf(b.doc("config.json"))
		if err == nil || !slices.Equal(before, after) {
			t.Errorf("doc=%q err=%v before=%v after=%v", doc, err, before, after)
		}
		if data, err := os.ReadFile(base); err != nil || !slices.Equal(data, baseline) {
			t.Fatalf("bad input changed baseline: %v", err)
		}
		if err := os.WriteFile(filepath.Join(shared, "config.json"), baseline, 0600); err != nil {
			t.Fatal(err)
		}
		b.sync(shared, SyncOptions{})
	}
}

func TestReviewDec29SaveDuringRename(t *testing.T) {
	p := twoRunsFixture(t)
	dir := filepath.Dir(p)
	stale := mustLoad(t, p)
	old, next := AccountDir(dir, "work"), AccountDir(dir, "office")
	if err := BeginRename(dir, "work", "office"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old, next); err != nil {
		t.Fatal(err)
	}
	account(t, stale, "work").Blacklist = []string{"late@example.org"}
	saveErr := SaveConfigFile(p, stale)
	_, statErr := os.Stat(old)
	if saveErr != nil && os.IsNotExist(statErr) {
		return
	}
	if err := CommitAccountRename(p, "work", "office"); err != nil {
		t.Fatal(err)
	}
	if err := EndRename(dir); err != nil {
		t.Fatal(err)
	}
	got := account(t, mustLoad(t, p), "office")
	if !os.IsNotExist(statErr) || (saveErr == nil && !slices.Contains(got.Blacklist, "late@example.org")) {
		t.Errorf("save=%v old directory recreated=%t office blacklist=%v", saveErr, statErr == nil, got.Blacklist)
	}
}

func TestReviewDec29LegacyOwner(t *testing.T) {
	dir := t.TempDir()
	owner := &cfg_acc.AccountConfig{Name: "corp_com", Type: "jmap", Username: "owner@example.org"}
	if err := saveAccountToDisk(dir, owner); err != nil {
		t.Fatal(err)
	}
	other := &cfg_acc.AccountConfig{Name: "corp.com", Type: "jmap"}
	if err := loadAccountFromDisk(dir, other, nil); err != nil {
		return
	}
	if other.Username == owner.Username {
		t.Fatalf("%q adopted the settings of %q", other.Name, owner.Name)
	}
}

func TestReviewDec29EndpointPair(t *testing.T) {
	a, b, shared := twoMachines(t)
	b.edit("config.json", func(d map[string]any) {
		d["llm"] = map[string]any{"endpoint": "https://old.example.org", "api_key": "dummy"}
	})
	b.sync(shared, SyncOptions{})
	a.sync(shared, SyncOptions{})
	a.edit("config.json", func(d map[string]any) {
		d["llm"] = map[string]any{"endpoint": "https://new.example.org"}
	})
	a.sync(shared, SyncOptions{})
	b.sync(shared, SyncOptions{})
	llm, _ := b.doc("config.json")["llm"].(map[string]any)
	if llm["endpoint"] != "https://old.example.org" || llm["api_key"] != "dummy" {
		t.Fatal("sync changed the local service or credential")
	}
}

func TestReviewDec29LegacyOwnershipBothOrders(t *testing.T) {
	for _, names := range [][]string{{"corp_com", "corp.com"}, {"corp.com", "corp_com"}} {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.json")
		accounts := []cfg_acc.AccountConfig{{Name: names[0], Type: "gmail"}, {Name: names[1], Type: "gmail"}}
		writeJSON(t, path, &FileConfig{Accounts: &accounts})
		owner := filepath.Join(AccountDir(dir, "corp_com"), "account.json")
		writeJSON(t, owner, map[string]string{"name": "corp.com"})
		if _, err := loadFile(path, true); err == nil {
			t.Fatalf("ambiguous ownership %v accepted", names)
		}
		if _, err := os.Stat(owner); err != nil {
			t.Fatalf("moved settings before establishing ownership: %v", err)
		}
	}
}

func TestReviewDec29LocalServiceURLs(t *testing.T) {
	a, b, shared := twoMachines(t)
	const accountFile = "accounts/work/account.json"
	for _, m := range []syncMachine{a, b} {
		m.edit(accountFile, func(doc map[string]any) {
			doc["jmap_session_url"] = "https://service.example.org/" + filepath.Base(m.dir)
			doc["imap_host"] = filepath.Base(m.dir) + ".example.org"
			doc["password"] = "dummy"
		})
	}
	before := b.doc(accountFile)
	a.sync(shared, SyncOptions{})
	b.sync(shared, SyncOptions{})
	for _, key := range []string{"jmap_session_url", "imap_host", "password"} {
		if _, exported := readDoc(t, filepath.Join(shared, accountFile))[key]; exported {
			t.Errorf("%s was exported", key)
		}
		if b.doc(accountFile)[key] != before[key] {
			t.Errorf("sync changed local %s", key)
		}
	}
}
