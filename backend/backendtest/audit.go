package backendtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
)

// politicalMail is fundraising mail that acting on answers in every way there
// is: its sender may be blacklisted, and it can be opted out of by a mail,
// which needs no network but the backend's own.
const politicalMail = "From: Campaign <ask@campaign.example>\r\nTo: me@home.example\r\nSubject: Final notice\r\n" +
	"List-Unsubscribe: <mailto:leave@campaign.example?subject=remove>\r\nMessage-ID: <p1@campaign.example>\r\n" +
	"Date: Mon, 23 Nov 2026 10:00:00 +0000\r\nContent-Type: text/plain\r\n\r\nPaid for by Campaign. Contributions are not tax deductible.\r\n"

// AuditConfig is a configuration with every setting on that lets a sweep act,
// and an account whose cache holds political mail under each of ids.
func AuditConfig(t *testing.T, backend string, ids ...email.ID) *cfg_g.Config {
	t.Helper()
	config := &cfg_g.Config{
		Paths: cfg_g.Paths{ConfigDir: t.TempDir()}, SelectedAccount: "test", AccountCache: cachedir.At(t.TempDir()),
		Policy: cfg_g.Policy{AutoUnsubscribe: true, Limit: 10},
	}
	_, path, err := cfg_g.ResolveConfigPath(config)
	if err != nil {
		t.Fatal(err)
	}
	accounts := []cfg_acc.AccountConfig{{Name: "test", Type: backend}}
	if err := cfg_g.SaveConfigFile(path, &cfg_g.FileConfig{Accounts: &accounts}); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := msg.Store(config.AccountCache, id, []byte(politicalMail), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	return config
}

// AuditMustNotAct runs a political-spam report as an audit and then as a sweep.
// The audit may send no request that changed counts and may write nothing in
// the configuration directory; the sweep must do both, or the audit had nothing
// to refrain from.
func AuditMustNotAct(t *testing.T, config *cfg_g.Config, report func(act bool) error, changed func() int) {
	t.Helper()
	before := treeContents(t, config.ConfigDir)
	if err := report(false); err != nil {
		t.Fatalf("audit: %v", err)
	}
	if n := changed(); n != 0 {
		t.Errorf("the audit sent %d request(s) that change something", n)
	}
	if after := treeContents(t, config.ConfigDir); after != before {
		t.Errorf("the audit wrote in the configuration directory:\n%s\nit held:\n%s", after, before)
	}
	if err := report(true); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	after := treeContents(t, config.ConfigDir)
	blacklisted := strings.Contains(after, `"sender": "ask@campaign.example"`)
	optedOut := strings.Contains(after, "mailto:leave@campaign.example")
	if changed() == 0 || !blacklisted || !optedOut {
		t.Errorf("the sweep sent %d changes and left the configuration\n%s\nso the audit was shown nothing to act on", changed(), after)
	}
}

func treeContents(t *testing.T, root string) string {
	t.Helper()
	var sb strings.Builder
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, ".lock") {
			return err
		}
		b, err := os.ReadFile(path)
		sb.WriteString(path + ":\n" + string(b) + "\n")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return sb.String()
}
