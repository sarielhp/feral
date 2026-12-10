package cache_test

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

// perMessageMoveFake is a per-message backend like Outlook's: it moves
// messages one at a time, so the second occurrence of a duplicated ID in one
// call finds the message already gone from the source and is refused by name.
type perMessageMoveFake struct {
	*mailclient.MockMailClient
	held map[email.ID]bool
}

func (f *perMessageMoveFake) moveOneByOne(messageIDs []email.ID) error {
	var failed []email.ID
	for _, id := range messageIDs {
		if !f.held[id] {
			failed = append(failed, id)
			continue
		}
		delete(f.held, id)
	}
	if len(failed) > 0 {
		return &mailclient.PartialMoveError{Failed: failed, Err: errors.New("refused")}
	}
	return nil
}

func (f *perMessageMoveFake) MoveToInbox(messageIDs []email.ID, _ label.Folder) error {
	return f.moveOneByOne(messageIDs)
}

func (f *perMessageMoveFake) ReportSpam(messageIDs []email.ID, _ label.Folder) error {
	return f.moveOneByOne(messageIDs)
}

// runDeduplicatedMove drives one duplicated-ID move (source holding m1, dest
// empty) through the checking decorator and holds the cache to what the
// server did: m1 gone from the source index and listed exactly once in the
// destination.
func runDeduplicatedMove(t *testing.T, source, dest, op string, move func(mailclient.MailClient) error) {
	t.Helper()
	dir := t.TempDir()
	acct := cachedir.At(dir)
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir}, AccountCache: acct}
	fake := &perMessageMoveFake{
		MockMailClient: &mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"},
		held:           map[email.ID]bool{"m1": true},
	}
	client := mailclient.NewCheckingMailClient(fake, "acct", &cache.NoOpCacheStore{})

	if err := folderindex.ReplaceAll(acct, source, []email.ID{"m1"}); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acct, dest, []email.ID{}); err != nil {
		t.Fatal(err)
	}

	if err := move(client); err != nil {
		t.Fatalf("%s with a duplicated ID returned %v, want nil (one move, not a refusal)", op, err)
	}
	sourceIDs, err := folderindex.IDs(acct, source)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(sourceIDs, "m1") {
		t.Errorf("%s index = %v, want m1 gone (the server moved it on)", source, sourceIDs)
	}
	destIDs, err := folderindex.IDs(acct, dest)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(destIDs, []email.ID{"m1"}) {
		t.Errorf("%s index = %v, want [m1] exactly once", dest, destIDs)
	}
}

// TestMoveToInboxDeduplicatesIDs: MoveEmail, CopyEmail, DeleteMessages and
// SetFlagged all dedupe their batch before delegating, so a duplicated ID is
// moved once. MoveToInbox did not: on a per-message backend the duplicate is
// refused, the PartialMoveError names the very ID that did move, movedDespite
// therefore reports nothing moved, and the decorator reindexes nothing -- the
// message stays listed in the source folder it has left on the server and
// never appears in the inbox index.
func TestMoveToInboxDeduplicatesIDs(t *testing.T) {
	runDeduplicatedMove(t, "Spam", "INBOX", "MoveToInbox", func(c mailclient.MailClient) error {
		return c.MoveToInbox([]email.ID{"m1", "m1"}, label.FromServer("Spam"))
	})
}
