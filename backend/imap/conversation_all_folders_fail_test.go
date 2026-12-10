package imap

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/email"
)

// ConversationCandidates must report a total failure, not an empty
// thread. searchHeaderRound skips a folder whose hits cannot be
// fetched (correct for one bad folder) but tracks nothing, so when
// every folder fails it returns no error and ConversationCandidates
// answers an empty candidate list with nil -- indistinguishable from
// "the server has no thread", and related therefore shows only the
// local cache with no warning. The package's other account-wide walks
// already refuse exactly this: collectEntries (search, latest) and
// RecentWith both return an error when every folder they tried
// failed, "a total failure must not read as an empty account".
//
// The sole folder here fails deterministically in the search round:
// its name is long enough that mintID refuses the hit's ID, the same
// stand-in all_folders_fail_test.go uses for FetchLatestAccountEmails.
// Seed resolution succeeds (it mints nothing), so the failure is in
// the round itself. The seed ID is built by hand in mintID's encoding
// because mintID will not mint for this folder.
func TestConversationCandidatesAllFoldersFailReturnsError(t *testing.T) {
	h := startMemServer(t)
	long := strings.Repeat("x", 200)
	h.createFolder(t, long)
	data := h.appendMessage(t, long, rawMessage("seedmsg", "a@example.com"),
		time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC))
	if err := h.user.Delete("INBOX"); err != nil {
		t.Fatalf("delete INBOX: %v", err)
	}
	enc := base64.RawURLEncoding.EncodeToString([]byte(long))
	seed := email.ID(fmt.Sprintf("imap1.%s.%d.%d", enc, data.UIDValidity, uint32(data.UID)))

	c := h.newTestClient(t)
	refs, err := c.ConversationCandidates(context.Background(), seed)
	if err == nil {
		t.Fatalf("ConversationCandidates with every folder failing in the search round = (%v, nil), want an error: a total failure must not read as an empty thread", refs)
	}
}
