package mbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

// A file can be read while a writer is still appending to it: the appended
// chunk at read time ends mid-message. Ingesting that state is harmless only
// if the cache converges once the writer finishes. Currently the append
// path parses the partial trailing span as a complete message and records
// the metadata at its size, so when the rest of the message arrives it is
// parsed as preamble and discarded: the cached body stays truncated
// forever (and the metadata fast path never re-reads it).
func TestPartialAppendResumes(t *testing.T) {
	render := func(mid, subject, body string) string {
		return "From s@example.com Wed Sep 02 10:00:00 2026\n" +
			"From: S <s@example.com>\nSubject: " + subject + "\n" +
			"Message-ID: <" + mid + ">\nDate: Wed, 02 Sep 2026 10:00:00 +0000\n\n" +
			body + "\n\n"
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "box.mbox")
	if err := os.WriteFile(path, []byte(render("1@example.com", "one", "BODYONE")), 0600); err != nil {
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

	appendBytes := func(s string) {
		f, openErr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		if openErr != nil {
			t.Fatal(openErr)
		}
		defer func() { _ = f.Close() }()
		if _, writeErr := f.WriteString(s); writeErr != nil {
			t.Fatal(writeErr)
		}
	}

	// A writer still delivering the second message: its first chunk ends
	// mid-body. Reading now (whatever it returns) must not lose the rest.
	partial := "From s@example.com Wed Sep 02 10:00:00 2026\n" +
		"From: S <s@example.com>\nSubject: two\nMessage-ID: <2@example.com>\n\nBODYTWO-PAR"
	appendBytes(partial)
	_, _ = IngestMbox(path, acct, "box")

	// The writer finishes the message.
	appendBytes("TIAL-END\n\n")

	ids, err = IngestMbox(path, acct, "box")
	if err != nil {
		t.Fatalf("IngestMbox after the append completed: %v", err)
	}
	if !slices.Equal(ids, []email.ID{"1@example.com", "2@example.com"}) {
		t.Fatalf("ids after the append completed = %v, want [1@example.com 2@example.com]", ids)
	}
	raw, err := msg.Read(acct, "2@example.com")
	if err != nil {
		t.Fatalf("read cached second message: %v", err)
	}
	if !strings.Contains(string(raw), "BODYTWO-PARTIAL-END") {
		t.Fatalf("cached second message = %q, want the complete body BODYTWO-PARTIAL-END: the tail delivered after the mid-message read was lost", raw)
	}
}
