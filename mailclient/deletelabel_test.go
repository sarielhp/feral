package mailclient

import (
	"errors"
	"testing"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// deleteLabelServer is a server with state for DeleteLabel: deleting a
// folder removes that folder (its messages survive under their other
// folders) and touches no folder index itself.
type deleteLabelServer struct {
	*MockMailClient
	folders map[string][]email.ID
	fail    bool
}

func (s *deleteLabelServer) put(folder string, id email.ID) {
	putFolderID(s.folders, folder, id)
}

func (s *deleteLabelServer) FetchAndDownloadEmails(folder label.Folder, _ string) ([]email.ID, error) {
	return fetchFolderIDs(s.Cfg.AccountCache, s.folders, folder)
}

func (s *deleteLabelServer) DeleteLabel(f label.Folder) error {
	if s.fail {
		return errors.New("server unavailable")
	}
	delete(s.folders, serverKey(f))
	return nil
}

// Deleting a folder on the server must clear its index: no index may list
// messages under a folder the server no longer holds, while the same
// messages under their other folders stay listed there. A failed or
// read-only (blocked) delete must leave every index intact.
func TestDeleteLabelIndex(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	cfg := &cfg_g.Config{
		Paths:        cfg_g.Paths{CacheRoot: dir},
		AccountCache: acct,
	}
	srv := &deleteLabelServer{
		MockMailClient: &MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"},
		folders:        map[string][]email.ID{},
	}
	srv.put("inbox", "m1")
	srv.put("inbox", "m2")
	srv.put("work", "m1")
	srv.put("work", "w1")
	client := NewCheckingMailClient(srv, "acct", &cache.DiskCacheStore{Dir: acct})
	for _, f := range []string{"INBOX", "Work"} {
		if _, err := client.FetchAndDownloadEmails(label.FromServer(f), ""); err != nil {
			t.Fatal(err)
		}
	}

	// A failed delete, and a read-only delete (blocked), change nothing.
	srv.fail = true
	if err := client.DeleteLabel(label.FromServer("INBOX")); err == nil {
		t.Fatal("failed DeleteLabel must report an error")
	}
	srv.fail = false
	ro := NewCheckingMailClient(NewReadOnlyMailClient(srv, "acct"), "acct", &cache.DiskCacheStore{Dir: acct})
	if err := ro.DeleteLabel(label.FromServer("INBOX")); err == nil {
		t.Fatal("read-only DeleteLabel must be blocked")
	}
	assertFolderIndex(t, acct, "INBOX", "m1", "m2")
	assertFolderIndex(t, acct, "Work", "m1", "w1")

	// A successful delete clears only the deleted folder's index.
	if err := client.DeleteLabel(label.FromServer("INBOX")); err != nil {
		t.Fatalf("DeleteLabel: %v", err)
	}
	assertFolderIndex(t, acct, "INBOX")
	assertFolderIndex(t, acct, "Work", "m1", "w1")
}
