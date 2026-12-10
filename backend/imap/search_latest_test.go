package imap

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/sarielhp/feral/email"
)

// subjectsOf reads summaries for ids through the accessor, in order.
func subjectsOf(t *testing.T, client *client, ids []email.ID) []string {
	t.Helper()
	out := make([]string, len(ids))
	for i, id := range ids {
		summary, err := client.GetMessageSummary(id)
		if err != nil {
			t.Fatalf("summary for %s: %v", id, err)
		}
		out[i] = summary.Subject
	}
	return out
}

// Search maps qualifiers to IMAP criteria and free text to TEXT, and
// finds matches across folders, newest first.
func TestSearchEmailsAcrossFolders(t *testing.T) {
	h := startMemServer(t)
	h.createFolder(t, "Projects")
	base := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("invoice one", "alice@example.com"), base)
	h.appendMessage(t, "INBOX", rawMessage("lunch plans", "bob@example.com"), base.Add(time.Hour))
	h.appendMessage(t, "Projects", rawMessage("invoice two", "alice@example.com"), base.Add(2*time.Hour))

	client := h.newTestClient(t)

	bySubject := mustSearch(t, client, "subject:invoice", 0)
	if got := subjectsOf(t, client, bySubject); !slices.Equal(got, []string{"invoice two", "invoice one"}) {
		t.Errorf("subject:invoice subjects = %v, want newest first across folders", got)
	}
	for _, id := range bySubject {
		ref, err := parseID(id)
		if err != nil {
			t.Fatalf("search returned an unparseable ID %q: %v", id, err)
		}
		if ref.folder != "INBOX" && ref.folder != "Projects" {
			t.Errorf("search ID %q names folder %q", id, ref.folder)
		}
	}

	byFrom := mustSearch(t, client, "from:alice", 0)
	if got := subjectsOf(t, client, byFrom); !slices.Equal(got, []string{"invoice two", "invoice one"}) {
		t.Errorf("from:alice subjects = %v", got)
	}

	byText := mustSearch(t, client, "zebra", 0)
	if len(byText) != 3 {
		t.Errorf("free-text search matched %d messages, want all 3 (zebra is in every body)", len(byText))
	}

	byPhrase := mustSearch(t, client, `subject:"invoice one"`, 0)
	if got := subjectsOf(t, client, byPhrase); !slices.Equal(got, []string{"invoice one"}) {
		t.Errorf("quoted phrase subjects = %v, want only invoice one", got)
	}

	limited := mustSearch(t, client, "invoice", 1)
	if len(limited) != 1 {
		t.Fatalf("limited search returned %d ids, want 1", len(limited))
	}
	if got := subjectsOf(t, client, limited); !slices.Equal(got, []string{"invoice two"}) {
		t.Errorf("limited search = %v, want the newest match only", got)
	}

	if none := mustSearch(t, client, "subject:no-such-thing", 0); len(none) != 0 {
		t.Errorf("no-match search returned %v", none)
	}
}

func mustSearch(t *testing.T, client *client, query string, limit int) []email.ID {
	t.Helper()
	ids, err := client.SearchEmails(query, limit)
	if err != nil {
		t.Fatalf("SearchEmails(%q): %v", query, err)
	}
	return ids
}

// LatestInboxIDs is the watcher's poll: newest UIDs first, IDs only.
func TestLatestInboxIDs(t *testing.T) {
	h := startMemServer(t)
	base := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("one", "a@example.com"), base)
	h.appendMessage(t, "INBOX", rawMessage("two", "a@example.com"), base.Add(time.Hour))
	h.appendMessage(t, "INBOX", rawMessage("three", "a@example.com"), base.Add(2*time.Hour))

	client := h.newTestClient(t)
	ids, err := client.LatestInboxIDs(context.Background(), 2)
	if err != nil {
		t.Fatalf("LatestInboxIDs: %v", err)
	}
	if got := subjectsOf(t, client, ids); !slices.Equal(got, []string{"three", "two"}) {
		t.Errorf("LatestInboxIDs(2) subjects = %v, want newest two", got)
	}

	all, err := client.LatestInboxIDs(context.Background(), 0)
	if err != nil {
		t.Fatalf("LatestInboxIDs(0): %v", err)
	}
	if len(all) != 3 {
		t.Errorf("LatestInboxIDs(0) returned %d ids, want all 3", len(all))
	}
}

// FetchLatestAccountEmails ranks the newest mail across folders by
// internal date and caches the bodies it lists.
func TestFetchLatestAccountEmails(t *testing.T) {
	h := startMemServer(t)
	h.createFolder(t, "Projects")
	base := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("inbox newest", "a@example.com"), base.Add(3*time.Hour))
	h.appendMessage(t, "INBOX", rawMessage("inbox old", "a@example.com"), base)
	h.appendMessage(t, "Projects", rawMessage("projects middle", "a@example.com"), base.Add(2*time.Hour))

	client := h.newTestClient(t)
	refs, err := client.FetchLatestAccountEmails(2)
	if err != nil {
		t.Fatalf("FetchLatestAccountEmails: %v", err)
	}
	if len(refs) != 2 {
		t.Fatalf("returned %d refs, want 2", len(refs))
	}
	if refs[0].Folder != "INBOX" || refs[1].Folder != "Projects" {
		t.Errorf("ref folders = %q, %q; want INBOX then Projects", refs[0].Folder, refs[1].Folder)
	}
	if got := subjectsOf(t, client, []email.ID{refs[0].MessageID, refs[1].MessageID}); !slices.Equal(got, []string{"inbox newest", "projects middle"}) {
		t.Errorf("subjects = %v", got)
	}
}

// InboxMessageBefore answers from INTERNALDATE: the seeded message's
// Date header says 2030, so only the server's arrival time can put it
// before a 2025 cutoff.
func TestInboxMessageBeforeUsesInternalDate(t *testing.T) {
	h := startMemServer(t)
	old := time.Date(2024, 6, 1, 9, 30, 0, 0, time.UTC)
	recent := time.Date(2026, 6, 1, 9, 30, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("ancient relay mail", "relay@example.com"), old)
	h.appendMessage(t, "INBOX", rawMessage("fresh mail", "relay@example.com"), recent)

	client := h.newTestClient(t)
	cutoff := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	entry, ok, err := client.InboxMessageBefore(context.Background(), cutoff)
	if err != nil {
		t.Fatalf("InboxMessageBefore: %v", err)
	}
	if !ok {
		t.Fatal("InboxMessageBefore found nothing before 2025, want the 2024 message")
	}
	if !entry.Received.Equal(old) {
		t.Errorf("Received = %v, want the internal date %v", entry.Received, old)
	}
	if entry.Subject != "ancient relay mail" {
		t.Errorf("Subject = %q, want ancient relay mail", entry.Subject)
	}

	// Nothing is before 2024-01-01: a clean miss, not an error.
	_, ok, err = client.InboxMessageBefore(context.Background(), time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("InboxMessageBefore(early cutoff): %v", err)
	}
	if ok {
		t.Error("InboxMessageBefore(2024-01-01) found a message, want none")
	}
}
