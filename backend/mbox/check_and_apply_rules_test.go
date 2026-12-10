package mbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// CheckAndApplyRules returns the IDs that remain in the source folder after
// rules have been applied: every other backend returns the unmatched (and
// unmoved) IDs, the read-only decorator returns its input unchanged, and
// scan derives "moved by rules" as everything the return value dropped.
// An mbox file has one folder and no rules applied here move anything, so
// every ID remains: returning none records all of them as moved away from
// INBOX while the file still holds them there.
func TestCheckAndApplyRulesReturnsRemaining(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "box.mbox")
	content := "From s@example.com Wed Sep 02 10:00:00 2026\n" +
		"From: S <s@example.com>\nSubject: one\nMessage-ID: <1@example.com>\n\nBODYONE\n\n" +
		"From s@example.com Wed Sep 02 10:00:00 2026\n" +
		"From: S <s@example.com>\nSubject: two\nMessage-ID: <2@example.com>\n\nBODYTWO\n\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	acct := cachedir.At(filepath.Join(dir, "cache"))
	cfg := &cfg_g.Config{AccountCache: acct}
	client := NewClient(cfg_acc.AccountConfig{Name: "m", Type: "mbox"}, cfg, path)

	ids, err := client.FetchAndDownloadEmails(label.FromServer("INBOX"), "")
	if err != nil {
		t.Fatalf("FetchAndDownloadEmails: %v", err)
	}
	if !slices.Equal(ids, []email.ID{"1@example.com", "2@example.com"}) {
		t.Fatalf("fetched ids = %v, want [1@example.com 2@example.com]", ids)
	}

	remaining, err := client.CheckAndApplyRules(ids, label.FromServer("INBOX"), "")
	if err != nil {
		t.Fatalf("CheckAndApplyRules: %v", err)
	}
	if !slices.Equal(remaining, ids) {
		t.Fatalf("CheckAndApplyRules remaining = %v, want %v: no message was moved by a rule, so none may be reported as gone from INBOX", remaining, ids)
	}

	indexed, err := folderindex.IDs(acct, "INBOX")
	if err != nil {
		t.Fatalf("folderindex.IDs: %v", err)
	}
	if !slices.Equal(indexed, ids) {
		t.Fatalf("INBOX index = %v, want %v (the file still holds both messages there)", indexed, ids)
	}
}
