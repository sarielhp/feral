package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/sarielhp/feral/bogofiltertest"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// S (mark as spam) on an account that is read-only only through its
// decorator (an imap account: Config.ReadOnly false, so every cfg check
// passes) must refuse before training anything. Instead cmdSpam trains
// bogofilter, sets the spam override and the trained-message ledger, and
// the simulated ReportSpam then deletes the cached copy and removes the
// folder-index entry -- local records of a spam mark that never happened
// on the server (AGENTS.md: spam mark refuses under --read-only because
// its training and override would describe a simulated change).
func TestSpamMarkOnReadOnlyDecoratorRecordsNothing(t *testing.T) {
	bogofiltertest.InstallLearning(t)

	root := t.TempDir()
	cacheDir := cachedir.At(t.TempDir())
	cfg := &cfg_g.Config{
		SelectedAccount: "imapacct",
		Accounts: []cfg_acc.AccountConfig{
			{Name: "imapacct", Type: "imap"},
		},
		Paths:        cfg_g.Paths{CacheRoot: root, ConfigDir: root},
		AccountCache: cacheDir,
	}
	backend := &mailclient.MockMailClient{
		Cfg:            cfg,
		InboxFolderVal: "INBOX",
		Labels:         []string{"INBOX", "Spam"},
	}
	client := mailclient.NewReadOnlyMailClient(backend, "imapacct")

	const id = email.ID("sp1")
	raw := []byte("Date: Sun, 11 Oct 2026 10:00:00 +0000\r\nSubject: Offer\r\nFrom: spam@bad.example\r\n\r\nBuy now")
	if err := msg.Store(cacheDir, id, raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(cacheDir, "INBOX", []email.ID{id}); err != nil {
		t.Fatal(err)
	}

	bk := &Backend{Folders: stubFolders{
		SpamFn: func(mailclient.MailClient) (string, error) { return "Spam", nil },
	}}
	m := newTuiModel(client, "INBOX", bk)
	m.cfg = cfg
	m.emails = []email.Email{{ID: id, Subject: "Offer"}}
	m.rawEmails = m.emails
	m.eIdx, m.selectedID = 0, id

	_, cmd := m.spamCurrentEmail()
	if cmd != nil {
		// spamEmail batches the mark command ahead of the 3s banner tick;
		// run only the mark, never the tick.
		if batch, ok := cmd().(tea.BatchMsg); ok && len(batch) > 0 && batch[0] != nil {
			batch[0]()
		}
	}

	if backend.ReportSpamCalls != 0 {
		t.Fatalf("the read-only backend was asked to report spam %d times", backend.ReportSpamCalls)
	}
	exists, err := msg.Exists(cacheDir, id)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Errorf("cached copy of %s was deleted after a simulated spam report", id)
	}
	ids, _ := folderindex.IDs(cacheDir, "INBOX")
	found := false
	for _, got := range ids {
		if got == id {
			found = true
		}
	}
	if !found {
		t.Errorf("folder index no longer lists %s in INBOX after a simulated spam report (index %v)", id, ids)
	}
}
