package transfer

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
	"github.com/sarielhp/feral/mailclient"
)

// A batch naming one message twice must move it once: the returned moved
// list names it once, and the single deferred removal batch names it once.
// (The second occurrence is a dedup hit on the destination, not a second
// move with a second owed removal.)
func TestDupIDs(t *testing.T) {
	src := &mailclient.MockMailClient{
		BackendTypeVal: "mbox",
		Cfg:            &cfg_g.Config{SelectedAccount: "src", AccountCache: cachedir.At(t.TempDir())},
		RawMessages:    map[email.ID][]byte{"m1": []byte("Message-ID: <m1@example.com>\nDate: Wed, 02 Sep 2026 10:00:00 +0000\nFrom: a@example.com\nSubject: one\n\nbody")},
	}
	dst := &mailclient.MockMailClient{
		BackendTypeVal: "gmail",
		Cfg:            &cfg_g.Config{SelectedAccount: "dst", AccountCache: cachedir.At(t.TempDir())},
	}

	var batches [][]email.ID
	remove := func(_ label.Folder, msgs []Removal) ([]email.ID, error) {
		ids := make([]email.ID, len(msgs))
		for i, rm := range msgs {
			ids[i] = rm.ID
		}
		batches = append(batches, ids)
		return nil, nil
	}
	m, err := NewMover(src, dst, label.FromServer("INBOX"), Options{Remove: remove, Defer: true})
	if err != nil {
		t.Fatal(err)
	}

	moved, err := m.MoveAll([]email.ID{"m1", "m1"}, label.FromServer("Archive"))
	if err != nil {
		t.Fatalf("MoveAll error: %v", err)
	}
	if !slices.Equal(moved, []email.ID{"m1"}) {
		t.Fatalf("moved = %v; want m1 exactly once", moved)
	}
	if len(batches) != 1 || !slices.Equal(batches[0], []email.ID{"m1"}) {
		t.Fatalf("removal batches = %v; want one batch naming m1 exactly once", batches)
	}
	if len(dst.UploadedEmails) != 1 {
		t.Fatalf("uploads = %d; want 1", len(dst.UploadedEmails))
	}
}

// dupDeleteServer deletes like Outlook's backend: the first permanentDelete
// of m1 succeeds and the second is refused because the message is gone.
type dupDeleteServer struct {
	*mailclient.MockMailClient
	server map[string][]email.ID
	calls  [][]email.ID
}

func (s *dupDeleteServer) DeleteMessages(ids []email.ID, _ label.Folder) error {
	s.calls = append(s.calls, slices.Clone(ids))
	var failed []email.ID
	for _, id := range ids {
		present := false
		for k := range s.server {
			if slices.Contains(s.server[k], id) {
				present = true
				s.server[k] = slices.DeleteFunc(s.server[k], func(x email.ID) bool { return x == id })
			}
		}
		if !present {
			failed = append(failed, id)
		}
	}
	if len(failed) > 0 {
		return &mailclient.PartialMoveError{Failed: failed, Err: errors.New("not found")}
	}
	return nil
}

// Merged from the Outlook duplicate-delete regression: a batch naming one
// message twice must delete it once, so the caching decorator purges it
// from the index instead of treating the second refusal as "not deleted".
func TestDeleteMessagesDupIDs(t *testing.T) {
	acct := cachedir.At(t.TempDir())
	cfg := &cfg_g.Config{SelectedAccount: "test", AccountCache: acct}
	srv := &dupDeleteServer{
		MockMailClient: &mailclient.MockMailClient{Cfg: cfg, BackendTypeVal: "outlook"},
		server:         map[string][]email.ID{"inbox": {"m1"}},
	}
	if err := folderindex.ReplaceAll(acct, "Inbox", []email.ID{"m1"}); err != nil {
		t.Fatal(err)
	}

	checking := mailclient.NewCheckingMailClient(srv, "test", &cache.DiskCacheStore{Dir: acct})
	// The batch's outcome is secondary here (a refusal may still be
	// reported); what must hold afterwards is the index.
	_ = checking.DeleteMessages([]email.ID{"m1", "m1"}, label.FromServer("Inbox"))

	if len(srv.calls) != 1 || !slices.Equal(srv.calls[0], []email.ID{"m1"}) {
		t.Errorf("delete calls = %v; want one call naming m1 exactly once", srv.calls)
	}
	if ids, err := folderindex.IDs(acct, "Inbox"); err != nil || len(ids) != 0 {
		t.Errorf("Inbox index = %v, %v; want empty (the server deleted m1 on the first request)", ids, err)
	}
}
