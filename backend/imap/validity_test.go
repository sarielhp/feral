package imap

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// The UIDVALIDITY invariant: recreate a folder so its UIDVALIDITY
// changes and a new message takes the old UID; an ID minted under the
// old validity must then fail as not-found and must never return the
// new message.
func TestUIDValidityChangeInvalidatesOldID(t *testing.T) {
	h := startMemServer(t)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	original := rawMessage("the original", "a@example.com")
	h.appendMessage(t, "INBOX", original, at)

	client := h.newTestClient(t)
	ids, err := client.LatestInboxIDs(context.Background(), 1)
	if err != nil {
		t.Fatalf("LatestInboxIDs: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("LatestInboxIDs returned %d ids, want 1", len(ids))
	}
	oldID := ids[0]
	oldRef, err := parseID(oldID)
	if err != nil {
		t.Fatal(err)
	}

	// Sanity: the ID resolves to the original message before recreation.
	raw, err := rawFetcher{client: client}.FetchRaw(context.Background(), oldID)
	if err != nil {
		t.Fatalf("FetchRaw before recreation: %v", err)
	}
	if string(raw) != original {
		t.Fatalf("FetchRaw before recreation returned %q, want the original", raw)
	}

	// Recreate the folder: new UIDVALIDITY, and the replacement message
	// is assigned UID 1 again -- the UID the old ID carries.
	if deleteErr := h.user.Delete("INBOX"); deleteErr != nil {
		t.Fatalf("delete INBOX: %v", deleteErr)
	}
	h.createFolder(t, "INBOX")
	replacement := rawMessage("the replacement", "a@example.com")
	h.appendMessage(t, "INBOX", replacement, at)

	// The server fetch under the old ID must fail, not return the
	// replacement that now holds its UID.
	raw, err = rawFetcher{client: client}.FetchRaw(context.Background(), oldID)
	if err == nil {
		t.Fatalf("FetchRaw(old ID) after recreation returned %q, want not-found", raw)
	}
	if !errors.Is(err, errNotFound) {
		t.Errorf("FetchRaw(old ID) error = %v, want wraps errNotFound", err)
	}
	if strings.Contains(string(raw), "replacement") {
		t.Errorf("FetchRaw(old ID) returned the replacement message: %q", raw)
	}

	// Through the accessor with a fresh cache (the old body may
	// legitimately sit in the first client's cache under the old ID --
	// it is the same message, keyed distinctly): still not-found.
	fresh := h.newTestClient(t)
	if _, freshErr := fresh.GetRawMessageContext(context.Background(), oldID); !errors.Is(freshErr, errNotFound) {
		t.Errorf("GetRawMessageContext(old ID) with a fresh cache = %v, want errNotFound", freshErr)
	}

	// The folder's new listing mints a different ID for UID 1, and that
	// ID does resolve to the replacement.
	newIDs, err := fresh.LatestInboxIDs(context.Background(), 1)
	if err != nil {
		t.Fatalf("LatestInboxIDs after recreation: %v", err)
	}
	if len(newIDs) != 1 {
		t.Fatalf("LatestInboxIDs after recreation returned %d ids, want 1", len(newIDs))
	}
	if newIDs[0] == oldID {
		t.Error("the recreated folder minted the old ID again")
	}
	newRef, err := parseID(newIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if newRef.uid != oldRef.uid {
		t.Fatalf("replacement UID = %d, want the recycled UID %d", newRef.uid, oldRef.uid)
	}
	if newRef.uidValidity == oldRef.uidValidity {
		t.Errorf("UIDVALIDITY did not change across recreation (%d)", newRef.uidValidity)
	}
	raw, err = fresh.GetRawMessageContext(context.Background(), newIDs[0])
	if err != nil {
		t.Fatalf("GetRawMessageContext(new ID): %v", err)
	}
	if string(raw) != replacement {
		t.Errorf("new ID resolved to %q, want the replacement", raw)
	}
}
