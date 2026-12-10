package imap

import (
	"strings"
	"testing"
	"time"
)

// Bughunt: collectEntries skips a folder that fails, by design, so one
// bad folder does not hide the rest of an account-wide answer. But
// when every folder fails, its callers (FetchLatestAccountEmails and
// SearchEmails) return an empty result with a nil error -- a total
// failure reported as "no mail" / "no matches". The sole folder here
// fails deterministically: its name is long enough that mintID refuses
// the ID (over the cache-filename limit), so folderLatest returns an
// error for the only folder there is.
func TestAllFoldersFailReturnsError(t *testing.T) {
	h := startMemServer(t)
	long := strings.Repeat("x", 200)
	h.createFolder(t, long)
	h.appendMessage(t, long, rawMessage("long folder mail", "a@example.com"), time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC))
	if err := h.user.Delete("INBOX"); err != nil {
		t.Fatalf("delete INBOX: %v", err)
	}

	client := h.newTestClient(t)
	refs, err := client.FetchLatestAccountEmails(10)
	if err == nil {
		t.Fatalf("FetchLatestAccountEmails with every folder failing = (%v, nil), want an error: a total failure must not read as an empty account", refs)
	}
}
