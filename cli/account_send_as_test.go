package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_g"
)

// `account send-as add` carries its flags to the service, and refuses
// under --read-only and --dry-run before the service is reached.
func TestAccountSendAsAddCommand(t *testing.T) {
	defer func() { flagSendAsName, flagSendAsWait, flagSendAsRecheck = "", 0, false }()

	var got *SendAsAddOptions
	session := &Session{
		Config: &cfg_g.Config{SelectedAccount: "work"},
		Deps: Deps{SendAs: stubSendAs{AddFn: func(_ *cfg_g.Config, opts SendAsAddOptions) error {
			got = &opts
			return nil
		}}},
	}
	app := InitCLI(session)
	app.Stdout = &bytes.Buffer{}
	app.Stderr = &bytes.Buffer{}
	err := app.Execute([]string{"account", "send-as", "add", "alias@example.com", "--name", "Alias", "--wait", "90s", "--recheck"})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Address != "alias@example.com" || got.Name != "Alias" || got.Wait != 90*time.Second || !got.Recheck {
		t.Fatalf("service got %+v, want the address, name, wait and recheck from the command line", got)
	}
}

// Under --read-only or --dry-run, add is refused here and the service —
// which would send mail and write config — is never reached.
func TestAccountSendAsAddRefusedModes(t *testing.T) {
	defer func() { flagSendAsName, flagSendAsWait, flagSendAsRecheck = "", 0, false }()
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"read-only", []string{"account", "send-as", "add", "alias@example.com"}, "--read-only"},
		{"dry-run", []string{"--dry-run", "account", "send-as", "add", "alias@example.com"}, "--dry-run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			config := &cfg_g.Config{SelectedAccount: "work"}
			if tc.name == "read-only" {
				config.ReadOnly = true
			}
			session := &Session{Config: config, Deps: Deps{SendAs: stubSendAs{
				AddFn: func(*cfg_g.Config, SendAsAddOptions) error { called = true; return nil },
			}}}
			app := InitCLI(session)
			app.Stdout = &bytes.Buffer{}
			app.Stderr = &bytes.Buffer{}
			err := app.Execute(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want a %s refusal", err, tc.want)
			}
			if called {
				t.Error("the service was reached under a refusing mode")
			}
		})
	}
}

// `send-as rm` is refused under --dry-run and allowed under --read-only,
// like `account display-name`; `send-as list` reaches the service.
func TestAccountSendAsRmModesAndList(t *testing.T) {
	defer func() { flagSendAsName, flagSendAsWait, flagSendAsRecheck = "", 0, false }()
	var removed string
	listed := false
	newSession := func(config *cfg_g.Config) *Session {
		return &Session{Config: config, Deps: Deps{SendAs: stubSendAs{
			RemoveFn: func(_ *cfg_g.Config, addr string) error { removed = addr; return nil },
			ListFn:   func(*cfg_g.Config) error { listed = true; return nil },
		}}}
	}
	run := func(session *Session, args ...string) error {
		app := InitCLI(session)
		app.Stdout = &bytes.Buffer{}
		app.Stderr = &bytes.Buffer{}
		return app.Execute(args)
	}

	dry := newSession(&cfg_g.Config{SelectedAccount: "work"})
	if err := run(dry, "--dry-run", "account", "send-as", "rm", "alias@example.com"); err == nil || !strings.Contains(err.Error(), "--dry-run") {
		t.Fatalf("rm under --dry-run err = %v, want a refusal", err)
	}
	if removed != "" {
		t.Errorf("rm reached the service under --dry-run (%q)", removed)
	}

	ro := newSession(&cfg_g.Config{SelectedAccount: "work", ReadOnly: true})
	if err := run(ro, "account", "send-as", "rm", "alias@example.com"); err != nil {
		t.Fatal(err)
	}
	if removed != "alias@example.com" {
		t.Errorf("rm under --read-only removed %q, want alias@example.com reached the service", removed)
	}

	if err := run(ro, "account", "send-as", "list"); err != nil {
		t.Fatal(err)
	}
	if !listed {
		t.Error("list did not reach the service")
	}
}

// `account send-as import` reaches the service with the session config.
func TestAccountSendAsImportCommand(t *testing.T) {
	called := false
	var gotConfig *cfg_g.Config
	config := &cfg_g.Config{SelectedAccount: "work"}
	session := &Session{
		Config: config,
		Deps: Deps{SendAs: stubSendAs{ImportFn: func(c *cfg_g.Config) error {
			called = true
			gotConfig = c
			return nil
		}}},
	}
	app := InitCLI(session)
	app.Stdout = &bytes.Buffer{}
	app.Stderr = &bytes.Buffer{}
	if err := app.Execute([]string{"account", "send-as", "import"}); err != nil {
		t.Fatal(err)
	}
	if !called || gotConfig != config {
		t.Fatalf("import reached the service = %v with config %p, want the call with the session config %p", called, gotConfig, config)
	}
}

// `account send-as test` carries --to, --wait, --keep and any addresses
// to the service as SendAsTestOptions.
func TestAccountSendAsTestCommand(t *testing.T) {
	defer func() { flagSendAsTrialTo, flagSendAsTrialWait, flagSendAsTrialKeep = "", 0, false }()

	var got *SendAsTestOptions
	session := &Session{
		Config: &cfg_g.Config{SelectedAccount: "work"},
		Deps: Deps{SendAs: stubSendAs{TestFn: func(_ *cfg_g.Config, opts SendAsTestOptions) error {
			got = &opts
			return nil
		}}},
	}
	app := InitCLI(session)
	app.Stdout = &bytes.Buffer{}
	app.Stderr = &bytes.Buffer{}
	err := app.Execute([]string{"account", "send-as", "test", "--to", "testbox", "alias@example.com", "--wait", "90s", "--keep"})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.To != "testbox" || got.Wait != 90*time.Second || !got.Keep {
		t.Fatalf("service got %+v, want the --to, --wait and --keep from the command line", got)
	}
	if len(got.Addresses) != 1 || got.Addresses[0] != "alias@example.com" {
		t.Fatalf("service got addresses %v, want [alias@example.com]", got.Addresses)
	}
}

// --from on msg send and msg reply reaches the service as the chosen From.
func TestSendAndReplyFromFlagsReachService(t *testing.T) {
	defer func() { flagSendFrom, flagReplyFrom = "", "" }()
	var sent *SendOptions
	var replied *ReplyOptions
	session := &Session{
		Config: &cfg_g.Config{SelectedAccount: "work"},
		Deps: Deps{Send: stubSend{SendFn: func(_ *cfg_g.Config, opts SendOptions) error {
			sent = &opts
			return nil
		}, ReplyFn: func(_ *cfg_g.Config, opts ReplyOptions) error {
			replied = &opts
			return nil
		}}},
	}
	app := InitCLI(session)
	app.Stdout = &bytes.Buffer{}
	app.Stderr = &bytes.Buffer{}
	if err := app.Execute([]string{"msg", "send", "--from", "alias@example.com", "-s", "S", "--body", "b", "to@example.com"}); err != nil {
		t.Fatal(err)
	}
	if sent == nil || sent.From != "alias@example.com" {
		t.Fatalf("send opts = %+v, want From alias@example.com", sent)
	}
	if err := app.Execute([]string{"msg", "reply", "--from", "alias@example.com", "--headless", "--body", "hi", "abc123"}); err != nil {
		t.Fatal(err)
	}
	if replied == nil || replied.From != "alias@example.com" {
		t.Fatalf("reply opts = %+v, want From alias@example.com", replied)
	}
}
