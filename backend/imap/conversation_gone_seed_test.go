package imap

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sarielhp/feral/mailclient"
)

// ConversationCandidates must answer ErrMessageGone for a seed the
// server no longer holds. That is the ConversationFinder contract
// ("An ID the server no longer holds answers ErrMessageGone"), and
// this function already honours it for a malformed ID and for a seed
// with no thread headers. But the two seedHeaderIDs failures that
// mean the same thing slip through untranslated: a folder the server
// no longer holds (bare EXAMINE error) and a folder recreated under a
// new UIDVALIDITY since the ID was minted (errNotFound). Both say the
// ID resolves to nothing the server holds, in a different spelling
// than every sibling path in the same function (and than the other
// backends' seed handling).
func TestConversationCandidatesGoneSeedReturnsMessageGone(t *testing.T) {
	h := startMemServer(t)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("orig", "a@example.com"), at)
	c := h.newTestClient(t)

	checkGone := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s: want ErrMessageGone, got nil", what)
			return
		}
		if !errors.Is(err, mailclient.ErrMessageGone) {
			t.Errorf("%s error = %v, want it to wrap mailclient.ErrMessageGone", what, err)
		}
	}

	// A seed naming a folder the server does not hold.
	goneID, err := mintID("GoneFolder", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.ConversationCandidates(context.Background(), goneID)
	checkGone("ConversationCandidates(gone folder seed)", err)

	// A seed whose folder was recreated under a new UIDVALIDITY.
	ids, err := c.LatestInboxIDs(context.Background(), 1)
	if err != nil || len(ids) != 1 {
		t.Fatalf("LatestInboxIDs = %v, %v; want the one message", ids, err)
	}
	if delErr := h.user.Delete("INBOX"); delErr != nil {
		t.Fatalf("delete INBOX: %v", delErr)
	}
	h.createFolder(t, "INBOX")
	h.appendMessage(t, "INBOX", rawMessage("replacement", "a@example.com"), at)
	_, err = c.ConversationCandidates(context.Background(), ids[0])
	checkGone("ConversationCandidates(UIDVALIDITY-changed seed)", err)
}
