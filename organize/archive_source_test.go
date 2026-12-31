package organize_test

import (
	"slices"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/organize"
	"github.com/sarielhp/feral/report"
)

// TestArchiveByID_NamesTheSourceAsTheServerSpellsIt: msg archive <id> found
// the message under its folder-index key -- "lists~2f~vendor~20~mail" for
// "Lists/Vendor Mail" -- and passed that key to MoveEmail as the source, which
// no backend knows, and to the folder index, which escaped it a second time.
func TestArchiveByID_NamesTheSourceAsTheServerSpellsIt(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	config := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir}, AccountCache: acct}
	client := &mailclient.MockMailClient{
		Labels: []string{"INBOX", "Archive", "Lists/Vendor Mail"},
		Cfg:    config,
	}
	raw := "From: a@example.com\nSubject: s\nMessage-ID: <n1@example.com>\n\nbody"
	if err := msg.Store(acct, "nested1", []byte(raw), time.Now()); err != nil {
		t.Fatalf("msg.Store: %v", err)
	}
	if err := folderindex.Add(acct, "Lists/Vendor Mail", "nested1"); err != nil {
		t.Fatalf("folderindex.Add: %v", err)
	}

	if err := organize.ArchiveByID(report.Discard(), config, mailclient.NewCheckingMailClient(client, "test", nil), label.FromServer("Archive"), "nested1"); err != nil {
		t.Fatalf("ArchiveByID: %v", err)
	}
	if len(client.MovedEmails) != 1 {
		t.Fatalf("MoveEmail calls = %+v, want one", client.MovedEmails)
	}
	if got := client.MovedEmails[0].SourceLabel; got != "Lists/Vendor Mail" {
		t.Errorf("move source = %q, want the server's %q", got, "Lists/Vendor Mail")
	}
	archived, err := folderindex.IDs(acct, "Archive")
	if err != nil {
		t.Fatalf("folderindex.IDs: %v", err)
	}
	if !slices.Contains(archived, email.ID("nested1")) {
		t.Errorf("Archive index = %v, want nested1", archived)
	}
	left, err := folderindex.IDs(acct, "Lists/Vendor Mail")
	if err != nil {
		t.Fatalf("folderindex.IDs: %v", err)
	}
	if slices.Contains(left, email.ID("nested1")) {
		t.Errorf("nested1 still indexed in its old folder: %v", left)
	}
}
