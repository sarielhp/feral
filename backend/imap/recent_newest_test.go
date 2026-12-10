package imap

import (
	"context"
	"testing"
	"time"
)

// RecentWith must return the newest `limit` messages (mailclient
// ConversationFinder: "newest first ... at most limit"). IMAP SEARCH
// returns UIDs ascending, and folderRecent/RecentWith never sorted by
// internal date, so with three Alice messages and limit 2 it kept the
// two oldest and dropped the newest.
func TestRecentWithKeepsNewestMessages(t *testing.T) {
	h := startMemServer(t)
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", convRawTest("oldest alice", "alice@example.com", "me@example.com", "o1@x", "", base), base)
	h.appendMessage(t, "INBOX", convRawTest("middle alice", "alice@example.com", "me@example.com", "o2@x", "", base.Add(time.Hour)), base.Add(time.Hour))
	h.appendMessage(t, "INBOX", convRawTest("newest alice", "alice@example.com", "me@example.com", "o3@x", "", base.Add(2*time.Hour)), base.Add(2*time.Hour))

	c := h.newTestClient(t)
	refs, err := c.RecentWith(context.Background(), "alice@example.com", []string{"me@example.com"}, base.Add(-time.Hour), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 {
		t.Fatalf("refs = %v, want 2", refs)
	}
	subjects := map[string]bool{}
	for _, r := range refs {
		head, err := c.GetMessageSummary(r.MessageID)
		if err != nil {
			t.Fatal(err)
		}
		subjects[head.Subject] = true
	}
	if !subjects["newest alice"] || !subjects["middle alice"] || subjects["oldest alice"] {
		t.Errorf("subjects = %v, want the newest two (newest+middle), not the oldest", subjects)
	}
}
