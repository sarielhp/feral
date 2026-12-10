package imap

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/label"
)

// One oversized message in a folder is a per-message refusal, not a
// batch failure: a sync must still cache the bodies of the other
// messages the server holds (the folder index lists them all, and the
// listings read bodies from the cache a sync fills). Here the
// oversized message sits between two small ones in UID order, which
// is the order a FETCH answers in, so aborting the batch at the
// oversized literal loses the small message after it on every sync.
func TestOversizedAbortSkipsOne(t *testing.T) {
	h := startMemServer(t)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("small-before", "a@example.com"), at)
	big := "From: a@example.com\r\nSubject: big\r\n\r\n" + strings.Repeat("x", 51*1024*1024) + "\r\n"
	h.appendMessage(t, "INBOX", big, at.Add(time.Hour))
	h.appendMessage(t, "INBOX", rawMessage("small-after", "a@example.com"), at.Add(2*time.Hour))

	c := h.newTestClient(t)
	// LatestInboxIDs is newest UID first: [small-after, big, small-before].
	byUID, err := c.LatestInboxIDs(context.Background(), 0)
	if err != nil || len(byUID) != 3 {
		t.Fatalf("LatestInboxIDs = %v, %v; want 3", byUID, err)
	}
	afterID, bigID, beforeID := byUID[0], byUID[1], byUID[2]

	ids, err := c.FetchAndDownloadEmails(label.FromServer("INBOX"), "")
	if err != nil {
		t.Fatalf("FetchAndDownloadEmails: %v", err)
	}
	if len(ids) != 3 {
		t.Fatalf("sync returned %d ids, want all 3 the server holds", len(ids))
	}
	if exists, _ := msg.Exists(c.cacheDir(), beforeID); !exists {
		t.Error("small message before the oversized one was not cached by the sync")
	}
	if exists, _ := msg.Exists(c.cacheDir(), afterID); !exists {
		t.Error("small message after the oversized one was not cached by the sync: one oversized message aborted the batch and lost it")
	}
	if exists, _ := msg.Exists(c.cacheDir(), bigID); exists {
		t.Error("oversized message was cached despite exceeding the download cap")
	}
}
