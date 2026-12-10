package related

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

// The sender fallback counts mail the owner sent to the sender,
// which it judges from the recipient headers. A cached summary
// written before Email carried the To header has no "ToRaw" key
// (cache/msg's schema marker), and CachedEmail accepts such a
// summary as-is -- ToRaw empty -- while CachedEmailRecipient
// re-parses the body once and rewrites it. Reading through
// CachedEmail would drop an own-sent message whose only recipient
// header is To from the fallback over a cache holding such a
// summary, even though its body names the sender in To.
func TestStaleRecipientSummaryJoinsSenderFallback(t *testing.T) {
	acc := cachedir.At(t.TempDir())
	seedDate := testNow.Add(-time.Hour)
	storeRaw(t, acc, "seed", rawOf("seed", "", "Alice <alice@example.com>", "me@example.com", seedDate), seedDate)
	ownDate := testNow.Add(-30 * time.Minute)
	storeRaw(t, acc, "own", rawOf("own", "", "Me <me@example.com>", "alice@example.com", ownDate), ownDate)
	if err := folderindex.ReplaceAll(acc, "INBOX", []email.ID{"seed"}); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acc, "Sent", []email.ID{"own"}); err != nil {
		t.Fatal(err)
	}

	// Prime a current summary for "own", then strip its ToRaw key
	// to leave the summary an older binary would have written.
	if _, err := msg.CachedEmail(acc, "own"); err != nil {
		t.Fatal(err)
	}
	data, err := msg.ReadParsedSummary(acc, "own")
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "ToRaw")
	stale, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err = msg.StoreParsedSummary(acc, "own", stale); err != nil {
		t.Fatal(err)
	}

	opts := Options{Now: testNow, OwnAddresses: map[string]bool{"me@example.com": true}}
	res, err := Conversation(context.Background(), NewCacheReader(acc), cachedSeed(t, acc, "seed"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fallback {
		t.Fatalf("Fallback = false, want the sender fallback (IDs %v)", res.IDs)
	}
	wantIDs(t, res.IDs, "own", "seed")
}
