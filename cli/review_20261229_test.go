package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/outbox"
)

func TestReviewDec29CacheOwner(t *testing.T) {
	root := t.TempDir()
	if err := cfg_g.ValidateAccountName("outbox"); err == nil {
		t.Error("shared cache name accepted")
	}
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: root}, Accounts: []cfg_acc.AccountConfig{{Name: "outbox"}, {Name: "other"}}, SelectedAccount: "outbox"}
	dir := outbox.Dir(root)
	if _, err := outbox.Enqueue(dir, "other", []string{"a@example.com"}, "test", []byte("test")); err != nil {
		t.Fatal(err)
	}
	session := &Session{Config: cfg}
	if err := runCacheReset(session); err == nil {
		t.Error("legacy shared account reset accepted")
	}
	if entries, err := outbox.List(dir); err != nil || len(entries) != 1 {
		t.Fatalf("other account has %d queued messages after reset, err=%v", len(entries), err)
	}
}

func TestReviewDec29ExactFolder(t *testing.T) {
	c := &mailclient.MockMailClient{Labels: []string{"Work", "work"}}
	if f, err := exactFolder(c, "work"); err != nil || f.String() != "work" {
		t.Errorf("work resolved to %q, err=%v", f, err)
	}
	if f, err := exactFolder(c, "WORK"); err == nil {
		t.Errorf("ambiguous WORK resolved to %q", f)
	}
}

func TestReviewDec29MboxSibling(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive")
	if err := os.WriteFile(path+".tmp", []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeMessagesToMbox(path, [][]byte{[]byte("Subject: new\n\ntext\n")}, false); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path + ".tmp"); err != nil || string(b) != "keep" {
		t.Fatalf("unrelated sibling lost, err=%v", err)
	}
}

func TestReviewDec29MboxAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive")
	old := "From a@example.org Wed Sep 02 10:00:00 2026\nSubject: old\n\nfirst"
	if err := os.WriteFile(path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeMessagesToMbox(path, [][]byte{[]byte("Subject: new\n\nsecond\n")}, false); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	list, err := readFromMbox(bytes.NewReader(b))
	if err != nil || len(list) != 2 {
		t.Fatalf("read %d messages, err=%v, contents=%q", len(list), err, b)
	}
}

func TestReviewDec29SearchArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	n, writeErr := writeSearchMbox(cachedir.At(t.TempDir()), path, []email.ID{"missing"})
	b, err := os.ReadFile(path)
	if writeErr == nil || err != nil || string(b) != "keep" {
		t.Fatalf("written=%d, write err=%v, final bytes=%q", n, writeErr, b)
	}
}

func TestReviewDec29AccountRemoval(t *testing.T) {
	cfg_g.ForbidConfigWrites(false)
	s, dir, _, _ := linksSession(t, "")
	s.Deps.Accounts = stubAccounts{TokenPathFn: func(string, cfg_acc.AccountConfig) (string, error) { return "", nil }}
	writeAccountJSON(t, dir, "work", `{"name":"work","type":"jmap","password":"dummy-marker"}`)
	if err := runAccountDelete(s, "work"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(cfg_g.AccountDir(dir, "work"), "account.json")
	data, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	files, err := collectMigrationFiles(dir, s.accounts())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("dummy-marker")) {
		t.Errorf("marker retained after removal, in migration file list=%t", slices.Contains(files, p))
	}
}

func TestReviewDec29ShortPreview(t *testing.T) {
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("preview panic: %v", p)
		}
	}()
	displaySplitDryRun(&bytes.Buffer{}, cachedir.At(t.TempDir()), []email.ID{"x@y"}, nil, "test", "a", "b")
}
