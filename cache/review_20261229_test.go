package cache

import (
	"os"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
)

func TestReviewDec29ReadConfirmation(t *testing.T) {
	account := cachedir.At(t.TempDir())
	ids := []email.ID{"m"}
	sent, err := BeginRead(account, ids, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkIDsUnread(account, ids); err != nil {
		t.Fatal(err)
	}
	// Only the first operation succeeds on the server, after the second failed.
	if err := sent.Finish(account, ids, true); err != nil {
		t.Fatal(err)
	}
	if mark, ok := LoadPendingReads(account)["m"]; !ok || mark.Read {
		t.Fatalf("unread request is no longer pending: %+v", mark)
	}
}

func TestReviewDec29NullCache(t *testing.T) {
	account := cachedir.At(t.TempDir())
	if err := os.WriteFile(readStateFile.path(account.Path()), []byte("null"), 0600); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("mark read panicked: %v", p)
		}
	}()
	if err := MarkIDsRead(account, []email.ID{"m"}, nil); err == nil {
		t.Fatal("should refuse corrupted read state")
	}
}

func TestReviewDec29SupersededRead(t *testing.T) {
	a := cachedir.At(t.TempDir())
	ids := []email.ID{"m"}
	first, err := BeginRead(a, ids, true)
	if err != nil {
		t.Fatal(err)
	}
	if unreadErr := MarkIDsUnread(a, ids); unreadErr != nil {
		t.Fatal(unreadErr)
	}
	last, err := BeginRead(a, ids, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, success := range []bool{false, true} {
		if err := first.Finish(a, ids, success); err != nil {
			t.Fatal(err)
		}
	}
	got := LoadPendingReads(a)["m"]
	if !got.Read || !got.At.Equal(last["m"].At) || got.Tries != 0 {
		t.Fatalf("overwritten newer decision: %+v", got)
	}
}
