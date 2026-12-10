package runner

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"
)

// --dry-run promises no writes at all, and syncing contacts writes the
// contacts book after fetching. Under --dry-run it must refuse before any
// fetch or save.
func TestContactService_SyncGoogleDryRunRefuses(t *testing.T) {
	cfg := &cfg_g.Config{
		ReadOnly: true,
		DryRun:   true,
		Accounts: []cfg_acc.AccountConfig{{Name: "work", Type: "gmail", Username: "w@example.com"}},
	}
	cfg.ConfigDir = t.TempDir()
	cfg.CacheRoot = t.TempDir()

	err := (ContactService{Rep: report.Discard()}).SyncGoogle(cfg, "work")
	if err == nil {
		t.Fatal("dry-run contacts sync returned nil; want a refusal before fetching")
	}
	if !strings.Contains(err.Error(), "dry-run") && !strings.Contains(err.Error(), "refused") {
		t.Errorf("dry-run contacts sync proceeded past the start (err = %v); want a dry-run refusal", err)
	}
}
