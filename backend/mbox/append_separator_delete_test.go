package mbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/email"
)

// The last message in a file at ingest time may have no trailing blank
// separator line: the parser still indexes it (its span ends at EOF). When
// the next message is later appended, its preceding blank separator line
// arrives with the appended chunk and is treated as preamble there, so the
// first message's cached body never gains that line -- while a fresh parse
// of the same file would include it. The cached copy then no longer hashes
// to the bytes in the file, and deleting that (still present) message is
// refused forever, because the metadata fast path never re-reads it.
func TestAppendSeparatorDelete(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "box.mbox")

	first := "From s@example.com Wed Sep 02 10:00:00 2026\n" +
		"From: S <s@example.com>\nSubject: one\nMessage-ID: <1@example.com>\n\nBODYONE\n"
	if err := os.WriteFile(path, []byte(first), 0600); err != nil {
		t.Fatal(err)
	}
	acct := cachedir.At(filepath.Join(dir, "cache"))
	ids, err := IngestMbox(path, acct, "box")
	if err != nil {
		t.Fatalf("first IngestMbox: %v", err)
	}
	if !slices.Equal(ids, []email.ID{"1@example.com"}) {
		t.Fatalf("first ingest ids = %v, want [1@example.com]", ids)
	}

	second := "From s@example.com Wed Sep 02 10:00:00 2026\n" +
		"From: S <s@example.com>\nSubject: two\nMessage-ID: <2@example.com>\n\nBODYTWO\n\n"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, writeErr := f.WriteString("\n" + second); writeErr != nil {
		t.Fatal(writeErr)
	}
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	ids, err = IngestMbox(path, acct, "box")
	if err != nil {
		t.Fatalf("second IngestMbox: %v", err)
	}
	if !slices.Equal(ids, []email.ID{"1@example.com", "2@example.com"}) {
		t.Fatalf("second ingest ids = %v, want [1@example.com 2@example.com]", ids)
	}

	// Both messages are listed from the file, so deleting the first -- a
	// message the file still holds, reached by the ordinary list-then-delete
	// sequence -- must succeed and rewrite the file to the survivor alone.
	if deleteErr := deleteFromMbox(path, acct, []email.ID{ids[0]}); deleteErr != nil {
		t.Fatalf("delete of a message still in the file after an append: %v", deleteErr)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != second {
		t.Fatalf("file after delete = %q, want the surviving message %q", data, second)
	}
	indexed, err := folderindex.IDs(acct, "INBOX")
	if err != nil {
		t.Fatalf("folderindex.IDs: %v", err)
	}
	if !slices.Equal(indexed, []email.ID{"2@example.com"}) {
		t.Fatalf("INBOX index after delete = %v, want [2@example.com]", indexed)
	}
	if !strings.Contains(string(data), "BODYTWO") {
		t.Fatalf("surviving file lost its body: %q", data)
	}
}
