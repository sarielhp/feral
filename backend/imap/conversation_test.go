package imap

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

func convRawTest(subject, from, to, messageID, refs string, date time.Time) string {
	s := "From: " + from + "\r\nTo: " + to + "\r\nSubject: " + subject + "\r\n"
	if messageID != "" {
		s += "Message-ID: <" + messageID + ">\r\n"
	}
	if refs != "" {
		s += "References: " + refs + "\r\nIn-Reply-To: " + refs + "\r\n"
	}
	s += "Date: " + date.Format(time.RFC1123Z) + "\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nBody.\r\n"
	return s
}

func refFolders(refs []cfg_acc.MessageFolderRef) map[string]string {
	out := make(map[string]string, len(refs))
	for _, r := range refs {
		out[string(r.MessageID)] = r.Folder
	}
	return out
}

func seedIDBySubject(t *testing.T, c *client, subject string) string {
	t.Helper()
	ids, err := c.SearchEmails("subject:"+subject, 1)
	if err != nil || len(ids) != 1 {
		t.Fatalf("seed search %q: %v %v", subject, ids, err)
	}
	return string(ids[0])
}

// The chain a -> b -> c resolves across folders by header search alone:
// b names a, c names only b, so c joins in the second round, and an
// unrelated message never appears.
func TestConversationCandidatesIMAP(t *testing.T) {
	h := startMemServer(t)
	h.createFolder(t, "Archive")
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", convRawTest("chain a", "alice@example.com", "me@example.com", "a@x", "", base), base)
	h.appendMessage(t, "Archive", convRawTest("chain b", "bob@example.com", "me@example.com", "b@x", "<a@x>", base.Add(time.Hour)), base.Add(time.Hour))
	h.appendMessage(t, "INBOX", convRawTest("chain c", "me@example.com", "alice@example.com", "c@x", "<b@x>", base.Add(2*time.Hour)), base.Add(2*time.Hour))
	h.appendMessage(t, "INBOX", convRawTest("stranger", "carol@example.com", "me@example.com", "s@x", "", base.Add(3*time.Hour)), base.Add(3*time.Hour))

	c := h.newTestClient(t)
	ctx := context.Background()
	refs, err := c.ConversationCandidates(ctx, email.ID(seedIDBySubject(t, c, "chain c")))
	if err != nil {
		t.Fatal(err)
	}
	byID := refFolders(refs)
	if len(byID) != 3 {
		t.Fatalf("refs = %v, want the three-message chain", refs)
	}
	for _, ref := range refs {
		summary, err := c.GetMessageSummary(ref.MessageID)
		if err != nil {
			t.Fatalf("candidate summary: %v", err)
		}
		_ = summary
	}
	// Folders: the Sent-side message lives in Archive.
	sawArchive := false
	for _, r := range refs {
		if r.Folder == "Archive" {
			sawArchive = true
		}
	}
	if !sawArchive {
		t.Errorf("refs = %v, want one in Archive", refs)
	}

	// A cancelled context and a gone seed both fail as errors.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.ConversationCandidates(cctx, email.ID(seedIDBySubject(t, c, "chain a"))); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled err = %v, want context.Canceled", err)
	}
	if _, err := c.ConversationCandidates(ctx, "imap1.bogus.1.1"); !errors.Is(err, mailclient.ErrMessageGone) {
		t.Errorf("bogus seed err = %v, want ErrMessageGone", err)
	}
}

func TestRecentWithIMAP(t *testing.T) {
	h := startMemServer(t)
	h.createFolder(t, "Sent")
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	since := base.Add(-time.Hour)
	h.appendMessage(t, "INBOX", convRawTest("from alice", "Alice <alice@example.com>", "me@example.com", "n1@x", "", base), base)
	h.appendMessage(t, "Sent", convRawTest("mine to alice", "me@example.com", "alice@example.com", "n2@x", "", base.Add(time.Minute)), base.Add(time.Minute))
	h.appendMessage(t, "INBOX", convRawTest("stranger to alice", "carol@example.com", "alice@example.com", "n3@x", "", base.Add(2*time.Minute)), base.Add(2*time.Minute))
	h.appendMessage(t, "INBOX", convRawTest("old alice", "alice@example.com", "me@example.com", "n4@x", "", base.Add(-60*24*time.Hour)), base.Add(-60*24*time.Hour))

	c := h.newTestClient(t)
	ctx := context.Background()
	refs, err := c.RecentWith(ctx, "alice@example.com", []string{"me@example.com"}, since, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 {
		t.Fatalf("refs = %v, want from-alice and mine-to-alice only", refs)
	}
	for _, r := range refs {
		head, err := c.GetMessageSummary(r.MessageID)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(head.Subject, "alice") {
			t.Errorf("ref subject = %q, want an alice exchange", head.Subject)
		}
	}
}
