package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/mailclient"
)

type smartTuiCapture struct {
	composeOpts        ComposeOptions
	composeCalls       int
	runPrefix          string
	runCalls           int
	runWithClientCalls int
}

// smartTuiSession is a session with one real account (so onboarding passes),
// a contacts book holding Pankaj One under the alias pankaj, and a TUI stub
// recording what it was asked to open.
func smartTuiSession(t *testing.T) (*Session, *smartTuiCapture) {
	t.Helper()
	config := &cfg_g.Config{
		Paths:           cfg_g.Paths{ConfigDir: t.TempDir(), CacheRoot: t.TempDir()},
		Accounts:        []cfg_acc.AccountConfig{{Name: "test-account", Type: "gmail", Username: "user@example.com", Password: "app-password", ReceivedFolder: "INBOX"}},
		SelectedAccount: "test-account",
	}
	book := &contacts.Book{Contacts: []contacts.Contact{
		{ID: "p1", Name: "Pankaj One", Emails: []string{"p1@x.example"}, Aliases: []string{"pankaj"}},
	}}
	if err := contacts.SaveBook(contacts.DefaultPath(config), book); err != nil {
		t.Fatal(err)
	}
	capture := &smartTuiCapture{}
	session := &Session{
		Config: config,
		Deps: Deps{
			TUI: stubTUI{
				ComposeFn: func(_ *cfg_g.Config, opts ComposeOptions) error {
					capture.composeCalls++
					capture.composeOpts = opts
					return nil
				},
				RunFn: func(_ *cfg_g.Config, prefix string, _ ...string) error {
					capture.runCalls++
					capture.runPrefix = prefix
					return nil
				},
				RunWithClientFn: func(_ *cfg_g.Config, _ mailclient.MailClient, _ string) error {
					capture.runWithClientCalls++
					return nil
				},
			},
			Accounts: stubAccounts{
				OpenMboxFn: func(_ *cfg_g.Config, _ string, _ cachedir.Account) (mailclient.MailClient, error) {
					return &mailclient.MockMailClient{}, nil
				},
			},
		},
	}
	t.Cleanup(func() {
		flagComposeSubject, flagComposeCc, flagComposeBcc = "", "", ""
		flagComposeAttach, flagComposeInclude, flagComposeBody, flagComposeResume = nil, "", "", ""
		flagTuiNoWatch = false
	})
	return session, capture
}

func executeSmartTui(t *testing.T, args ...string) (*smartTuiCapture, error) {
	t.Helper()
	session, capture := smartTuiSession(t)
	err := InitCLI(session).Execute(append([]string{"tui"}, args...))
	return capture, err
}

func TestTuiSmartArgsCompose(t *testing.T) {
	cases := []struct {
		name        string
		prepare     func(t *testing.T, dir string)
		args        []string
		wantTo      []string
		wantFiles   []string
		wantSubject string
	}{
		{name: "recipient only", args: []string{"pankaj"}, wantTo: []string{"Pankaj One <p1@x.example>"}},
		{
			name:      "file and recipient",
			prepare:   func(t *testing.T, dir string) { touch(t, dir, "notes.txt") },
			args:      []string{"notes.txt", "pankaj"},
			wantTo:    []string{"Pankaj One <p1@x.example>"},
			wantFiles: []string{"notes.txt"},
		},
		{
			name:      "file only",
			prepare:   func(t *testing.T, dir string) { touch(t, dir, "notes.txt") },
			args:      []string{"notes.txt"},
			wantFiles: []string{"notes.txt"},
		},
		{name: "subject flag with recipient", args: []string{"pankaj", "-s", "Hi"}, wantTo: []string{"Pankaj One <p1@x.example>"}, wantSubject: "Hi"},
		{name: "write flags alone open compose", args: []string{"-s", "Hi"}, wantSubject: "Hi"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.prepare != nil {
				tc.prepare(t, dir)
			}
			t.Chdir(dir)
			capture, err := executeSmartTui(t, tc.args...)
			if err != nil {
				t.Fatalf("tui %v: %v", tc.args, err)
			}
			if capture.composeCalls != 1 || capture.runCalls != 0 {
				t.Fatalf("compose calls = %d, run calls = %d; want compose once", capture.composeCalls, capture.runCalls)
			}
			if !slices.Equal(capture.composeOpts.To, tc.wantTo) {
				t.Errorf("To = %q, want %q", capture.composeOpts.To, tc.wantTo)
			}
			var wantFiles []string
			for _, name := range tc.wantFiles {
				abs, err := filepath.Abs(name)
				if err != nil {
					t.Fatal(err)
				}
				wantFiles = append(wantFiles, abs)
			}
			if !slices.Equal(capture.composeOpts.Attachments, wantFiles) {
				t.Errorf("Attachments = %q, want %q", capture.composeOpts.Attachments, wantFiles)
			}
			if capture.composeOpts.Subject != tc.wantSubject {
				t.Errorf("Subject = %q, want %q", capture.composeOpts.Subject, tc.wantSubject)
			}
		})
	}
}

