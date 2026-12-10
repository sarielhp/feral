package outbox

import (
	"os"
	"path/filepath"
	"testing"
)

// A Release that fails partway (here the payload rename is blocked) must
// leave the entry held and retryable. moveEntry renames .json before .eml,
// so the failure leaves .json in the outbox and .eml in held/; a retry then
// refuses with "is not held" even though the payload is still held.
func TestReleasePartial(t *testing.T) {
	dir := t.TempDir()
	e, err := Enqueue(dir, "acct", []string{"a@example.com"}, "held", []byte("body"))
	if err != nil {
		t.Fatal(err)
	}
	if err := Hold(dir, e.ID); err != nil {
		t.Fatal(err)
	}
	// Block the payload's destination so the second rename fails.
	destEml := filepath.Join(dir, e.ID+".eml")
	if err := os.Mkdir(destEml, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Release(dir, e.ID); err == nil {
		t.Fatal("Release succeeded despite the payload destination being blocked")
	}
	// Clear the obstacle and retry: the entry must still be releasable.
	if err := os.Remove(destEml); err != nil {
		t.Fatal(err)
	}
	if err := Release(dir, e.ID); err != nil {
		t.Fatalf("retrying Release after clearing the obstacle: %v; want the failed Release to leave the entry held and retryable", err)
	}
	if _, raw, err := Get(dir, e.ID); err != nil || string(raw) != "body" {
		t.Fatalf("Get after retrying Release = %q, %v; want the released payload", raw, err)
	}
}
