package imap

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// A fetch for a message in a folder the server no longer holds must
// fail as not-found. errNotFound's own definition (id.go) is "the
// server no longer holds the message an ID names: the UID is gone,
// the folder is gone, or the folder's UIDVALIDITY has changed",
// wrapping os.ErrNotExist "so callers used to the cache's miss
// spelling recognise it too". fetchOneBody honours that for the UID
// gone (its own errNotFound) and for UIDVALIDITY changed
// (checkValidity), but its EXAMINE failure -- imap: NO [NONEXISTENT]
// for a gone folder -- is returned bare, so neither sentinel matches
// for the third case the definition names.
func TestFetchGoneFolderReturnsNotFound(t *testing.T) {
	h := startMemServer(t)
	h.appendMessage(t, "INBOX", rawMessage("real", "a@example.com"),
		time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC))
	c := h.newTestClient(t)

	goneID, err := mintID("GoneFolder", 1, 1)
	if err != nil {
		t.Fatal(err)
	}

	checkNotFound := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: want a not-found error, got nil", what)
		}
		if !errors.Is(err, errNotFound) {
			t.Errorf("%s error = %v, want it to wrap errNotFound (the folder is gone)", what, err)
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s error = %v, want it to wrap os.ErrNotExist", what, err)
		}
	}

	_, err = rawFetcher{client: c}.FetchRaw(context.Background(), goneID)
	checkNotFound("FetchRaw(gone folder)", err)

	_, err = c.GetRawMessageContext(context.Background(), goneID)
	checkNotFound("GetRawMessageContext(gone folder)", err)
}
