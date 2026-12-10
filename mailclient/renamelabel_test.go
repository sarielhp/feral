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

// renameLabelServer is a server with state for RenameLabel: renaming moves a
// folder's whole contents to the new name on the server and touches no
// folder index itself.
type renameLabelServer struct {
	*MockMailClient
	folders map[string][]email.ID
	fail    bool
}

func (s *renameLabelServer) put(folder string, id email.ID) {
	putFolderID(s.folders, folder, id)
}

func (s *renameLabelServer) FetchAndDownloadEmails(folder label.Folder, _ string) ([]email.ID, error) {
	return fetchFolderIDs(s.Cfg.AccountCache, s.folders, folder)
}

func (s *renameLabelServer) RenameLabel(oldF, newF label.Folder) error {
	if s.fail {
		return errors.New("server unavailable")
	}
	oldKey, newKey := serverKey(oldF), serverKey(newF)
	if oldKey == newKey {
		return nil
	}
	for _, id := range s.folders[oldKey] {
		s.put(newKey, id)
	}
	delete(s.folders, oldKey)
	return nil
}

// Renaming a folder on the server must rename its index with it: the old
// name's index may no longer list messages (the server holds no such
// folder) and the new name's must list them all. A failed, read-only
// (simulated) or case-only rename must leave the one shared index intact.
func TestRenameLabelIndex(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	cfg := &cfg_g.Config{
		Paths:        cfg_g.Paths{CacheRoot: dir},
		AccountCache: acct,
	}
	srv := &renameLabelServer{
		MockMailClient: &MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"},
		folders:        map[string][]email.ID{},
	}
	srv.put("inbox", "m1")
	srv.put("inbox", "m2")
	client := NewCheckingMailClient(srv, "acct", &cache.DiskCacheStore{Dir: acct})
	if _, err := client.FetchAndDownloadEmails(label.FromServer("INBOX"), ""); err != nil {
		t.Fatal(err)
	}

	// A failed rename changes the server folder not at all.
	srv.fail = true
	if err := client.RenameLabel(label.FromServer("INBOX"), label.FromServer("NewBox")); err == nil {
		t.Fatal("failed rename must report an error")
	}
	srv.fail = false
	// A read-only rename is simulated: the folder keeps its name everywhere.
	ro := NewCheckingMailClient(NewReadOnlyMailClient(srv, "acct"), "acct", &cache.DiskCacheStore{Dir: acct})
	if err := ro.RenameLabel(label.FromServer("INBOX"), label.FromServer("NewBox")); err != nil {
		t.Fatalf("read-only RenameLabel: %v", err)
	}
	assertFolderIndex(t, acct, "INBOX", "m1", "m2")
	assertFolderIndex(t, acct, "NewBox")

	// A case-only rename shares one index file; it must survive intact.
	if err := client.RenameLabel(label.FromServer("INBOX"), label.FromServer("Inbox")); err != nil {
		t.Fatalf("case-only RenameLabel: %v", err)
	}
	assertFolderIndex(t, acct, "INBOX", "m1", "m2")

	// A real rename moves the index to the new name.
	if err := client.RenameLabel(label.FromServer("Inbox"), label.FromServer("NewBox")); err != nil {
		t.Fatalf("RenameLabel: %v", err)
	}
	assertFolderIndex(t, acct, "INBOX")
	assertFolderIndex(t, acct, "NewBox", "m1", "m2")
}
