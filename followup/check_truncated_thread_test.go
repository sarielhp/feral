package followup

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sarielhp/feral/email"
)

// A reply in the sent message's thread closes the reminder silently,
// however many later thread messages follow it. related.Thread caps its
// result at MaxMessages newest messages, so a thread with more than 200
// messages after an early reply would drop that reply from the result the
// checker inspects. A truncated thread is a partial view -- like the
// Warning case replyExists already refuses to act on -- and must never be
// read as "no reply": the reminder must not surface on it.
func TestDueTruncatedThreadIsNotNoReply(t *testing.T) {
	f := newThreadFixture(t)

	// An early reply from the other person...
	reply := rawMessage("reply-1", "Other <other@example.com>", "Re: Question",
		t0.Add(time.Hour), "In-Reply-To: <sent-1@example.com>\r\nReferences: <sent-1@example.com>\r\n")
	f.store(t, "reply-1", reply, "INBOX")

	// ...followed by more than related.MaxMessages of my own messages in
	// the same thread, which push the reply out of the newest-200 result.
	for i := 0; i < 201; i++ {
		id := fmt.Sprintf("own-%03d", i)
		f.store(t, email.ID(id), rawMessage(id, "Me <"+me+">", "Re: Question",
			t0.Add(2*time.Hour).Add(time.Duration(i)*time.Minute),
			"References: <sent-1@example.com>\r\n"), "Sent")
	}
	f.seed(t, f.sent)

	surfaced, err := f.checker().Due(context.Background(), f.sent.Due)
	if err != nil {
		t.Fatalf("Due err = %v; want the reply to settle the reminder (or the check to fail honestly), not an error", err)
	}
	if len(surfaced) != 0 {
		t.Fatalf("Due surfaced %+v; a reply is in the thread, so nothing may surface", surfaced)
	}
	for _, e := range loadEntries(t, f.root) {
		if e.Surfaced {
			t.Fatalf("record entry %+v flagged surfaced although the thread holds a reply", e)
		}
	}
}