func TestTuiSmartArgsErrors(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(t *testing.T, dir string)
		args    []string
		wantErr string
	}{
		{name: "unknown word", args: []string{"zelda"}, wantErr: "\"zelda\" is not an alias, a contact's name or an email address.\nSearch the contacts with: feral contacts lookup zelda"},
		{
			name:    "directory",
			prepare: func(t *testing.T, dir string) { mkdir(t, dir, "somedir") },
			args:    []string{"somedir"}, wantErr: `"somedir" is a directory, not a file to attach`,
		},
		{
			name:    "file that is also an alias",
			prepare: func(t *testing.T, dir string) { touch(t, dir, "pankaj") },
			args:    []string{"pankaj"}, wantErr: `"pankaj" is both a file here and a recipient; write ./pankaj for the file`,
		},
		{name: "folder with recipient", args: []string{"%inbox", "pankaj"}, wantErr: `a %folder opens the TUI on a folder and cannot be combined with recipients or files`},
		{name: "missing path", args: []string{"./x/missing"}, wantErr: `no such file: ./x/missing`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.prepare != nil {
				tc.prepare(t, dir)
			}
			t.Chdir(dir)
			capture, err := executeSmartTui(t, tc.args...)
			if !errors.Is(err, app.ErrUsage) {
				t.Fatalf("tui %v err = %v, want a usage error", tc.args, err)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("err = %v, want it to mention %q", err, tc.wantErr)
			}
			if capture.composeCalls != 0 || capture.runCalls != 0 {
				t.Errorf("TUI started on an error: compose %d, run %d", capture.composeCalls, capture.runCalls)
			}
		})
	}
}

func mkdir(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestTuiPercentFolderStillOpensFolder(t *testing.T) {
	session := setupTestSessionWithLabels(t, []string{"Inbox"})
	var prefix string
	runs := 0
	session.Deps.TUI = stubTUI{
		RunFn: func(_ *cfg_g.Config, p string, _ ...string) error { runs++; prefix = p; return nil },
	}
	if err := InitCLI(session).Execute([]string{"tui", "%inbox"}); err != nil {
		t.Fatal(err)
	}
	if runs != 1 || prefix != "Inbox" {
		t.Errorf("runs = %d prefix = %q, want one run on Inbox", runs, prefix)
	}
}

func TestTuiSingleEmlStillViews(t *testing.T) {
	dir := t.TempDir()
	eml := filepath.Join(dir, "saved.eml")
	if err := os.WriteFile(eml, []byte("Subject: x\n\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	capture, err := executeSmartTui(t, eml)
	if err != nil {
		t.Fatal(err)
	}
	if capture.runWithClientCalls != 1 || capture.composeCalls != 0 || capture.runCalls != 0 {
		t.Errorf("view calls: with client %d, compose %d, run %d; want the .eml view only",
			capture.runWithClientCalls, capture.composeCalls, capture.runCalls)
	}
}

func TestCompleteTuiArgs(t *testing.T) {
	session, _ := smartTuiSession(t)
	dir := t.TempDir()
	touch(t, dir, "notes.txt")
	t.Chdir(dir)
	complete := completeTuiArgs(session)
	if got := complete("%IN"); !slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "%INBOX") }) {
		t.Errorf("completeTuiArgs(%%IN) = %q, want INBOX labels", got)
	}
	if got := complete("pan"); !strings.Contains(strings.Join(got, "\n"), "pankaj\tPankaj One <p1@x.example>") {
		t.Errorf("completeTuiArgs(pan) = %q, want the pankaj recipient", got)
	}
	if got := complete("not"); !slices.Contains(got, "notes.txt") {
		t.Errorf("completeTuiArgs(not) = %q, want the notes.txt file", got)
	}
}
