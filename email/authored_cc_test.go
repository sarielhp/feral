package email

import (
	"net/mail"
	"slices"
	"strings"
	"testing"
)

// ReplyRecipients documents that a group reply's Cc — authored or not —
// holds no address already in the To. For a reply to the user's own mail,
// BuildAuthoredReplyCC never excludes the To, so a person who was both
// addressed and Cc'd on the original is put in both To and Cc of the reply.
func TestAuthoredReplyCCExcludesTo(t *testing.T) {
	raw := "From: Me <me@example.com>\r\n" +
		"To: Alice <a@example.com>, Bob <b@example.com>\r\n" +
		"Cc: Alice <a@example.com>, Carol <c@example.com>, Me <me@example.com>\r\n" +
		"Subject: hi\r\nMessage-ID: <m1@example.com>\r\n\r\nbody\r\n"
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}

	d := BuildReplyDetails(msg, OwnSet("me@example.com"), true, true)
	if d.To != "Alice <a@example.com>, Bob <b@example.com>" {
		t.Fatalf("authored group reply To = %q", d.To)
	}
	want := []string{"Carol <c@example.com>"}
	if !slices.Equal(d.Cc, want) {
		t.Errorf("authored group reply Cc = %v, want %v (Alice is already in To)", d.Cc, want)
	}
}
