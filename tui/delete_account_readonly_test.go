package tui

import (
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// In the unified inbox, deleting a message that belongs to a read-only
// account must do nothing locally either. The active account (Personal) is
// writable, so the gate that only looks at the active account lets the
// action through; the move is only simulated by Work's read-only client
// (nil error), and cmdDelete then drops the cached copy for Work.
func TestDeleteOnReadOnlyAccountInUnifiedInboxKeepsCache(t *testing.T) {
	root := t.TempDir()
	personalCache := cachedir.At(t.TempDir())
	workCache := cachedir.At(t.TempDir())

	personal := &mailclient.MockMailClient{
		Cfg: &cfg_g.Config{
			SelectedAccount: "Personal",
			Paths:           cfg_g.Paths{CacheRoot: root},
			AccountCache:    personalCache,
		},
		InboxFolderVal: "INBOX",
	}
	workBackend := &mailclient.MockMailClient{
		Cfg: &cfg_g.Config{
			SelectedAccount: "Work",
			ReadOnly:        true,
			Paths:           cfg_g.Paths{CacheRoot: root},
			AccountCache:    workCache,
		},
		InboxFolderVal: "Inbox",
	}
	// The production shape for a read-only account: Checking(ReadOnly(backend)).
	work := mailclient.NewCheckingMailClient(
		mailclient.NewReadOnlyMailClient(workBackend, "Work"), "Work", nil)

	rootCfg := &cfg_g.Config{
		SelectedAccount: "Personal",
		Accounts: []cfg_acc.AccountConfig{
			{Name: "Personal", Type: "gmail"},
			{Name: "Work", Type: "jmap", ReadOnly: true},
		},
		Paths: cfg_g.Paths{CacheRoot: root},
	}

	const id = email.ID("w1")
	raw := []byte("Date: Sun, 11 Oct 2026 10:00:00 +0000\r\nSubject: Work Memo\r\nFrom: boss@example.com\r\n\r\nHi!")
	if err := msg.Store(workCache, id, raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(workCache, "INBOX", []email.ID{id}); err != nil {
		t.Fatal(err)
	}

	bk := &Backend{
		Clients: stubClients{ForAccountFn: func(_ *cfg_g.Config, acc cfg_acc.AccountConfig) (mailclient.MailClient, error) {
			if acc.Name == "Work" {
				return work, nil
			}
			return personal, nil
		}},
		Folders: stubFolders{
			TrashFn: func(mailclient.MailClient) (string, error) { return "Trash", nil },
		},
	}
	m := newTuiModel(personal, "", bk)
	m.cfg = rootCfg
	m.currentF = UnifiedInboxFolder
	m.emails = []email.Email{{ID: id, Account: "Work", Subject: "Work Memo"}}
	m.rawEmails = m.emails
	m.eIdx, m.selectedID = 0, id

	_, cmd := m.deleteCurrentEmail()
	if cmd != nil {
		cmd() // the delete command: simulated move, then the cache drop
	}

	if len(workBackend.MovedEmails) != 0 {
		t.Fatalf("the read-only backend was moved from: %+v", workBackend.MovedEmails)
	}
	exists, err := msg.Exists(workCache, id)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Errorf("cached copy of %s was deleted after a simulated move; the message is still on Work's server", id)
	}
}
