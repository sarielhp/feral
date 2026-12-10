package runner

import (
	"errors"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// `contacts sync <account>` takes the account as a raw positional
// argument. Naming one that does not exist is a wrong command line, and
// cfg_g.Lookup reports it as *cfg_g.UnknownAccountError -- the type main
// classifies (errors.As) as a usage error, listing the accounts that do
// exist. SyncGoogle's hand-rolled findAccount instead returned a plain
// fmt.Errorf, so the failure lost both the type and the available names
// and exits as a runtime failure.
func TestSyncGoogleUnknownAccountError(t *testing.T) {
	cfg := &cfg_g.Config{
		Accounts: []cfg_acc.AccountConfig{{Name: "work", Type: "gmail"}},
	}

	err := (ContactService{}).SyncGoogle(cfg, "missing")
	if err == nil {
		t.Fatal("want an error for an unknown account, got nil")
	}
	var unknown *cfg_g.UnknownAccountError
	if !errors.As(err, &unknown) {
		t.Fatalf("err = %v (%T), want *cfg_g.UnknownAccountError (errors.As)", err, err)
	}
	if unknown.Ident != "missing" || len(unknown.Available) != 1 || unknown.Available[0] != "work" {
		t.Fatalf("unknown account = %+v, want Ident missing with work available", unknown)
	}
}
