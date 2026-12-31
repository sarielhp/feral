package cli

import (
	"bytes"
	"path/filepath"
	"strings"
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
	"github.com/sarielhp/feral/transfer"
)

// label move between accounts uploaded blindly: a message the destination held
// already arrived twice, and one that could not be read was skipped under
// "Successfully moved".
func TestSplitAcrossAccountsDedupsAndReportsFailures(t *testing.T) {
	old := transfer.ConfirmRetryDelay
	transfer.ConfirmRetryDelay = time.Millisecond
	t.Cleanup(func() { transfer.ConfirmRetryDelay = old })
	root := t.TempDir()
	raw := []byte("From: S <s@example.com>\r\nDate: Wed, 02 Sep 2026 10:00:00 +0000\r\nSubject: Invoice\r\nMessage-ID: <m1@example.com>\r\n\r\nbody\r\n")
	account := func(name string, id email.ID, folder string) *mailclient.MockMailClient {
		dir := cachedir.At(filepath.Join(root, name))
		if err := msg.Store(dir, id, raw, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := folderindex.Add(dir, folder, id); err != nil {
			t.Fatal(err)
		}
		return &mailclient.MockMailClient{
			Cfg:         &cfg_g.Config{SelectedAccount: cfg_g.AccountName(name), AccountCache: dir, Paths: cfg_g.Paths{CacheRoot: root}},
			Labels:      []string{"INBOX", "Receipts", "Trash"},
			RawMessages: map[email.ID][]byte{id: raw}, DownloadedIDs: map[string][]email.ID{folder: {id}},
		}
	}
	src, dst := account("src", "m1", "INBOX"), account("dst", "d1", "Receipts")
	var errBuf bytes.Buffer
	session := &Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: root}}, Out: &bytes.Buffer{}, Err: &errBuf}
	err := executeSplitMove(session,
		mailclient.NewCheckingMailClient(src, "src", &cache.NoOpCacheStore{}), mailclient.NewCheckingMailClient(dst, "dst", &cache.NoOpCacheStore{}),
		[]email.ID{"m1", "unreadable"}, label.FromServer("INBOX"), label.FromServer("Receipts"), "src:INBOX", "dst:Receipts")
	if err == nil || !strings.Contains(err.Error(), "unreadable") || strings.Contains(errBuf.String(), "Successfully") {
		t.Errorf("err = %v; want the message that could not be read named\n%s", err, errBuf.String())
	}
	if len(dst.UploadedEmails) != 0 {
		t.Errorf("uploaded %d copies of a message the destination holds", len(dst.UploadedEmails))
	}
	if len(src.MovedEmails) != 1 {
		t.Errorf("source removals = %+v, want m1's", src.MovedEmails)
	}
}
