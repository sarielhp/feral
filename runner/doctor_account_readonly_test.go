package runner

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"
)

// doctor proves an account is writable by creating and deleting real server
// objects, bypassing the mail-client decorator. On an account marked
// read-only it must refuse before building any service, like it does under
// the --read-only flag.
func TestDoctorRefusesReadOnlyAccount(t *testing.T) {
	cfgDir := t.TempDir()
	config := &cfg_g.Config{
		SelectedAccount: "work",
		Accounts: []cfg_acc.AccountConfig{
			{Name: "work", Type: "gmail", Username: "w@example.com", ReadOnly: true},
		},
	}
	config.ConfigDir = cfgDir
	config.CacheRoot = t.TempDir()

	err := (MailService{Rep: report.Discard()}).RunBackendTests(config)
	if err == nil {
		t.Fatal("doctor on a read-only account returned nil; want a refusal")
	}
	if !strings.Contains(err.Error(), "read-only") && !strings.Contains(err.Error(), "refusing") {
		t.Errorf("doctor on a read-only account proceeded past the guard (err = %v); want a read-only refusal", err)
	}
}
