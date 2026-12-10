package mbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
)

// A duplicate Message-ID is given a "-1" suffix, but that generated ID can
// collide with a different message whose real Message-ID is literally
// "<dup@example.com-1>". The file then holds three messages, so the index
// must list three distinct IDs and every cached body must survive: the
// generated ID must not overwrite (or be overwritten by) the natural one.
func TestDupSuffixCollision(t *testing.T) {
	render := func(mid, subject, body string) string {
		return "From s@example.com Wed Sep 02 10:00:00 2026\n" +
			"From: S <s@example.com>\nSubject: " + subject + "\n" +
			"Message-ID: <" + mid + ">\nDate: Wed, 02 Sep 2026 10:00:00 +0000\n\n" +
			body + "\n\n"
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "box.mbox")
	content := render("dup@example.com", "first dup", "MARKER-FIRST") +
		render("dup@example.com", "second dup", "MARKER-SECOND") +
		render("dup@example.com-1", "natural", "MARKER-NATURAL")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	acct := cachedir.At(filepath.Join(dir, "cache"))

	ids, err := IngestMbox(path, acct, "box")
	if err != nil {
		t.Fatalf("IngestMbox: %v", err)
	}
	if len(ids) != 3 {
		t.Fatalf("IngestMbox ids = %v, want 3 IDs for 3 messages in the file", ids)
	}
	distinct := make(map[string]bool, len(ids))
	for _, id := range ids {
		distinct[string(id)] = true
	}
	if len(distinct) != len(ids) {
		t.Fatalf("ids = %v: an ID is listed twice, so one message in the file is lost from the index", ids)
	}

	indexed, err := folderindex.IDs(acct, "INBOX")
	if err != nil {
		t.Fatalf("folderindex.IDs: %v", err)
	}
	if len(indexed) != 3 {
		t.Fatalf("INBOX index = %v, want 3 distinct IDs matching the returned IDs %v", indexed, ids)
	}
	for _, id := range indexed {
		if !distinct[string(id)] {
			t.Fatalf("INBOX index = %v, want exactly the returned IDs %v", indexed, ids)
		}
	}

	for _, marker := range []string{"MARKER-FIRST", "MARKER-SECOND", "MARKER-NATURAL"} {
		found := 0
		for _, id := range ids {
			raw, err := msg.Read(acct, id)
			if err != nil {
				t.Fatalf("read cached %s: %v", id, err)
			}
			if strings.Contains(string(raw), marker) {
				found++
			}
		}
		if found != 1 {
			t.Fatalf("marker %s found in %d cached bodies, want exactly 1 (ids=%v): a message was overwritten by a colliding ID", marker, found, ids)
		}
	}
}
