package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
)

func TestResolveSshTarget_ValidTargets(t *testing.T) {
	tests := []struct {
		name     string
		target   string
		expected string
	}{
		{
			name:     "user and hostname",
			target:   "alice@server.example.com",
			expected: "alice@server.example.com",
		},
		{
			name:     "ip address destination",
			target:   "backup@192.168.1.50",
			expected: "backup@192.168.1.50",
		},
		{
			name:     "custom port-style host",
			target:   "deploy@host-01.internal",
			expected: "deploy@host-01.internal",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveSSHTarget(tt.target)
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tt.target, err)
			}
			if got != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, got)
			}
		})
	}
}

func TestResolveSSHTarget_RejectsHyphenAndCommandInjection(t *testing.T) {
	tests := []struct {
		name   string
		target string
	}{
		{
			name:   "leading hyphen flag option",
			target: "-oProxyCommand=touch /tmp/pwned",
		},
		{
			name:   "user with leading hyphen",
			target: "-oProxyCommand=id@attacker.com",
		},
		{
			name:   "host with leading hyphen",
			target: "alice@-oProxyCommand=calc.exe",
		},
		{
			name:   "double dash flag",
			target: "--target=evil.com",
		},
		{
			name:   "semicolon injection",
			target: "alice@server;rm -rf /",
		},
		{
			name:   "backtick command substitution",
			target: "alice@`id`",
		},
		{
			name:   "space separated injection",
			target: "alice@server extra args",
		},
		{
			name:   "pipe injection",
			target: "alice@server|cat",
		},
		{
			name:   "multiple at signs",
			target: "user@host1@host2",
		},
		{
			name:   "empty target",
			target: "   ",
		},
		{
			name:   "empty host with user",
			target: "user@",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveSSHTarget(tt.target)
			if err == nil {
				t.Errorf("expected error for malicious target %q, got nil (result: %q)", tt.target, got)
			}
			if !strings.Contains(err.Error(), "migrate:") {
				t.Errorf("expected error to have migrate prefix, got: %v", err)
			}
		})
	}
}

func TestParseTarget(t *testing.T) {
	u, h := parseTarget("user@host.com")
	if u != "user" || h != "host.com" {
		t.Errorf("unexpected result: user=%q, host=%q", u, h)
	}

	u2, h2 := parseTarget("hostonly.local")
	if u2 != "" || h2 != "hostonly.local" {
		t.Errorf("unexpected result: user=%q, host=%q", u2, h2)
	}
}

// The remote's directory is chosen as cfg_g.ConfigDirIn chooses one locally,
// so a migration never leaves the remote with a feral directory beside a real
// mail_cli one -- which every run there would refuse.
func TestRemoteConfigDirScript(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	home := t.TempDir()
	cfg := filepath.Join(home, ".config")
	answer := func() string {
		cmd := exec.Command(sh, "-c", remoteConfigDirScript)
		cmd.Dir = home
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	if got := answer(); got != ".config/feral" {
		t.Errorf("fresh remote: %q", got)
	}
	if err := os.MkdirAll(filepath.Join(cfg, "mail_cli"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := answer(); got != ".config/mail_cli" {
		t.Errorf("remote with only the old directory: %q", got)
	}
	if err := os.Symlink("mail_cli", filepath.Join(cfg, "feral")); err != nil {
		t.Fatal(err)
	}
	if got := answer(); got != ".config/feral" {
		t.Errorf("remote already migrated: %q", got)
	}
}

// migrate copies what a machine needs to run as this one: config.json, each
// account's own directory, the contacts, the OAuth app and every token --
// Outlook's included -- and nothing else.
func TestCollectMigrationFiles(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"config.json":                  `{"accounts":[{"name":"gmail","type":"gmail"},{"name":"work","type":"outlook"}]}`,
		"contacts.json":                `{}`,
		"credentials.json":             `{}`,
		"token_gmail.json":             `{}`,
		"outlook_token_work_1a2b.json": `{}`,
		"accounts/work/account.json":   `{"name":"work","type":"outlook"}`,
		"accounts/gone/account.json":   `{"name":"gone","password":"never-copy"}`,
		"token_gone.json":              `{}`,
		"token_gmail.json.prev":        `{}`,
		"accounts/work/rules.json":     `[]`,
		"accounts/work/signature.txt":  "sig",
		"logs/feral.log":               "not copied",
		"trained_uids.json":            "not copied",
	})
	ops := stubAccounts{TokenFilesFn: func(dir string, acc cfg_acc.AccountConfig) []string {
		name := map[string]string{"gmail": "token_gmail.json", "work": "outlook_token_work_1a2b.json"}[acc.Name]
		path := filepath.Join(dir, name)
		return []string{path, path + setAsideSuffix}
	}}
	files, err := collectMigrationFiles(dir, ops)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		rel, _ := filepath.Rel(dir, f)
		got = append(got, filepath.ToSlash(rel))
	}
	slices.Sort(got)
	want := []string{"accounts/work/account.json", "accounts/work/rules.json", "accounts/work/signature.txt",
		"config.json", "contacts.json", "credentials.json", "outlook_token_work_1a2b.json", "token_gmail.json"}
	if !slices.Equal(got, want) {
		t.Errorf("collected %v\nwant      %v", got, want)
	}
}
