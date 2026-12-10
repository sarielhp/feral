package tui

import (
	"testing"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// Opening a unified-inbox message that belongs to a read-only account must
// not record it read. The gate in markAsReadCmd looks at the active account
// (Personal, writable); the client that acts is Work's, whose mark is only
// simulated, yet the local read mark is written and then confirmed.
func TestMarkReadOnReadOnlyAccountInUnifiedInboxRecordsNothing(t *testing.T) {
	root := t.TempDir()
	workCache := cachedir.At(t.TempDir())

	personal := &mailclient.MockMailClient{
		Cfg: &cfg_g.Config{
			SelectedAccount: "Personal",
			Paths:           cfg_g.Paths{CacheRoot: root},
			AccountCache:    cachedir.At(t.TempDir()),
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
	bk := &Backend{
		Clients: stubClients{ForAccountFn: func(_ *cfg_g.Config, acc cfg_acc.AccountConfig) (mailclient.MailClient, error) {
			if acc.Name == "Work" {
				return work, nil
			}
			return personal, nil
		}},
	}
	m := newTuiModel(personal, "", bk)
	m.cfg = rootCfg
	m.currentF = UnifiedInboxFolder
	m.emails = []email.Email{{ID: id, Account: "Work"}}
	m.rawEmails = m.emails
	m.eIdx, m.selectedID = 0, id

	if cmd := m.markAsReadCmd(id); cmd != nil {
		cmd()
	}

	if cache.LoadReadState(workCache)[id] {
		t.Errorf("local read state records %s read on Work, whose mark was only simulated", id)
	}
	if p := cache.LoadPendingReads(workCache)[id]; p.Read {
		t.Errorf("pending read ledger records %s, want no pending mark: %+v", id, p)
	}
}
