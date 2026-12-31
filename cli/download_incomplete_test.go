package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// brokenFolder refuses to list one folder.
type brokenFolder struct {
	*mailclient.MockMailClient
	name string
}

func (b brokenFolder) FetchAndDownloadEmails(folder label.Folder, cacheDir string) ([]email.ID, error) {
	if folder.String() == b.name {
		return nil, errors.New("server said no")
	}
	return b.MockMailClient.FetchAndDownloadEmails(folder, cacheDir)
}

func incompleteDownload(t *testing.T) (*Session, brokenFolder, string) {
	t.Helper()
	dir := t.TempDir()
	account := cachedir.At(filepath.Join(dir, "cache"))
	raw := "Message-ID: <a@example.com>\nDate: Wed, 02 Sep 2026 10:00:00 +0000\nFrom: a@example.com\nSubject: A\n\nBody"
	if err := msg.Store(account, "a1", []byte(raw), time.Date(2026, 9, 2, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	client := brokenFolder{name: "work/broken", MockMailClient: &mailclient.MockMailClient{
		Labels:        []string{"work", "work/broken"},
		DownloadedIDs: map[string][]email.ID{"work": {"a1"}, "partial": {"a1", "not-cached"}},
		Cfg:           &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir, ConfigDir: dir}, AccountCache: account},
	}}
	session := singleAccountSession(dir, dir, client)
	session.Out = io.Discard
	return session, client, filepath.Join(dir, "out")
}

// A recursive download that lost a folder used to say so on the terminal and
// exit 0, which a backup script reads as a complete archive.
func TestRecursiveDownloadFailsWhenAFolderDoes(t *testing.T) {
	session, client, out := incompleteDownload(t)
	err := downloadRecursive(client, "work", out, false, false, session)
	if err == nil || !strings.Contains(err.Error(), "work/broken") {
		t.Errorf("err = %v, want the folder that failed named", err)
	}
	if data, _ := os.ReadFile(filepath.Join(out, "work")); !strings.Contains(string(data), "a@example.com") {
		t.Error("the folder that could be read was not archived")
	}
}

// A message that cannot be read is reported, and never replaces an archive
// that may hold it.
func TestDownloadReportsUnreadableMessages(t *testing.T) {
	session, client, out := incompleteDownload(t)
	folder := label.FromServer("partial")
	_, _, err := downloadSingleLabel(client, folder, out, false, false, session)
	if err == nil || !strings.Contains(err.Error(), "1 of the 2 messages") {
		t.Errorf("err = %v, want the unread message counted", err)
	}
	if data, _ := os.ReadFile(out); !strings.Contains(string(data), "a@example.com") {
		t.Error("the message that could be read was not archived")
	}

	if err := os.WriteFile(out, []byte("From old archive\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := downloadSingleLabel(client, folder, out, false, true, session); err == nil {
		t.Error("an incomplete overwrite was reported as done")
	}
	if data, _ := os.ReadFile(out); string(data) != "From old archive\n" {
		t.Errorf("the archive was replaced by an incomplete one: %q", data)
	}
}
