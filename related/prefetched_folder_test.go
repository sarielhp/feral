package related

import (
	"context"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// storingAccessor wraps the mock client the way a real backend client
// behaves under Conversation's prefetch: PrefetchMessagesContext
// downloads the bodies into the account cache (msgstore.Store), which
// caches the body but adds no folder-index entry -- the folder is
// known only from the finder's ref. GetMessageSummaryContext and
// ConversationCandidates are the mock's.
type storingAccessor struct {
	*mailclient.MockMailClient
	acc cachedir.Account
}

func (s storingAccessor) PrefetchMessagesContext(ctx context.Context, ids []email.ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		raw, ok := s.RawMessages[id]
		if !ok {
			continue
		}
		if err := msg.Store(s.acc, id, raw, email.ExtractDateOrNow(raw)); err != nil {
			return err
		}
	}
	return s.MockMailClient.PrefetchMessagesContext(ctx, ids)
}

// A server candidate that was not in the cache joins the thread by
// the header rule, and Result.FolderMap must place it under the
// folder its finder ref named ("Sent"): the saved conversation view
// relies on FolderMap to name each row's source folder, and a row
// the set does not place cannot be acted on. Prefetching stores the
// body with no folder-index entry, so the by-ID cache read comes
// back with an empty folder; the ref's folder is the only one known.
func TestPrefetchedCandidateKeepsRefFolder(t *testing.T) {
	acc := cachedir.At(t.TempDir())
	d := testNow.Add(-2 * time.Hour)
	storeRaw(t, acc, "a", rawOf("a", "", "Alice <alice@example.com>", "me@example.com", d), d)
	if err := folderindex.ReplaceAll(acc, "INBOX", []email.ID{"a"}); err != nil {
		t.Fatal(err)
	}

	mock := serverMock(map[email.ID][]byte{
		"x": rawOf("x", "a", "Me <me@example.com>", "alice@example.com", d.Add(time.Hour)),
	})
	mock.ConversationRefs = []cfg_acc.MessageFolderRef{{MessageID: "x", Folder: "Sent"}}
	client := storingAccessor{MockMailClient: mock, acc: acc}

	opts := Options{
		Now:          testNow,
		OwnAddresses: map[string]bool{"me@example.com": true},
		Finder:       client,
		Accessor:     client,
	}
	res, err := Conversation(context.Background(), NewCacheReader(acc), cachedSeed(t, acc, "a"), opts)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, res.IDs, "a", "x")
	if got := res.FolderMap["x"]; got != "Sent" {
		t.Errorf("FolderMap[x] = %q, want %q (the folder the server ref named for the prefetched candidate)", got, "Sent")
	}
}
