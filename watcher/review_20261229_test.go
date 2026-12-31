package watcher

import (
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

func TestReviewDec29DryWatermark(t *testing.T) {
	root := t.TempDir()
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: root}, DryRun: true, ReadOnly: true}
	acc := cfg_acc.AccountConfig{Name: "demo"}
	deps := Deps{Config: cfg, ClientFor: func(cfg_acc.AccountConfig) (mailclient.Reader, error) {
		return &mailclient.MockMailClient{InboxIDs: []email.ID{"new"}}, nil
	}}
	if err := checkAccount(t.Context(), deps, Options{}, report.Discard(), nil, acc, time.Now); err != nil {
		t.Fatal(err)
	}
	state, err := LoadState(root)
	if err != nil {
		t.Fatal(err)
	}
	if state.Known("demo") {
		t.Fatalf("dry run persisted %v", state.Accounts)
	}
}
