package runner

import (
	"testing"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

// A per-account read-only account (session flags clear, the client's own
// config read-only, its moves only simulated by the decorator) must leave
// the local folder index where the server left the message: still in INBOX.
// Recording the simulated move in the index claims an archive that never
// happened.
func TestOrganizeByIDOnReadOnlyAccountLeavesIndex(t *testing.T) {
	root := t.TempDir()
	account := cachedir.ForAccount(root, "acct")
	id := email.ID("full-server-id-1")
	raw := []byte("From: Alice <alice@example.com>\r\nSubject: hi\r\n\r\nbody\r\n")
	if err := msg.Store(account, id, raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.Add(account, "INBOX", id); err != nil {
		t.Fatal(err)
	}
	// The session is not read-only; the account is. The client's config is
	// the per-account one mailops builds (its ReadOnly set from the account).
	session := &cfg_g.Config{SelectedAccount: "acct"}
	session.CacheRoot = root
	session.ConfigDir = root
	clientCfg := &cfg_g.Config{SelectedAccount: "acct", AccountCache: account, ReadOnly: true}
	clientCfg.CacheRoot = root
	clientCfg.ConfigDir = root
	mock := &mailclient.MockMailClient{Cfg: clientCfg, Labels: []string{"INBOX", "Archive"}}
	client := mailclient.NewCheckingMailClient(mailclient.NewReadOnlyMailClient(mock, "acct"), "acct", &cache.NoOpCacheStore{})

	if err := (OrganizeService{Rep: report.Discard()}).ByID(session, client, label.FromServer("Archive"), string(id)); err != nil {
		t.Fatal(err)
	}
	if len(mock.MovedEmails) != 0 {
		t.Fatalf("the read-only decorator must not reach the backend, moved %+v", mock.MovedEmails)
	}
	inbox, err := folderindex.IDs(account, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, got := range inbox {
		if got == id {
			found = true
		}
	}
	if !found {
		t.Errorf("INBOX index = %v; want %s still there (the archive was only simulated)", inbox, id)
	}
	arch, _ := folderindex.IDs(account, "Archive")
	for _, got := range arch {
		if got == id {
			t.Errorf("Archive index = %v; want %s absent (the archive was only simulated)", arch, id)
		}
	}
}

// Archiving a whole folder on a per-account read-only account: the move is
// only simulated by the decorator, so the folder index must not be rewritten
// to say the messages are in the archive folder.
func TestOrganizeAllOnReadOnlyAccountLeavesIndex(t *testing.T) {
	root := t.TempDir()
	account := cachedir.ForAccount(root, "acct")
	id := email.ID("full-server-id-1")
	raw := []byte("From: Alice <alice@example.com>\r\nSubject: hi\r\n\r\nbody\r\n")
	if err := msg.Store(account, id, raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.Add(account, "INBOX", id); err != nil {
		t.Fatal(err)
	}
	session := &cfg_g.Config{SelectedAccount: "acct"}
	session.CacheRoot = root
	session.ConfigDir = root
	clientCfg := &cfg_g.Config{SelectedAccount: "acct", AccountCache: account, ReadOnly: true}
	clientCfg.CacheRoot = root
	clientCfg.ConfigDir = root
	mock := &mailclient.MockMailClient{
		Cfg:           clientCfg,
		Labels:        []string{"INBOX", "Archive"},
		DownloadedIDs: map[string][]email.ID{"INBOX": {id}},
	}
	client := mailclient.NewCheckingMailClient(mailclient.NewReadOnlyMailClient(mock, "acct"), "acct", &cache.NoOpCacheStore{})

	if err := (OrganizeService{Rep: report.Discard()}).All(session, client, "INBOX", label.FromServer("Archive")); err != nil {
		t.Fatal(err)
	}
	if len(mock.MovedEmails) != 0 {
		t.Fatalf("the read-only decorator must not reach the backend, moved %+v", mock.MovedEmails)
	}
	inbox, err := folderindex.IDs(account, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, got := range inbox {
		if got == id {
			found = true
		}
	}
	if !found {
		t.Errorf("INBOX index = %v; want %s still there (the archive was only simulated)", inbox, id)
	}
	arch, _ := folderindex.IDs(account, "Archive")
	for _, got := range arch {
		if got == id {
			t.Errorf("Archive index = %v; want %s absent (the archive was only simulated)", arch, id)
		}
	}
}
