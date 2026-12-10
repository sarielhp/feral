package runner

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sarielhp/feral/bogofiltertest"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/report"
)

// Marking a message spam on a per-account read-only account: the move to
// Spam is only simulated, so nothing local may record the mark -- no
// bogofilter training, no spam override, and the cached copy/index must
// stay where the server still has the message.
func TestSpamMarkOnReadOnlyAccountRecordsNothing(t *testing.T) {
	learn := bogofiltertest.InstallLearning(t)
	root := t.TempDir()
	cfgDir := t.TempDir()
	mboxPath := filepath.Join(t.TempDir(), "acc.mbox")
	if err := os.WriteFile(mboxPath, []byte("From sender@example.com Thu Jan  1 00:00:00 2026\nSubject: x\n\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	acc := cfg_acc.AccountConfig{Name: "acc", Type: "mbox", Path: mboxPath, ReadOnly: true}
	config := &cfg_g.Config{
		SelectedAccount: "acc",
		Accounts:        []cfg_acc.AccountConfig{acc},
	}
	config.CacheRoot = root
	config.ConfigDir = cfgDir
	config.SpamFolder = "Spam"
	account := cachedir.ForAccount(root, "acc")
	config.AccountCache = account

	id := email.ID("spam-candidate-1")
	raw := []byte("From: Sender <sender@example.com>\r\nSubject: Offer\r\n\r\nbuy now\r\n")
	if err := msg.Store(account, id, raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.Add(account, "INBOX", id); err != nil {
		t.Fatal(err)
	}

	_ = (SpamService{Rep: report.Discard()}).MarkByID(config, string(id))

	if n := learn.Count(t, "-s"); n != 0 {
		t.Errorf("bogofilter trained as spam %d time(s) on a read-only account; want 0", n)
	}
	if info, err := msg.GetInfo(account, id); err != nil {
		t.Errorf("cached info after a simulated mark: %v", err)
	} else if info.Override != msg.OverrideNone {
		t.Errorf("override = %v after a simulated spam mark on a read-only account; want none", info.Override)
	}
	if exists, _ := msg.Exists(account, id); !exists {
		t.Errorf("cached copy deleted after a simulated spam mark on a read-only account; want it kept")
	}
	ids, _ := folderindex.IDs(account, "INBOX")
	found := false
	for _, got := range ids {
		if got == id {
			found = true
		}
	}
	if !found {
		t.Errorf("INBOX index = %v after a simulated spam mark; want %s still indexed", ids, id)
	}
}
