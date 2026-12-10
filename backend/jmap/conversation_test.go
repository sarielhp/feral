package jmap

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/mailclient"
)

func convMessage(id, from, to, subject string, date time.Time) []byte {
	return []byte(fmt.Sprintf("Message-ID: <%s@example.com>\r\nFrom: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\n\r\nbody of %s\r\n",
		id, from, to, subject, date.Format(time.RFC1123Z), id))
}

// conversationServer is the fake with a three-message thread (m3 in
// Sent, grouped by the server with m1 in Inbox) plus a recent Alice
// exchange: m4 from Alice, m5 mine to Alice, m2 old and unrelated.
func conversationServer() *fakeJMAP {
	s := newFakeJMAP()
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	s.raw = map[string][]byte{
		"m1": convMessage("m1", "alice@example.com", "me@example.com", "hi", base),
		"m2": convMessage("m2", "carol@example.com", "me@example.com", "old", base.Add(-24*time.Hour)),
		"m3": convMessage("m3", "me@example.com", "alice@example.com", "Re: hi", base.Add(time.Hour)),
		"m4": convMessage("m4", "Alice <alice@example.com>", "me@example.com", "newer", base.Add(2*time.Hour)),
		"m5": convMessage("m5", "me@example.com", "alice@example.com", "mine", base.Add(3*time.Hour)),
	}
	s.emailThread = map[string]string{"m1": "t1", "m3": "t1"}
	s.threads = map[string][]string{"t1": {"m1", "m3"}}
	s.mailboxes = map[string][]string{
		"m1": {"mb-inbox"}, "m3": {"mb-archive"}, "m4": {"mb-inbox"}, "m5": {"mb-archive"},
	}
	s.received = map[string]time.Time{
		"m1": base, "m2": base.Add(-24 * time.Hour), "m3": base.Add(time.Hour),
		"m4": base.Add(2 * time.Hour), "m5": base.Add(3 * time.Hour),
	}
	return s
}

func refsByID(t *testing.T, refs []cfg_acc.MessageFolderRef) map[string]string {
	t.Helper()
	out := make(map[string]string, len(refs))
	for _, r := range refs {
		out[string(r.MessageID)] = r.Folder
	}
	return out
}

func TestConversationCandidatesJMAP(t *testing.T) {
	noRetryDelay(t)
	server := conversationServer()
	c := faultedClient(t, server, &backendtest.FaultTransport{}, clientTimeout(0))

	refs, err := c.ConversationCandidates(context.Background(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	byID := refsByID(t, refs)
	if len(byID) != 2 || byID["m1"] != "Inbox" || byID["m3"] != "Archive" {
		t.Errorf("refs = %v, want m1 in Inbox and m3 in Archive", refs)
	}

	// An ID the server no longer holds is gone, not an empty thread.
	if _, err := c.ConversationCandidates(context.Background(), "absent"); !errors.Is(err, mailclient.ErrMessageGone) {
		t.Errorf("absent seed err = %v, want ErrMessageGone", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.ConversationCandidates(ctx, "m1"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled err = %v, want context.Canceled", err)
	}
}

func TestRecentWithJMAP(t *testing.T) {
	noRetryDelay(t)
	server := conversationServer()
	c := faultedClient(t, server, &backendtest.FaultTransport{}, clientTimeout(0))
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	refs, err := c.RecentWith(context.Background(), "alice@example.com", []string{"me@example.com"}, since, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 4 {
		t.Fatalf("refs = %v, want m1, m4 (from Alice) and m3, m5 (mine to Alice)", refs)
	}
	byID := refsByID(t, refs)
	if byID["m1"] != "Inbox" || byID["m4"] != "Inbox" || byID["m5"] != "Archive" || byID["m3"] != "Archive" {
		t.Errorf("refs = %v, want folders Inbox, Inbox, Archive, Archive", refs)
	}
	if _, held := byID["m2"]; held {
		t.Errorf("refs = %v, want m2 (old, from Carol) absent", refs)
	}
	// The limit bounds the union.
	refs, err = c.RecentWith(context.Background(), "alice@example.com", []string{"me@example.com"}, since, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 {
		t.Errorf("limit 2 gave %d refs, want 2", len(refs))
	}
}
