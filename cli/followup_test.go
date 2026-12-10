package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/followup"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
)

// followupCommand runs `msg followup` through the real command line
// over a stub service: it returns the runner (global flags given as
// flags, as a run's own setup decides what they mean), the output
// buffer, and pointers to the recorded calls and the recorded due time.
func followupCommand(t *testing.T, cfg *cfg_g.Config, entries ...followup.Entry) (func(args ...string) error, *bytes.Buffer, *[]string, *time.Time) {
	t.Helper()
	t.Cleanup(func() {
		app.FlagReadOnly, app.FlagDryRun = false, false
		cfg_g.ForbidConfigWrites(false)
	})
	out := &bytes.Buffer{}
	calls := &[]string{}
	due := new(time.Time)
	session := &Session{
		Config: cfg,
		Deps: Deps{
			Followup: stubFollowup{entries: entries, calls: calls, due: due},
			Clients: stubClients{ForSelectedFn: func(*cfg_g.Config) (mailclient.MailClient, error) {
				return &mailclient.MockMailClient{}, nil
			}},
		},
	}
	cliApp := InitCLI(session)
	cliApp.Stdout = out
	cliApp.Stderr = &bytes.Buffer{}
	run := func(args ...string) error {
		out.Reset()
		*calls = nil
		app.FlagReadOnly, app.FlagDryRun = false, false
		return cliApp.Execute(append([]string{"msg", "followup"}, args...))
	}
	return run, out, calls, due
}

// --by reaches the service as a future time; a blank, past or missing
// time or ID is a usage error and nothing is recorded.
func TestFollowupByThroughTheCommandLine(t *testing.T) {
	run, out, calls, due := followupCommand(t, &cfg_g.Config{SelectedAccount: "work"})
	before := time.Now()
	if err := run("--by", "+3d", "abc"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(*calls, ",") != "record" || due.Before(before.Add(72*time.Hour)) {
		t.Fatalf("calls %v, due %v; want one record three days on", *calls, *due)
	}
	if !strings.Contains(out.String(), "Reminder set") {
		t.Errorf("output %q", out.String())
	}
	for _, args := range [][]string{
		{"--by", "", "abc"},
		{"--by", "2020-01-01 08:00", "abc"},
		{"--by", "+3d"},
		{"abc"},
		{"--list", "abc"},
		{"--forget"},
	} {
		if err := run(args...); !errors.Is(err, app.ErrUsage) || len(*calls) != 0 {
			t.Errorf("%q: err = %v, calls %v; want a usage error and nothing done", args, err, *calls)
		}
	}
}

func TestFollowupFlagsRefuseAsDocumented(t *testing.T) {
	entry := followup.Entry{Account: "work", ID: "m1", Subject: "Question", Due: time.Now().Add(time.Hour)}
	cases := []struct {
		name      string
		args      []string
		wantCalls string
		wantErr   bool
	}{
		{"read-only records nothing", []string{"--read-only", "--by", "+1d", "abc"}, "", true},
		{"dry-run records nothing", []string{"--dry-run", "--by", "+1d", "abc"}, "", true},
		{"dry-run forgets nothing", []string{"--dry-run", "--forget", "m1"}, "", true},
		{"read-only may forget", []string{"--read-only", "--forget", "m1"}, "forget", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			run, _, calls, _ := followupCommand(t, &cfg_g.Config{SelectedAccount: "work"}, entry)
			err := run(c.args...)
			if c.wantErr && err == nil {
				t.Fatal("want a refusal")
			}
			if !c.wantErr && err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(*calls, ","); got != c.wantCalls {
				t.Errorf("calls = %q; want %q", got, c.wantCalls)
			}
		})
	}
}

func TestFollowupListAndForget(t *testing.T) {
	entries := []followup.Entry{
		{Account: "work", ID: "m1", Subject: "Question", Due: time.Now().Add(-time.Minute)},
		{Account: "home", ID: "m2", Subject: "Later", Due: time.Now().Add(time.Hour)},
	}
	run, out, calls, _ := followupCommand(t, &cfg_g.Config{SelectedAccount: "work"}, entries...)
	for _, args := range [][]string{nil, {"--list"}} {
		if err := run(args...); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "due ") || !strings.Contains(out.String(), "Question") {
			t.Errorf("list %q: output %q", args, out.String())
		}
	}
	if err := run("--forget", "m1"); err != nil || strings.Join(*calls, ",") != "forget" ||
		!strings.Contains(out.String(), "Forgot reminder") {
		t.Errorf("--forget: err = %v, calls %v, output %q", err, *calls, out.String())
	}
	runEmpty, outEmpty, _, _ := followupCommand(t, &cfg_g.Config{})
	if err := runEmpty(); err != nil || !strings.Contains(outEmpty.String(), "Nothing is being followed up") {
		t.Errorf("empty list: err = %v, output %q", err, outEmpty.String())
	}
}

// The account column is fitted in cells: a wide-character account name
// occupies exactly its column and is never cut inside a character.
func TestFollowupListFitsAccountInCells(t *testing.T) {
	account := "日本語アカウント" // 8 wide runes, 16 cells
	entries := []followup.Entry{{Account: account, ID: "m1", Subject: "Question", Due: time.Now().Add(time.Hour)}}
	run, out, _, _ := followupCommand(t, &cfg_g.Config{SelectedAccount: "work"}, entries...)
	if err := run("--list"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), terminal.Fit(account, 12)) {
		t.Errorf("output %q; want the account fitted to 12 cells", out.String())
	}
}
