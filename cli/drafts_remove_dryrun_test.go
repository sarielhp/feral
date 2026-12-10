package cli

import (
	"bytes"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_g"
)

// --dry-run promises no writes at all: the other by-ID local removals
// (outbox rm, snooze --forget, msg mute/unmute) report what they would do
// and change nothing. Removing a saved local draft under --dry-run must
// likewise leave the draft in place.
func TestRunDraftsRemoveDryRunKeepsDraft(t *testing.T) {
	var out, errBuf bytes.Buffer
	session := &Session{
		Config: &cfg_g.Config{DryRun: true, Paths: cfg_g.Paths{CacheRoot: t.TempDir()}},
		Out:    &out,
		Err:    &errBuf,
	}
	store := draftStore(session)
	path, err := store.Create(time.Date(2026, 9, 30, 9, 0, 0, 0, time.Local), []byte("To: a@example.com\r\nSubject: Hello\r\n\r\nbody\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := store.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("setup: entries=%v err=%v", entries, err)
	}
	// The result (an error, or a report with nil) is not what matters here:
	// under --dry-run nothing may be deleted.
	_ = runDraftsRemove(session, []string{entries[0].ID})

	after, err := store.List()
	if err != nil {
		t.Fatalf("List after dry-run remove: %v", err)
	}
	if len(after) != 1 {
		t.Errorf("dry-run remove deleted the local draft %s: %d draft(s) remain, want 1", path, len(after))
	}
}
