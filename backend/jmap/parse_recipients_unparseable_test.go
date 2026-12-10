package jmap

import (
	"strings"
	"testing"
)

// TestParseRecipientsUnparseableHeaderFails: parseRecipients builds the submission envelope, so
// a To/Cc/Bcc header that will not parse must fail the send. Continuing past
// the parse error drops that header's recipients silently: with a malformed
// To and a valid Cc the send proceeds to the Cc alone and reports success,
// although a recipient the message names was never submitted to.
func TestParseRecipientsUnparseableHeaderFails(t *testing.T) {
	c := &client{}
	raw := []byte("To: @@invalid@@\r\nCc: ok@example.com\r\nSubject: hi\r\n\r\nbody\r\n")
	rcpts, err := c.parseRecipients(raw)
	if err == nil {
		t.Fatalf("parseRecipients = %v recipients, nil error although the To header does not parse; the malformed header's recipients were silently dropped and the send would report success without them", rcpts)
	}
	if !strings.Contains(err.Error(), "To") {
		t.Fatalf("parseRecipients error = %v, want it to name the To header that did not parse", err)
	}
}
