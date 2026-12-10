package runner

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"
)

// The message is in work's cache, but building work's client fails (here:
// an account type this build does not know). That failure must be
// reported as what it is, not swallowed into "message not found in
// configured accounts" for a message the cache demonstrably holds.
func TestFindMessageAcrossAccountsReportsClientBuildFailure(t *testing.T) {
	root := t.TempDir()
	raw := []byte("From: Alice <alice@example.com>\r\nSubject: Held\r\n\r\nbody\r\n")
	setupTestCachedMessage(t, root, "work", "msg001", raw)

	cfg := &cfg_g.Config{
		Paths:           cfg_g.Paths{ConfigDir: root, CacheRoot: root},
		Accounts:        []cfg_acc.AccountConfig{{Name: "work", Username: "user@work.example", Type: "bogus-type"}},
		SelectedAccount: "work",
	}

	_, _, _, _, _, err := findMessageAcrossAccounts(cfg, "", "msg001", report.Discard())
	if err == nil {
		t.Fatal("want an error, got nil")
	}
	if strings.Contains(err.Error(), "not found in configured accounts") {
		t.Fatalf("a client build failure for the holding account was reported as not found: %v", err)
	}
	if !strings.Contains(err.Error(), "bogus-type") {
		t.Fatalf("err = %v, want it to name the client build failure (bogus-type)", err)
	}
}
