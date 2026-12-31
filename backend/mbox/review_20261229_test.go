package mbox

import (
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/transfer"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func reviewSource(path string, acct cachedir.Account) mailclient.MailClient {
	return NewClient(cfg_acc.AccountConfig{Name: "src", Type: "mbox", Path: path}, &cfg_g.Config{SelectedAccount: "src", AccountCache: acct}, path)
}
func TestReviewDec29OriginalMbox(t *testing.T) {
	a := mboxMessage("same@example.org", "one", "first body")
	b := mboxMessage("same@example.org", "two", "second body")
	path, acct, ids := rewriteFixture(t, a, b)
	if len(ids) != 2 {
		t.Fatalf("fixture yielded %v", ids)
	}
	src := reviewSource(path, acct)
	dst := &mailclient.MockMailClient{BackendTypeVal: "gmail", Cfg: &cfg_g.Config{SelectedAccount: "dst", AccountCache: cachedir.At(t.TempDir())}}
	m, err := transfer.NewMover(src, dst, label.FromServer("INBOX"), transfer.Options{Remove: transfer.DeleteRemover(src, nil), Defer: true})
	if err != nil {
		t.Fatal(err)
	}
	moved, moveErr := m.MoveAll(ids, label.FromServer("Archive"))
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if readFile(t, path) == "" && len(dst.UploadedEmails) < 2 {
		t.Fatalf("mbox now empty, uploads=%d, moved=%v, err=%v", len(dst.UploadedEmails), moved, moveErr)
	}
}

type reviewSwap struct {
	mailclient.MailClient
	beforeDelete func()
}

func (c reviewSwap) DeleteVerified(ids []email.ID, f label.Folder, hashes map[email.ID]string) error {
	c.beforeDelete()
	return c.MailClient.(mailclient.VerifiedDeleter).DeleteVerified(ids, f, hashes)
}

func TestReviewDec29ChangedVictim(t *testing.T) {
	path, acct, ids := rewriteFixture(t, mboxMessage("same@example.org", "one", "first body"))
	raw, err := msg.Read(acct, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	c := reviewSwap{reviewSource(path, acct), func() {
		if writeErr := os.WriteFile(path, []byte(mboxMessage("same@example.org", "replacement", "new body in file")), 0600); writeErr != nil {
			t.Fatal(writeErr)
		}
		got, ingestErr := IngestMbox(path, acct, "box")
		if ingestErr != nil || len(got) != 1 || ids[0] != got[0] {
			t.Fatalf("replacement: %v %v", got, ingestErr)
		}
	}}
	kept, err := transfer.DeleteRemover(c, nil)(label.FromServer("INBOX"), []transfer.Removal{{ID: ids[0], Hash: transfer.ContentHash(raw)}})
	if !strings.Contains(readFile(t, path), "new body in file") {
		t.Fatalf("deleted replacement despite different uploaded hash, kept=%v, err=%v", kept, err)
	}
}

func TestReviewDec29ActiveRewrite(t *testing.T) {
	path, acct, _ := rewriteFixture(t, mboxMessage("same@example.org", "one", "first body"))
	l, err := lockMbox(path, path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.release()
	fi, err := l.file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(acct.Path(), "mbox.bak")
	hash, err := backupMbox(l.file, fi.Size(), backup)
	if err != nil {
		t.Fatal(err)
	}
	marker := rewriteMarker{Path: path, OldSize: fi.Size(), OldHash: hash, InPlace: true, Backup: backup}
	if markerErr := writeMarker(acct, marker); markerErr != nil {
		t.Fatal(markerErr)
	}
	// Invoke only the recovery step of a competing reader. A distinct process
	// cannot see the process-local mutex taken by IngestMbox.
	err = settleRewrite(nil, path, acct)
	if _, statErr := os.Stat(filepath.Join(acct.Path(), rewriteMarkerFile)); os.IsNotExist(statErr) {
		t.Fatalf("recovery removed writer's marker while dotlock held, err=%v", err)
	}
}
