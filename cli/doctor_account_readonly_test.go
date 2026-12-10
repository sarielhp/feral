package cli

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// doctor is not a read: it creates a label, inserts a message, moves it and
// deletes both against the real account, and is refused under --read-only
// and --dry-run because the read-only decorator never sees the client it
// builds for itself. The one refusal now lives in gmail's doctorRefusal
// (covered in backend/gmail and runner), so the cli layer delegates to
// RunBackendTests and surfaces its refusal; the stub stands in for that
// layer and returns the refusal it makes in production.
func TestDoctorSurfacesBackendRefusalOnReadOnlyAccount(t *testing.T) {
	app.FlagReadOnly, app.FlagDryRun = false, false
	t.Cleanup(func() { app.FlagReadOnly, app.FlagDryRun = false, false })

	called := false
	var out, errBuf bytes.Buffer
	accounts := []cfg_acc.AccountConfig{{Name: "a", Type: "gmail", Username: "a@example.com", ReadOnly: true}}
	session := &Session{
		// No global --read-only/--dry-run: only the account is read-only.
		Config: &cfg_g.Config{SelectedAccount: "a", Accounts: accounts},
		Out:    &out,
		Err:    &errBuf,
		Deps: Deps{Mail: stubMail{RunBackendTestsFn: func(*cfg_g.Config) error {
			called = true
			return fmt.Errorf("refusing to run the diagnostic on account %q (read-only): it mutates the account by design", "a")
		}}},
	}
	_, err := captureOutput(func() error { return InitCLI(session).Execute([]string{"utils", "doctor"}) })
	if !called {
		t.Fatalf("doctor did not delegate to RunBackendTests, where the refusal now lives (err=%v)", err)
	}
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("doctor on a read-only account: err = %v, want the backend read-only refusal surfaced", err)
	}
}
