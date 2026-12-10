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

// moveAllSpamServer is a server with state for MoveAllSpam: it moves every
// message in Spam to the destination on the server (as the real backends do)
// and, like them, touches no folder index itself.
type moveAllSpamServer struct {
	*MockMailClient
	folders map[string][]email.ID
	fail    bool
	// refuse names messages the server will not move; spamKey is the
	// folder MoveAllSpam empties, lowercased ("spam" when empty).
	refuse  map[email.ID]bool
	spamKey string
}

func (s *moveAllSpamServer) spamFolderKey() string {
	if s.spamKey != "" {
		return s.spamKey
	}
	return "spam"
}

func (s *moveAllSpamServer) put(folder string, id email.ID) {
	putFolderID(s.folders, folder, id)
}

func (s *moveAllSpamServer) take(folder string, id email.ID) {
	takeFolderID(s.folders, folder, id)
}

func (s *moveAllSpamServer) FetchAndDownloadEmails(folder label.Folder, _ string) ([]email.ID, error) {
	return fetchFolderIDs(s.Cfg.AccountCache, s.folders, folder)
}

func (s *moveAllSpamServer) MoveAllSpam(dest label.Folder) error {
	if s.fail {
		return errors.New("server unavailable")
	}
	spam := s.spamFolderKey()
	var failed []email.ID
	for _, id := range slices.Clone(s.folders[spam]) {
		if s.refuse[id] {
			failed = append(failed, id)
			continue
		}
		s.take(spam, id)
		s.put(serverKey(dest), id)
	}
	if len(failed) > 0 {
		return &PartialMoveError{Failed: failed, Err: errors.New("refused")}
	}
	return nil
}

// MoveAllSpam moves the whole Spam folder to the destination on the server,
// so afterwards Spam's index is forgotten and the destination's must hold
// what moved. A failed move changes nothing on the server but forgets both
// indexes instead of relisting them. A read-only move is simulated, so it
// changes nothing at all.
func TestMoveAllSpam(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	cfg := &cfg_g.Config{
		Paths:        cfg_g.Paths{CacheRoot: dir},
		AccountCache: acct,
		Policy:       cfg_g.Policy{SpamFolder: "Spam"},
	}
	srv := &moveAllSpamServer{
		MockMailClient: &MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"},
		folders:        map[string][]email.ID{},
	}
	srv.put("spam", "s1")
	srv.put("spam", "s2")
	client := NewCheckingMailClient(srv, "acct", &cache.DiskCacheStore{Dir: acct})
	for _, f := range []string{"Spam", "LearnSpam"} {
		if _, err := client.FetchAndDownloadEmails(label.FromServer(f), ""); err != nil {
			t.Fatal(err)
		}
	}

	// A failed move changes nothing on the server, but forgets both indexes
	// rather than relisting them to rebuild them.
	srv.fail = true
	if err := client.MoveAllSpam(label.FromServer("LearnSpam")); err == nil {
		t.Fatal("failed MoveAllSpam must report an error")
	}
	srv.fail = false
	assertFolderForgotten(t, acct, "Spam")
	assertFolderForgotten(t, acct, "LearnSpam")

	// Listing them afresh, as their next open would, rebuilds the indexes;
	// a read-only (simulated) move then changes neither.
	for _, f := range []string{"Spam", "LearnSpam"} {
		if _, err := client.FetchAndDownloadEmails(label.FromServer(f), ""); err != nil {
			t.Fatal(err)
		}
	}
	ro := NewCheckingMailClient(NewReadOnlyMailClient(srv, "acct"), "acct", &cache.DiskCacheStore{Dir: acct})
	if err := ro.MoveAllSpam(label.FromServer("LearnSpam")); err != nil {
		t.Fatalf("read-only MoveAllSpam: %v", err)
	}
	assertFolderIndex(t, acct, "Spam", "s1", "s2")
	assertFolderIndex(t, acct, "LearnSpam")

	// A successful move empties Spam on the server and fills the
	// destination in the index; Spam's own index is forgotten for its next
	// listing, not rebuilt by one here.
	if err := client.MoveAllSpam(label.FromServer("LearnSpam")); err != nil {
		t.Fatalf("MoveAllSpam: %v", err)
	}
	assertFolderForgotten(t, acct, "Spam")
	assertFolderIndex(t, acct, "LearnSpam", "s1", "s2")
}

// Merged from the Outlook partial-MoveAllSpam regression: a batch that
// moves s1 and refuses s2 reconciles s1 (the part a PartialMoveError names
// as moved) and then forgets both indexes, instead of relisting them to
// rebuild them. The batch reporting zero dealt with alongside the error is
// not itself a defect and is not asserted here.
func TestMoveAllSpamPartialIsReconciled(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	cfg := &cfg_g.Config{
		Paths:        cfg_g.Paths{CacheRoot: dir},
		AccountCache: acct,
		Policy:       cfg_g.Policy{SpamFolder: "Junk Email"},
	}
	srv := &moveAllSpamServer{
		MockMailClient: &MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"},
		folders:        map[string][]email.ID{},
		refuse:         map[email.ID]bool{"s2": true},
		spamKey:        "junk email",
	}
	srv.put("junk email", "s1")
	srv.put("junk email", "s2")
	srv.put("archive", "keep")
	client := NewCheckingMailClient(srv, "acct", &cache.DiskCacheStore{Dir: acct})
	for _, f := range []string{"Junk Email", "Archive"} {
		if _, err := client.FetchAndDownloadEmails(label.FromServer(f), ""); err != nil {
			t.Fatal(err)
		}
	}

	// The refusal of s2 may still be reported as an error. On the server s1
	// moved and s2 was refused; in the cache both indexes are forgotten
	// (unknown until next listed), not rebuilt by a listing.
	_ = client.MoveAllSpam(label.FromServer("Archive"))

	if !slices.Contains(srv.folders["archive"], "s1") || slices.Contains(srv.folders["junk email"], "s1") ||
		!slices.Contains(srv.folders["junk email"], "s2") {
		t.Errorf("server folders = %v; want s1 moved to Archive and s2 refused in Junk Email", srv.folders)
	}
	assertFolderForgotten(t, acct, "Junk Email")
	assertFolderForgotten(t, acct, "Archive")
}
