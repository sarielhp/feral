package related

import (
	"context"
	"testing"
	"time"
)

// A From header that will not parse as one address falls back to
// "the address in angle brackets" (SenderAddress). When the header
// carries the same bracketed address twice --
// "Alice <alice@example.com> <alice@example.com>", as broken mailers
// write -- the fallback must still yield alice@example.com: pairing
// the first '<' with the first '>' after it gives that address,
// where spanning to the last '>' would yield the non-address
// "alice@example.com> <alice@example.com", matching no
// normally-formatted mail from Alice and collapsing the
// conversation around such a seed to the seed.
func TestSenderAddressPairsFirstBrackets(t *testing.T) {
	const raw = "Alice <alice@example.com> <alice@example.com>"
	if got := SenderAddress(raw); got != "alice@example.com" {
		t.Fatalf("SenderAddress(%q) = %q, want alice@example.com", raw, got)
	}

	seedMsg := cached("seed", "INBOX", raw, testNow.Add(-time.Hour))
	seedMsg.Email.FromEmail = "alice@example.com"
	other := cached("other", "INBOX", "alice@example.com", testNow.Add(-2*time.Hour))
	seed := seedMsg.Email
	res, err := Conversation(context.Background(), fakeReader{[]CachedMessage{seedMsg, other}}, &seed, Options{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	if res.Sender != "alice@example.com" {
		t.Errorf("Sender = %q, want alice@example.com", res.Sender)
	}
	wantIDs(t, res.IDs, "other", "seed")
}
