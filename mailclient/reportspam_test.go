package mailclient

import (
	"errors"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// reportSpamServer is a server with state for ReportSpam: reporting moves a
// message from the source folder to Spam on the server (as Gmail, JMAP and
// Outlook do) and, like those backends, touches no folder index itself.
type reportSpamServer struct {
	*MockMailClient
	folders map[string][]email.ID
	refuse  map[email.ID]bool
	// spamKey is the server folder ReportSpam files into, lowercased;
	// "spam" when empty.
	spamKey string
}

func (s *reportSpamServer) spamFolderKey() string {
	if s.spamKey != "" {
		return s.spamKey
	}
	return "spam"
}

func (s *reportSpamServer) put(folder string, id email.ID) {
	putFolderID(s.folders, folder, id)
}

func (s *reportSpamServer) take(folder string, id email.ID) {
	takeFolderID(s.folders, folder, id)
}

func (s *reportSpamServer) FetchAndDownloadEmails(folder label.Folder, _ string) ([]email.ID, error) {
	return fetchFolderIDs(s.Cfg.AccountCache, s.folders, folder)
}

func (s *reportSpamServer) ReportSpam(ids []email.ID, source label.Folder) error {
	var failed []email.ID
	seen := map[email.ID]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if s.refuse[id] || !slices.Contains(s.folders[serverKey(source)], id) {
			failed = append(failed, id)
			continue
		}
		s.take(serverKey(source), id)
		s.put(s.spamFolderKey(), id)
	}
	if len(failed) > 0 {
		return &PartialMoveError{Failed: failed, Err: errors.New("refused")}
	}
	return nil
}

// ReportSpam moves messages to the spam folder on the server, so the caching
// decorator must reindex them source -> Spam (including the part of a batch
// the server accepted when another message was refused), and must not
// reindex a simulated read-only report.
func TestReportSpam(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	cfg := &cfg_g.Config{
		Paths:        cfg_g.Paths{CacheRoot: dir},
		AccountCache: acct,
		Policy:       cfg_g.Policy{SpamFolder: "Spam"},
	}
	srv := &reportSpamServer{
		MockMailClient: &MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"},
		folders:        map[string][]email.ID{},
	}
	srv.put("inbox", "m1")
	srv.put("inbox", "m2")
	srv.put("inbox", "m3")
	srv.put("spam", "s1")
	client := NewCheckingMailClient(srv, "acct", &cache.DiskCacheStore{Dir: acct})
	for _, f := range []string{"INBOX", "Spam"} {
		if _, err := client.FetchAndDownloadEmails(label.FromServer(f), ""); err != nil {
			t.Fatal(err)
		}
	}

	// A read-only report is simulated: nothing moves, nothing is reindexed.
	ro := NewCheckingMailClient(NewReadOnlyMailClient(srv, "acct"), "acct", &cache.DiskCacheStore{Dir: acct})
	if err := ro.ReportSpam([]email.ID{"m1"}, label.FromServer("INBOX")); err != nil {
		t.Fatalf("read-only ReportSpam: %v", err)
	}
	assertFolderIndex(t, acct, "INBOX", "m1", "m2", "m3")
	assertFolderIndex(t, acct, "Spam", "s1")

	// A successful report moves m1 to Spam on the server and in the index.
	if err := client.ReportSpam([]email.ID{"m1"}, label.FromServer("INBOX")); err != nil {
		t.Fatalf("ReportSpam: %v", err)
	}
	assertFolderIndex(t, acct, "INBOX", "m2", "m3")
	assertFolderIndex(t, acct, "Spam", "s1", "m1")

	// A partly refused batch: m2 moved, m3 refused and stays in INBOX.
	srv.refuse = map[email.ID]bool{"m3": true}
	err := client.ReportSpam([]email.ID{"m2", "m3"}, label.FromServer("INBOX"))
	if err == nil {
		t.Fatal("partly refused ReportSpam must report an error")
	}
	assertFolderIndex(t, acct, "INBOX", "m3")
	assertFolderIndex(t, acct, "Spam", "s1", "m1", "m2")
}

// Merged from the Outlook report-spam-phantom regression: Outlook's
// ReportSpam is its own MoveEmail to Junk Email inside the backend, where
// the decorator cannot see it. The decorator must still reconcile source ->
// the well-known spam folder (Capabilities wins over the configured one).
func TestReportSpamToWellKnownSpamFolder(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	cfg := &cfg_g.Config{
		Paths:        cfg_g.Paths{CacheRoot: dir},
		AccountCache: acct,
		Policy:       cfg_g.Policy{SpamFolder: "Spam"},
	}
	srv := &reportSpamServer{
		MockMailClient: &MockMailClient{
			Cfg:            cfg,
			InboxFolderVal: "INBOX",
			CapabilitiesVal: Capabilities{
				WellKnownFolders: WellKnownFolders{Spam: "Junk Email"},
			},
		},
		folders: map[string][]email.ID{},
		spamKey: "junk email",
	}
	srv.put("inbox", "m1")
	client := NewCheckingMailClient(srv, "acct", &cache.DiskCacheStore{Dir: acct})
	for _, f := range []string{"INBOX", "Junk Email"} {
		if _, err := client.FetchAndDownloadEmails(label.FromServer(f), ""); err != nil {
			t.Fatal(err)
		}
	}

	if err := client.ReportSpam([]email.ID{"m1"}, label.FromServer("INBOX")); err != nil {
		t.Fatalf("ReportSpam: %v", err)
	}
	if ids, err := folderindex.IDs(acct, "INBOX"); err != nil || len(ids) != 0 {
		t.Errorf("Inbox index = %v, %v; want empty (the server moved m1 to Junk Email)", ids, err)
	}
	if ids, err := folderindex.IDs(acct, "Junk Email"); err != nil || !slices.Equal(ids, []email.ID{"m1"}) {
		t.Errorf("Junk Email index = %v, %v; want [m1]", ids, err)
	}
}
