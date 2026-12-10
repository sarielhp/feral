package gmail

import (
	"context"
	"testing"
	"time"
)

// RecentWith must return the newest `limit` messages overall, from
// both sides of the conversation. The fixture has m1/m4 from Alice
// and m5 (newest) / m3 from the owner to Alice. With limit 2 the
// from-Alice query alone filled the limit and the loop broke before
// the from-owner query ran, so the owner's newest reply (m5) was
// dropped. Want {m5, m4}.
func TestRecentWithKeepsNewestAcrossQueries(t *testing.T) {
	c := convClient(t, nil)
	since := time.Unix(1793990000, 0)

	refs, err := c.RecentWith(context.Background(), "alice@example.com", []string{"me@example.com"}, since, 2)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]string{}
	for _, r := range refs {
		byID[string(r.MessageID)] = r.Folder
	}
	if len(byID) != 2 || byID["m5"] == "" || byID["m4"] == "" {
		t.Errorf("refs = %v, want the newest two overall {m5 SENT, m4 INBOX}", refs)
	}
}
