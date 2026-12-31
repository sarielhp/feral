package mailops_test

import (
	"errors"
	"os"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailops"
	"github.com/sarielhp/feral/outlookids"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/watcher"
)

func TestOutlookTranslatorLeavesLegacyCacheUntilLocked(t *testing.T) {
	root := t.TempDir()
	acc := cfg_acc.AccountConfig{Name: "corp.com", Type: "outlook"}
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: root, ConfigDir: t.TempDir()}, Accounts: []cfg_acc.AccountConfig{acc}}
	legacy := cachedir.ForAccount(root, "corp_com")
	if err := os.MkdirAll(legacy.Path(), 0700); err != nil {
		t.Fatal(err)
	}
	release, err := watcher.HoldWatchLock(root)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := mailops.OutlookIDTranslator(acc, cfg, report.Discard())
	if err != nil {
		release()
		t.Fatal(err)
	}
	opts := outlookids.Options{Account: ids.Account, LegacyAccount: ids.LegacyAccount, CacheRoot: root, AccountName: acc.Name}
	_, err = outlookids.Migrate(t.Context(), opts)
	release()
	if !errors.Is(err, watcher.ErrAlreadyWatching) {
		t.Fatalf("migration lock: %v", err)
	}
	if _, err := os.Stat(legacy.Path()); err != nil {
		t.Fatalf("legacy cache moved before coordination: %v", err)
	}
	newer := meta.Manifest{Version: meta.CurrentVersion + 1, Backend: "outlook", IDScheme: meta.SchemeGraphDefault}
	if err := meta.Write(legacy, newer); err != nil {
		t.Fatal(err)
	}
	if _, err := outlookids.Migrate(t.Context(), opts); err == nil {
		t.Fatal("adopted an unsupported legacy cache")
	}
	if _, err := os.Stat(legacy.Path()); err != nil {
		t.Fatalf("legacy cache moved before validation: %v", err)
	}
	newer.Version = meta.CurrentVersion
	if err := meta.Write(legacy, newer); err != nil {
		t.Fatal(err)
	}
	if _, err := outlookids.Migrate(t.Context(), opts); err != nil {
		t.Fatal(err)
	}
	if !meta.ImmutableIDs(ids.Account) {
		t.Fatal("valid legacy cache was not migrated")
	}
}
