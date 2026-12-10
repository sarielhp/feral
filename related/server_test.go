package related

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

var errServerBoom = errors.New("server boom")

func rawOf(messageID, refs, from, to string, date time.Time) []byte {
	head := fmt.Sprintf("Message-ID: <%s@x>\r\nDate: %s\r\nFrom: %s\r\nSubject: hi\r\n",
		messageID, date.Format(time.RFC1123Z), from)
	if to != "" {
		head += "To: " + to + "\r\n"
	}
	if refs != "" {
		head += "References: <" + refs + "@x>\r\nIn-Reply-To: <" + refs + "@x>\r\n"
	}
	return []byte(head + "\r\nbody\r\n")
}

func serverMock(raws map[email.ID][]byte) *mailclient.MockMailClient {
	return &mailclient.MockMailClient{RawMessages: raws}
}

func withServer(m *mailclient.MockMailClient) Options {
	return Options{
		Now:          testNow,
		OwnAddresses: map[string]bool{"me@example.com": true},
		Finder:       m,
		Accessor:     m,
	}
}

// The server's thread is only a source of candidates: a reply it groups
// with the seed joins when the header rule links it, a stranger it groups
// by subject does not, and the bodies it found are prefetched through
// the accessor so they are cached like any download.
func TestServerCandidatesJoinByHeaderRuleOnly(t *testing.T) {
	d := testNow.Add(-3 * time.Hour)
	a := withHeaders(cached("a", "INBOX", "Alice <alice@example.com>", d), "<a@x>", "", "")
	unrelated := withHeaders(cached("x", "INBOX", "Xu <xu@example.com>", d), "<x@x>", "", "")

	mock := serverMock(map[email.ID][]byte{
		"b": rawOf("b", "a", "Me <me@example.com>", "alice@example.com", d.Add(time.Hour)),
		"s": rawOf("s", "", "Carol <carol@example.com>", "me@example.com", d.Add(2*time.Hour)),
	})
	mock.ConversationRefs = []cfg_acc.MessageFolderRef{
		{MessageID: "b", Folder: "Sent"},
		{MessageID: "s", Folder: "INBOX"},
	}

	seed := a.Email
	res, err := Conversation(context.Background(), fakeReader{[]CachedMessage{a, unrelated}}, &seed, withServer(mock))
	if err != nil {
		t.Fatal(err)
	}
	if res.Fallback {
		t.Fatal("the server candidate makes a thread of two; the fallback must not apply")
	}
	wantIDs(t, res.IDs, "a", "b")
	if res.FolderMap["b"] != "Sent" {
		t.Errorf("FolderMap[b] = %q, want the server ref's folder Sent", res.FolderMap["b"])
	}
	if !slices.Contains(mock.PrefetchedIDs, "b") || !slices.Contains(mock.PrefetchedIDs, "s") {
		t.Errorf("PrefetchedIDs = %v, want both server candidates prefetched", mock.PrefetchedIDs)
	}
	if mock.LastConversationID != "a" {
		t.Errorf("finder was asked for %q, want the seed a", mock.LastConversationID)
	}
	if res.Warning != "" {
		t.Errorf("Warning = %q, want none on a clean server answer", res.Warning)
	}
}

