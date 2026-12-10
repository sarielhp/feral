package transfer

import (
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
)

// Two journals opened on the same account (two processes, or two movers)
// must not lose each other's entries: RecordUpload takes the file lock, so
// it must re-read the file under that lock instead of overwriting it with
// the snapshot taken when the journal was opened.
func TestJournalLostUpdate(t *testing.T) {
	acct := cachedir.At(t.TempDir())

	first, err := OpenJournal(acct)
	if err != nil {
		t.Fatal(err)
	}
	second, err := OpenJournal(acct)
	if err != nil {
		t.Fatal(err)
	}
	if recordErr := first.RecordUpload(Entry{SourceFolder: "INBOX", SourceID: "a", DestFolder: "archive"}); recordErr != nil {
		t.Fatal(recordErr)
	}
	if recordErr := second.RecordUpload(Entry{SourceFolder: "INBOX", SourceID: "b", DestFolder: "archive"}); recordErr != nil {
		t.Fatal(recordErr)
	}

	reopened, err := OpenJournal(acct)
	if err != nil {
		t.Fatal(err)
	}
	pending := reopened.Pending()
	seen := make(map[email.ID]bool, len(pending))
	for _, e := range pending {
		seen[email.ID(e.SourceID)] = true
	}
	if !seen["a"] || !seen["b"] {
		t.Fatalf("pending after both writers recorded = %v; want both a and b owed a removal", pending)
	}
}
