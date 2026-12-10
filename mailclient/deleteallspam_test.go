package mailclient

import (
	"errors"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// deleteAllSpamServer is a server with state for DeleteAllSpam: it permanently
// deletes every message in Spam from every folder on the server (as the real
// backends do) and, like them, touches no folder index itself.
type deleteAllSpamServer struct {
	*MockMailClient
	folders map[string][]email.ID
	fail    bool
}

func (s *deleteAllSpamServer) put(folder string, id email.ID) {
	putFolderID(s.folders, folder, id)
}

func (s *deleteAllSpamServer) take(folder string, id email.ID) {
	takeFolderID(s.folders, folder, id)
}

func (s *deleteAllSpamServer) FetchAndDownloadEmails(folder label.Folder, _ string) ([]email.ID, error) {
	return fetchFolderIDs(s.Cfg.AccountCache, s.folders, folder)
}

func (s *deleteAllSpamServer) DeleteAllSpam() error {
	if s.fail {
		return errors.New("server unavailable")
	}
	for _, id := range slices.Clone(s.folders["spam"]) {
		for f := range s.folders {
			s.take(f, id)
		}
	}
	return nil
}

// DeleteAllSpam permanently deletes Spam's messages on the server, so — like
// DeleteMessages — it must purge those IDs from every folder index. A failed
// purge forgets Spam's index instead of relisting it (other indexes stay);
// a read-only (blocked) purge changes nothing.
func TestDeleteAllSpam(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	cfg := &cfg_g.Config{
		Paths:        cfg_g.Paths{CacheRoot: dir},
		AccountCache: acct,
		Policy:       cfg_g.Policy{SpamFolder: "Spam"},
	}
	srv := &deleteAllSpamServer{
		MockMailClient: &MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"},
		folders:        map[string][]email.ID{},
	}
	srv.put("spam", "s1")
	srv.put("spam", "s2")
	srv.put("work", "s1")
	srv.put("work", "w1")
	srv.put("inbox", "m1")
	client := NewCheckingMailClient(srv, "acct", &cache.DiskCacheStore{Dir: acct})
	for _, f := range []string{"Spam", "Work", "INBOX"} {
		if _, err := client.FetchAndDownloadEmails(label.FromServer(f), ""); err != nil {
			t.Fatal(err)
		}
	}

	// A failed purge changes nothing on the server: Work and INBOX keep
	// listing every message, but Spam's index is forgotten rather than
	// relisted. A read-only purge is blocked and changes nothing either.
	srv.fail = true
	if err := client.DeleteAllSpam(); err == nil {
		t.Fatal("failed DeleteAllSpam must report an error")
	}
	srv.fail = false
	ro := NewCheckingMailClient(NewReadOnlyMailClient(srv, "acct"), "acct", &cache.DiskCacheStore{Dir: acct})
	if err := ro.DeleteAllSpam(); err == nil {
		t.Fatal("read-only DeleteAllSpam must be blocked, not simulated")
	}
	assertFolderForgotten(t, acct, "Spam")
	assertFolderIndex(t, acct, "Work", "s1", "w1")
	assertFolderIndex(t, acct, "INBOX", "m1")

	// Listing Spam afresh, as its next open would, rebuilds its index.
	if _, err := client.FetchAndDownloadEmails(label.FromServer("Spam"), ""); err != nil {
		t.Fatal(err)
	}

	// A successful purge deletes s1 and s2 everywhere on the server, so no
	// index may keep listing them; Spam's index is forgotten again.
	if err := client.DeleteAllSpam(); err != nil {
		t.Fatalf("DeleteAllSpam: %v", err)
	}
	assertFolderForgotten(t, acct, "Spam")
	assertFolderIndex(t, acct, "Work", "w1")
	assertFolderIndex(t, acct, "INBOX", "m1")
}