// A server failure never hides the cache result: the thread the cache
// knows still opens, with the failure named in the warning and in the
// view's description. The fallback path says the same for both of its
// server asks.
func TestServerFailureFallsBackToCacheWithWarning(t *testing.T) {
	msgs := chainMsgs()
	mock := serverMock(nil)
	mock.FailOn = map[string]error{"ConversationCandidates": errServerBoom}

	seed := msgs[1].Email
	res, err := Conversation(context.Background(), fakeReader{msgs}, &seed, withServer(mock))
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, res.IDs, "a", "b", "c")
	if !strings.Contains(res.Warning, "server thread unavailable") || !strings.Contains(res.Warning, "server boom") {
		t.Errorf("Warning = %q, want it to name the server failure", res.Warning)
	}
	if !strings.Contains(res.Description, res.Warning) {
		t.Errorf("Description = %q, want the warning in the view's description", res.Description)
	}

	// Alone in the cache, the fallback's two server asks fail the same
	// way and the cache fallback still stands.
	alone := cached("seed", "INBOX", "alice@example.com", testNow.Add(-time.Hour))
	recent := cached("recent", "INBOX", "alice@example.com", testNow.Add(-2*time.Hour))
	mock.FailOn["RecentWith"] = errServerBoom
	seed = alone.Email
	res, err = Conversation(context.Background(), fakeReader{[]CachedMessage{alone, recent}}, &seed, withServer(mock))
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, res.IDs, "seed", "recent")
	if !strings.Contains(res.Warning, "server thread unavailable") || !strings.Contains(res.Warning, "server recent mail unavailable") {
		t.Errorf("Warning = %q, want both server failures named", res.Warning)
	}
}

// The fallback unions RecentWith with the cache and holds the server's
// candidates to the same window, sender and own-address checks -- a
// candidate from before the window stays out.
func TestServerRecentWithUnionsIntoFallback(t *testing.T) {
	seedMsg := cached("seed", "INBOX", "Alice <alice@example.com>", testNow.Add(-time.Hour))
	fromAlice := cached("from-alice", "INBOX", "alice@example.com", testNow.Add(-2*time.Hour))

	mock := serverMock(map[email.ID][]byte{
		"srv-to":  rawOf("srv-to", "", "Me <me@example.com>", "alice@example.com", testNow.Add(-30*time.Minute)),
		"srv-old": rawOf("srv-old", "", "Alice <alice@example.com>", "me@example.com", testNow.Add(-40*24*time.Hour)),
	})
	mock.RecentRefs = []cfg_acc.MessageFolderRef{
		{MessageID: "srv-to", Folder: "Sent"},
		{MessageID: "srv-old", Folder: "INBOX"},
	}

	seed := seedMsg.Email
	res, err := Conversation(context.Background(), fakeReader{[]CachedMessage{seedMsg, fromAlice}}, &seed, withServer(mock))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fallback {
		t.Fatal("want the sender fallback")
	}
	wantIDs(t, res.IDs, "seed", "from-alice", "srv-to")
	if mock.LastRecentAddr != "alice@example.com" {
		t.Errorf("RecentWith addr = %q, want alice@example.com", mock.LastRecentAddr)
	}
	if want := testNow.Add(-FallbackWindow); !mock.LastRecentSince.Equal(want) {
		t.Errorf("RecentWith since = %v, want %v", mock.LastRecentSince, want)
	}
	if mock.LastRecentLimit != MaxMessages {
		t.Errorf("RecentWith limit = %d, want %d", mock.LastRecentLimit, MaxMessages)
	}
	if len(mock.LastRecentOwn) != 1 || mock.LastRecentOwn[0] != "me@example.com" {
		t.Errorf("RecentWith own = %v, want [me@example.com]", mock.LastRecentOwn)
	}
}

func TestServerCancelledContextAborts(t *testing.T) {
	msgs := chainMsgs()
	mock := serverMock(nil)
	seed := msgs[0].Email
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Conversation(ctx, fakeReader{msgs}, &seed, withServer(mock)); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled, not a cache-only result", err)
	}
}

// ConversationWithClient wires a whole client as finder and accessor.
func TestConversationWithClient(t *testing.T) {
	msgs := chainMsgs()
	mock := serverMock(nil)
	seed := msgs[2].Email
	res, err := ConversationWithClient(context.Background(), fakeReader{msgs}, mock, &seed, Options{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, res.IDs, "a", "b", "c")
	if mock.ConversationCalls != 1 {
		t.Errorf("ConversationCalls = %d, want the client asked once", mock.ConversationCalls)
	}
}
