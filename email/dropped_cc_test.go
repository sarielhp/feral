package email

import (
	"net/mail"
	"slices"
	"strings"
	"testing"
)

// A group reply's Cc is built by recipientsExcluding, which returns nil
// for the whole header when the header does not parse. One malformed token
// in Cc therefore loses every good recipient beside it, although each of
// those entries parses on its own (as ParseRecipientList salvages them).
func TestDroppedCCSalvagesGoodRecipients(t *testing.T) {
	raw := "From: Alice <a@example.com>\r\n" +
		"To: Me <me@example.com>\r\n" +
		"Cc: Carol <c@example.com>, garbage, Dave <d@example.com>\r\n" +
		"Subject: hi\r\nMessage-ID: <m2@example.com>\r\n\r\nbody\r\n"
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}

	d := BuildReplyDetails(msg, OwnSet("me@example.com"), true, false)
	want := []string{"Carol <c@example.com>", "Dave <d@example.com>"}
	if !slices.Equal(d.Cc, want) {
		t.Errorf("group reply Cc = %v, want %v (the good entries kept, the malformed one dropped)", d.Cc, want)
	}
}

// A Cc header that ParseAddresses rejects as a whole still contains
// valid recipients beside the malformed entry (here "good@example.com"
// beside "<bad>"), recoverable by the per-entry fallback
// ParseRecipientList already applies for display.
// BuildAuthoredReplyCC must keep the valid recipient instead of
// dropping the entire Cc list to nil/empty.
func TestAuthoredReplyCCKeepsValidBesideMalformed(t *testing.T) {
	raw := "From: sender@example.com\r\nTo: me@example.com\r\n" +
		"Cc: good@example.com, <bad>\r\nSubject: x\r\n\r\nbody\r\n"
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("mail.ReadMessage: %v", err)
	}
	cc := BuildAuthoredReplyCC(msg, OwnSet("me@example.com"))
	for _, a := range cc {
		if a == "good@example.com" {
			return
		}
	}
	t.Fatalf("BuildAuthoredReplyCC dropped valid recipient beside a malformed one: got Cc %q, want it to contain %q", cc, "good@example.com")
}
