package msg

import (
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
)

func TestThreadSummaryRoundTrip(t *testing.T) {
	account := cachedir.At(t.TempDir())
	if _, err := ReadThreadSummary(account, "abc123"); err == nil {
		t.Fatal("ReadThreadSummary on an empty cache: want an error")
	}
	if err := StoreThreadSummary(account, "abc123", "Summary covers the last 2 of 3 messages."); err != nil {
		t.Fatal(err)
	}
	got, err := ReadThreadSummary(account, "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if got != "Summary covers the last 2 of 3 messages." {
		t.Errorf("ReadThreadSummary = %q", got)
	}
	// A sibling key is a different thread's summary, not this one's.
	if _, err := ReadThreadSummary(account, "def456"); err == nil {
		t.Error("ReadThreadSummary found another key's summary")
	}
}

func TestThreadSummaryKeyCannotEscapeTheCache(t *testing.T) {
	account := cachedir.At(t.TempDir())
	for _, key := range []string{"", "../escape", "a/b", ".."} {
		if err := StoreThreadSummary(account, key, "x"); err == nil {
			t.Errorf("StoreThreadSummary(%q): want a refusal", key)
		}
		if _, err := ReadThreadSummary(account, key); err == nil {
			t.Errorf("ReadThreadSummary(%q): want a refusal", key)
		}
	}
}
