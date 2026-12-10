package cache_test

import (
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// TestReportSpamDeduplicatesIDs: MoveEmail, CopyEmail, DeleteMessages and
// SetFlagged all dedupe their batch before delegating. ReportSpam did not:
// on a per-message backend the duplicate is refused, the PartialMoveError
// names the very ID that did move, movedDespite therefore reports nothing
// moved, and the decorator reindexes nothing -- the message stays listed in
// its source folder and never appears in Spam's index.
func TestReportSpamDeduplicatesIDs(t *testing.T) {
	runDeduplicatedMove(t, "INBOX", "Spam", "ReportSpam", func(c mailclient.MailClient) error {
		return c.ReportSpam([]email.ID{"m1", "m1"}, label.FromServer("INBOX"))
	})
}
