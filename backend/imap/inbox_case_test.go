package imap

import (
	"context"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/label"
)

// INBOX is case-insensitive in IMAP: "Inbox", "inbox" and "INBOX" name
// the one mailbox every server has, and feral's folder index already
// treats them as one (its key is the lowercased name). One message in
// that mailbox must therefore have one ID however the folder was
// spelled when it was listed: LatestInboxIDs (which always mints for
// "INBOX"), a sync spelled "Inbox" and a sync spelled "INBOX" must
// agree, the body and the server's \Seen mark must be cached under
// that ID, and the folder index must list that ID.
func TestInboxCaseCanonicalID(t *testing.T) {
	h := startMemServer(t)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("only", "a@example.com"), at, goimap.FlagSeen)

	c := h.newTestClient(t)

	latest, err := c.LatestInboxIDs(context.Background(), 0)
	if err != nil || len(latest) != 1 {
		t.Fatalf("LatestInboxIDs = %v, %v; want the one message", latest, err)
	}
	want := latest[0]

	// A sync asked for by the "Inbox" spelling (a caller may pass a
	// folder a person typed, which the server accepts for INBOX).
	bySpelling, err := c.FetchAndDownloadEmails(label.FromServer("Inbox"), "")
	if err != nil {
		t.Fatalf("FetchAndDownloadEmails(Inbox): %v", err)
	}
	if len(bySpelling) != 1 || bySpelling[0] != want {
		t.Fatalf("sync via %q minted %v, want the LatestInboxIDs ID %q for the same message", "Inbox", bySpelling, want)
	}
	if exists, _ := msg.Exists(c.cacheDir(), want); !exists {
		t.Error("body synced via \"Inbox\" is not cached under the canonical ID; the cache is split by folder spelling")
	}
	if !cache.LoadReadState(c.cacheDir())[want] {
		t.Error("server \\Seen mark synced via \"Inbox\" is not recorded under the canonical ID")
	}

	upper, err := c.FetchAndDownloadEmails(label.FromServer("INBOX"), "")
	if err != nil {
		t.Fatalf("FetchAndDownloadEmails(INBOX): %v", err)
	}
	if len(upper) != 1 || upper[0] != want {
		t.Fatalf("sync via %q minted %v, want %q", "INBOX", upper, want)
	}
	indexed, err := folderindex.IDs(c.cacheDir(), "INBOX")
	if err != nil {
		t.Fatalf("folderindex.IDs: %v", err)
	}
	if len(indexed) != 1 || indexed[0] != want {
		t.Errorf("folder index = %v, want exactly [%q]", indexed, want)
	}
}
