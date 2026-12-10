package imap

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

// One oversized message fetched on its own is reported as too large, not
// as not found. A batch fetch drains and skips it (TestOversizedAbortSkipsOne
// covers the sync); the single-message path is the one a reader hits with
// `show`, and since the batch fix made fetchBodies skip oversized bodies
// it came back as errNotFound -- the message is there, it is the cap that
// refuses it. errBodyTooLarge stays distinguishable (errors.Is) through
// the raw fetcher and through the message store's wrap.
func TestOversizedSingleFetchReportsTooLarge(t *testing.T) {
	h := startMemServer(t)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("small", "a@example.com"), at)
	big := "From: a@example.com\r\nSubject: big\r\n\r\n" + strings.Repeat("x", 51*1024*1024) + "\r\n"
	h.appendMessage(t, "INBOX", big, at.Add(time.Hour))

	c := h.newTestClient(t)
	// LatestInboxIDs is newest UID first: [big, small].
	byUID, err := c.LatestInboxIDs(context.Background(), 0)
	if err != nil || len(byUID) != 2 {
		t.Fatalf("LatestInboxIDs = %v, %v; want 2", byUID, err)
	}
	bigID, smallID := byUID[0], byUID[1]

	checkTooLarge := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: want a too-large error, got nil", what)
		}
		if !errors.Is(err, errBodyTooLarge) {
			t.Errorf("%s error = %v, want it to wrap errBodyTooLarge", what, err)
		}
		if errors.Is(err, errNotFound) || errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s error = %v, reports not-found for a message the server holds", what, err)
		}
		if strings.Contains(err.Error(), "not found") {
			t.Errorf("%s error = %v, says not found; want too large", what, err)
		}
	}

	_, err = rawFetcher{client: c}.FetchRaw(context.Background(), bigID)
	checkTooLarge("FetchRaw(big)", err)

	_, err = c.GetRawMessageContext(context.Background(), bigID)
	checkTooLarge("GetRawMessageContext(big)", err)
	if exists, _ := msg.Exists(c.cacheDir(), bigID); exists {
		t.Error("oversized message was cached despite exceeding the download cap")
	}

	// A batch fetch of the same two messages keeps skipping the oversized
	// one: no error, the small message is yielded, the big one is not.
	var yielded []email.ID
	err = rawFetcher{client: c}.FetchRawBatch(context.Background(), []email.ID{bigID, smallID}, func(id email.ID, _ []byte) error {
		yielded = append(yielded, id)
		return nil
	})
	if err != nil {
		t.Fatalf("FetchRawBatch(big, small): %v, want the oversized body skipped, not an error", err)
	}
	if len(yielded) != 1 || yielded[0] != smallID {
		t.Errorf("batch yielded %v, want only the small message %s", yielded, smallID)
	}
}
