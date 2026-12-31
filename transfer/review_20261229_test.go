package transfer

import (
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

func TestReviewDec29DistinctBodies(t *testing.T) {
	src, dst := moverAccounts(t, nil)
	ids := []email.ID{"one", "two"}
	for _, id := range ids {
		if err := msg.Store(src.Cfg.AccountCache, id, []byte(sampleRaw+string(id)), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := folderindex.ReplaceAll(src.Cfg.AccountCache, "INBOX", ids); err != nil {
		t.Fatal(err)
	}
	m, err := NewMover(src, dst, label.FromServer("INBOX"), Options{Remove: DeleteRemover(src, nil), Defer: true})
	if err != nil {
		t.Fatal(err)
	}
	moved, moveErr := m.MoveAll(ids, label.FromServer("Archive"))
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if len(src.DeletedMessages) > len(dst.UploadedEmails) {
		t.Fatalf("uploaded %d distinct messages, deleted %v, reported moved %v, error %v", len(dst.UploadedEmails), src.DeletedMessages, moved, moveErr)
	}
}

func TestReviewDec29PartialRecovery(t *testing.T) {
	src, _ := moverAccounts(t, nil)
	j, err := OpenJournal(src.Cfg.AccountCache)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if err := j.RecordUpload(Entry{SourceFolder: "Inbox", SourceID: id, DestID: "dst-" + id, DestFolder: "Archive"}); err != nil {
			t.Fatal(err)
		}
	}
	Recover(j, func(_ label.Folder, _ []Removal) ([]email.ID, error) {
		return nil, &mailclient.PartialMoveError{Failed: []email.ID{"a", "b"}, Err: mailclient.ErrMessageGone}
	}, report.Discard())
	if len(j.Pending()) == 0 {
		t.Fatal("lost pending b after only first failure identified as gone")
	}
}
