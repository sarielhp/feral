package related

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

// benchCache is a synthetic account cache of n messages spread over
// roughly 400 days, with parsed summaries stored (as a real cache holds
// after its first listing), a three-message thread at the newest end,
// and one recent lone message from Alice. Setup is excluded from the
// benchmarks' timers.
func benchCache(b *testing.B, n int) (cachedir.Account, *email.Email, *email.Email) {
	b.Helper()
	acc := cachedir.At(b.TempDir())
	batch, err := msg.NewStoreBatch(acc)
	if err != nil {
		b.Fatal(err)
	}
	ids := make([]email.ID, 0, n)
	summaries := make(map[email.ID]email.Email, n+3)
	store := func(id, refs, from string, date time.Time) {
		raw := rawOf(id, refs, from, "me@example.com", date)
		if err := batch.Store(email.ID(id), raw, date); err != nil {
			b.Fatal(err)
		}
		ids = append(ids, email.ID(id))
		addr := from
		if lo, hi := strings.Index(from, "<"), strings.LastIndex(from, ">"); lo >= 0 && hi > lo {
			addr = from[lo+1 : hi]
		}
		references := ""
		if refs != "" {
			references = "<" + refs + "@x>"
		}
		summaries[email.ID(id)] = email.Email{
			ID:         email.ID(id),
			MessageID:  email.HeaderID("<" + id + "@x>"),
			References: references,
			InReplyTo:  references,
			FromRaw:    from,
			FromEmail:  addr,
			ToRaw:      "me@example.com",
			EmailDate:  date,
		}
	}
	for i := range n {
		id := fmt.Sprintf("m%05d", i)
		date := testNow.Add(-time.Duration(n-i) * 30 * time.Minute)
		from := "Bob <bob@example.com>"
		if i%3 == 0 {
			from = "Alice <alice@example.com>"
		}
		store(id, "", from, date)
	}
	// The thread: t2 replies to t1, t3 to t2, all dated a day ago.
	for _, th := range []struct {
		id, refs string
	}{{"t1", ""}, {"t2", "t1"}, {"t3", "t2"}} {
		store(th.id, th.refs, "Alice <alice@example.com>", testNow.Add(-24*time.Hour))
	}
	if err := batch.Close(); err != nil {
		b.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acc, "INBOX", ids); err != nil {
		b.Fatal(err)
	}
	// Prime the parsed summaries beside the bodies, as listings do, so
	// the timed scans read summaries instead of parsing bodies. Written
	// directly: setup speed is not what is being measured.
	for id, em := range summaries {
		data, err := json.Marshal(em)
		if err != nil {
			b.Fatal(err)
		}
		dir := filepath.Join(acc.Path(), "messages", em.EmailDate.Format("2006/01/02"))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, string(id)+".summary.json"), data, 0o600); err != nil {
			b.Fatal(err)
		}
	}
	threadSeed := summaries["t3"]
	// m19998: 19998 is divisible by 3, so it is a recent Alice message
	// standing alone -- the fallback seed.
	loneSeed := summaries["m19998"]
	return acc, &threadSeed, &loneSeed
}

func benchOptions() Options {
	return Options{Now: testNow, OwnAddresses: map[string]bool{"me@example.com": true}}
}

// The scoped thread scan over a 20k cache: light summaries for every
// message, full loads for the three members only.
func BenchmarkConversationThread20k(b *testing.B) {
	acc, seed, _ := benchCache(b, 20000)
	opts := benchOptions()
	b.ResetTimer()
	for range b.N {
		res, err := Conversation(context.Background(), NewCacheReader(acc), seed, opts)
		if err != nil {
			b.Fatal(err)
		}
		if len(res.IDs) != 3 {
			b.Fatalf("thread IDs = %v, want 3", res.IDs)
		}
	}
}

// The scoped fallback scan: index dates skip most of the cache, full
// loads only near the window.
func BenchmarkConversationFallback20k(b *testing.B) {
	acc, _, seed := benchCache(b, 20000)
	opts := benchOptions()
	b.ResetTimer()
	for range b.N {
		res, err := Conversation(context.Background(), NewCacheReader(acc), seed, opts)
		if err != nil {
			b.Fatal(err)
		}
		if !res.Fallback {
			b.Fatal("want the sender fallback")
		}
	}
}

// The pre-scoped scan, kept as the baseline the two above are measured
// against: every cached message in full, Bcc header and all.
func BenchmarkCachedMessages20k(b *testing.B) {
	acc, _, _ := benchCache(b, 20000)
	reader := NewCacheReader(acc)
	b.ResetTimer()
	for range b.N {
		msgs, err := reader.CachedMessages(context.Background())
		if err != nil {
			b.Fatal(err)
		}
		if len(msgs) != 20003 {
			b.Fatalf("read %d messages, want 20003", len(msgs))
		}
	}
}
