package related

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
)

func storeRaw(t *testing.T, acc cachedir.Account, id string, raw []byte, date time.Time) {
	t.Helper()
	if err := msg.Store(acc, email.ID(id), raw, date); err != nil {
		t.Fatal(err)
	}
}

func scopedFixture(t *testing.T) (cachedir.Account, time.Time) {
	t.Helper()
	acc := cachedir.At(t.TempDir())
	base := testNow.Add(-90 * 24 * time.Hour)
	raws := map[string][]byte{
		"a": rawOf("a", "", "Alice <alice@example.com>", "me@example.com", base),
		"b": rawOf("b", "a", "Me <me@example.com>", "alice@example.com", base.Add(time.Hour)),
		"c": rawOf("c", "b", "Alice <alice@example.com>", "me@example.com", base.Add(2*time.Hour)),
		"s": rawOf("s", "", "Alice <alice@example.com>", "me@example.com", testNow.Add(-time.Hour)),
		"r": rawOf("r", "", "alice@example.com", "me@example.com", testNow.Add(-2*time.Hour)),
		"o": rawOf("o", "", "alice@example.com", "me@example.com", testNow.Add(-40*24*time.Hour)),
	}
	for id, raw := range raws {
		date := testNow.Add(-time.Hour)
		switch id {
		case "a", "b", "c":
			date = base
			if id == "b" {
				date = base.Add(time.Hour)
			}
			if id == "c" {
				date = base.Add(2 * time.Hour)
			}
		case "r":
			date = testNow.Add(-2 * time.Hour)
		case "o":
			date = testNow.Add(-40 * 24 * time.Hour)
		}
		storeRaw(t, acc, id, raw, date)
	}
	// An own-sent message addressed to Alice only in Bcc: the fallback
	// counts it, and only the full load (which reads the Bcc header)
	// can see that.
	bccRaw := []byte(fmt.Sprintf("Message-ID: <m3@x>\r\nDate: %s\r\nFrom: Me <me@example.com>\r\nTo: bob@example.com\r\nBcc: Alice <alice@example.com>\r\nSubject: note\r\n\r\nbody\r\n",
		testNow.Add(-3*time.Hour).Format(time.RFC1123Z)))
	storeRaw(t, acc, "m3", bccRaw, testNow.Add(-3*time.Hour))
	for i := range 20 {
		id := fmt.Sprintf("u%02d", i)
		storeRaw(t, acc, id, rawOf(id, "", "alice@example.com", "me@example.com", testNow.Add(-60*24*time.Hour)), testNow.Add(-60*24*time.Hour))
	}
	if err := folderindex.ReplaceAll(acc, "INBOX", []email.ID{"a", "b", "c", "s", "r", "o", "m3"}); err != nil {
		t.Fatal(err)
	}
	return acc, base
}

func cachedSeed(t *testing.T, acc cachedir.Account, id string) *email.Email {
	t.Helper()
	em, err := msg.CachedEmail(acc, email.ID(id))
	if err != nil {
		t.Fatal(err)
	}
	return em
}

// Over the real cache the scoped thread scan returns the closure and
// nothing else, and the scoped fallback scan returns the window and
// nothing else -- including the Bcc-only own-sent message, which only a
// full load can judge.
func TestScopedCacheThreadAndFallback(t *testing.T) {
	acc, _ := scopedFixture(t)
	reader := NewCacheReader(acc)
	own := Options{Now: testNow, OwnAddresses: map[string]bool{"me@example.com": true}}

	res, err := Conversation(context.Background(), reader, cachedSeed(t, acc, "c"), own)
	if err != nil {
		t.Fatal(err)
	}
	if res.Fallback {
		t.Fatal("the scoped thread scan must find the three-message thread")
	}
	wantIDs(t, res.IDs, "a", "b", "c")

	res, err = Conversation(context.Background(), reader, cachedSeed(t, acc, "s"), own)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fallback {
		t.Fatal("the seed stands alone; want the sender fallback")
	}
	wantIDs(t, res.IDs, "s", "r", "m3")
}

// A cache message linked to the thread only through a server candidate
// joins: the scoped closure is widened by the candidates' header IDs
// before the union closure runs, so y -- which names x, a message the
// cache never held -- is in the conversation around a.
func TestScopedCacheWidenedByServerCandidate(t *testing.T) {
	acc := cachedir.At(t.TempDir())
	storeRaw(t, acc, "a", rawOf("a", "", "Alice <alice@example.com>", "me@example.com", testNow.Add(-2*time.Hour)), testNow.Add(-2*time.Hour))
	storeRaw(t, acc, "y", rawOf("y", "x", "Bob <bob@example.com>", "me@example.com", testNow.Add(-time.Hour)), testNow.Add(-time.Hour))
	if err := folderindex.ReplaceAll(acc, "INBOX", []email.ID{"a", "y"}); err != nil {
		t.Fatal(err)
	}

	mock := serverMock(map[email.ID][]byte{
		"x": rawOf("x", "a", "Bob <bob@example.com>", "me@example.com", testNow.Add(-90*time.Minute)),
	})
	mock.ConversationRefs = []cfg_acc.MessageFolderRef{{MessageID: "x", Folder: "INBOX"}}

	res, err := Conversation(context.Background(), NewCacheReader(acc), cachedSeed(t, acc, "a"), withServer(mock))
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, res.IDs, "a", "x", "y")
	if res.FolderMap["y"] != "inbox" {
		t.Errorf("FolderMap[y] = %q, want its cache folder (decoded, no label list) inbox", res.FolderMap["y"])
	}
}
