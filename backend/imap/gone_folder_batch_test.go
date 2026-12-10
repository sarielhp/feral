package imap

import (
	"context"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

// A batch fetch spanning folders must not lose the valid folders to
// one gone folder. FetchRawBatch already skips a whole folder group
// whose UIDVALIDITY changed ("contributes nothing ... and the store
// reports those IDs as not returned", fetcher.go) and continues with
// the next group; a folder the server no longer holds (EXAMINE fails
// NONEXISTENT) is the same per-folder refusal and must likewise
// contribute nothing while the remaining groups are still fetched
// and cached. Here the gone folder's group comes first, so aborting
// on its EXAMINE error loses the INBOX body behind it.
func TestGoneFolderBatchSkipsGroup(t *testing.T) {
	h := startMemServer(t)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("still-here", "a@example.com"), at)

	c := h.newTestClient(t)
	ids, err := c.LatestInboxIDs(context.Background(), 0)
	if err != nil || len(ids) != 1 {
		t.Fatalf("LatestInboxIDs = %v, %v; want 1", ids, err)
	}
	inboxID := ids[0]
	goneID, err := mintID("GoneFolder", 1, 1)
	if err != nil {
		t.Fatal(err)
	}

	// Prefetch is the bulk cache-filling call: the gone ID may be
	// reported as failed (the error is not asserted here), but the
	// INBOX message the server still holds must have been fetched
	// and cached in the same call.
	_ = c.PrefetchMessagesContext(context.Background(), []email.ID{goneID, inboxID})
	if exists, _ := msg.Exists(c.cacheDir(), inboxID); !exists {
		t.Error("INBOX body was not cached: the batch aborted on the earlier gone folder instead of skipping its group")
	}
	if exists, _ := msg.Exists(c.cacheDir(), goneID); exists {
		t.Error("a body was cached for a folder the server does not hold")
	}
}
