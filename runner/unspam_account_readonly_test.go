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

// Unspamming on a per-account read-only account: the local ham training may
// happen (as it does under session --read-only), but the move back to the
// inbox is only simulated, so the folder index must not be rewritten to say
// the message is in INBOX.
func TestUnspamOnReadOnlyAccountLeavesIndex(t *testing.T) {
	bogofiltertest.InstallLearning(t)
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

	id := email.ID("ham-candidate-1")
	raw := []byte("From: Sender <sender@example.com>\r\nSubject: Hello\r\n\r\nbody\r\n")
	if err := msg.Store(account, id, raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.Add(account, "Spam", id); err != nil {
		t.Fatal(err)
	}

	_ = (SpamService{Rep: report.Discard()}).UnspamByID(config, string(id))

	spamIDs, _ := folderindex.IDs(account, "Spam")
	found := false
	for _, got := range spamIDs {
		if got == id {
			found = true
		}
	}
	if !found {
		t.Errorf("Spam index = %v after a simulated unspam on a read-only account; want %s still there", spamIDs, id)
	}
	inboxIDs, _ := folderindex.IDs(account, "INBOX")
	for _, got := range inboxIDs {
		if got == id {
			t.Errorf("INBOX index = %v after a simulated unspam on a read-only account; want %s absent", inboxIDs, id)
		}
	}
}
