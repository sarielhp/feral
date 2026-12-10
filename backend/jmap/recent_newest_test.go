package jmap

import (
	"context"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
)

// RecentWith must return the newest `limit` messages overall, from
// both sides of the conversation. The fixture has m4/m1 from Alice
// and m5 (newest, +3h) / m3 from the owner to Alice. With limit 2 the
// from-Alice filter alone filled the limit and the loop broke, so the
// newest message overall (m5, the owner's own reply) was never asked
// for. Want {m5, m4}.
func TestRecentWithKeepsNewestAcrossFilters(t *testing.T) {
	noRetryDelay(t)
	server := conversationServer()
	c := faultedClient(t, server, &backendtest.FaultTransport{}, clientTimeout(0))
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	refs, err := c.RecentWith(context.Background(), "alice@example.com", []string{"me@example.com"}, since, 2)
	if err != nil {
		t.Fatal(err)
	}
	byID := refsByID(t, refs)
	if len(byID) != 2 || byID["m5"] == "" || byID["m4"] == "" {
		t.Errorf("refs = %v, want the newest two overall {m5 Inbox/Archive, m4 Inbox}", refs)
	}
}
