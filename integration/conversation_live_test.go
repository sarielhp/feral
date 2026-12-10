package integration

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/related"
	"github.com/sarielhp/feral/testenv"
)

// liveAccountVar names the account a live test runs against, with no
// default: the account is a deliberate choice, never whatever happens
// to be selected.
const liveAccountVar = "FERAL_LIVE_ACCOUNT"

// conversationCanarySubject is the six-message thread built by hand
// across the Gmail and Outlook test accounts on 2026-12-09: two
// messages sent by the Gmail account sit in its SENT, four replies
// from the Outlook account sit in its INBOX, and every message names
// its predecessors in References/In-Reply-To.
const conversationCanarySubject = "feral thread canary 2026-12-09"

// TestLiveConversationCanaryThread is the read-only live reproduction
// of the conversation view (V) leaving one message of that thread
// out: it finds the thread by subject on the named account, then
// runs the lookup V uses -- related.Thread with the client as both
// server-candidate finder and accessor -- on one INBOX message of
// it, and asserts every message the subject search found comes
// back.
//
//	FERAL_LIVE=1 FERAL_LIVE_ACCOUNT=gmail_test \
//	    go test ./integration/ -run TestLiveConversationCanaryThread -v -count=1
func TestLiveConversationCanaryThread(t *testing.T) {
	config := liveConfig(t)
	name := testenv.Getenv(t, liveAccountVar)
	if name == "" {
		t.Skipf("%s must name the account; there is deliberately no default", liveAccountVar)
	}
	acc, found := findAccount(config, name)
	if !found {
		t.Fatalf("account %q is not configured", name)
	}
	// readOnlyClientFor forces read-only mode, points the cache at a
	// t.TempDir(), selects the account, and verifies the read-only
	// layer structurally before any network call.
	client := readOnlyClientFor(t, config, acc)
	if err := client.Validate(); err != nil {
		t.Skipf("account %q not reachable: %v", acc.Name, err)
	}
	ctx := context.Background()
	searcher, ok := any(client).(mailclient.EmailSearcher)
	if !ok {
		t.Skip("client does not implement mailclient.EmailSearcher")
	}
	foundIDs, err := searcher.SearchEmails(`subject:"`+conversationCanarySubject+`"`, 20)
	if err != nil {
		t.Fatalf("searching for %q: %v", conversationCanarySubject, err)
	}
	if len(foundIDs) == 0 {
		t.Fatalf("subject search found no messages for %q on %s", conversationCanarySubject, acc.Name)
	}
	t.Logf("subject search found %d message(s): %v", len(foundIDs), foundIDs)

	finder, ok := any(client).(mailclient.ConversationFinder)
	if !ok {
		t.Skip("client does not implement mailclient.ConversationFinder")
	}
	refs, err := finder.ConversationCandidates(ctx, foundIDs[0])
	if err != nil {
		t.Fatalf("ConversationCandidates(%s): %v", foundIDs[0], err)
	}
	for _, ref := range refs {
		t.Logf("candidate %s folder=%q", ref.MessageID, ref.Folder)
	}
	seedID := inboxCandidate(t, refs, foundIDs)
	seed, err := client.GetMessageSummaryContext(ctx, seedID)
	if err != nil {
		t.Fatalf("seed summary for %s: %v", seedID, err)
	}
	logThreadHeaders(t, "seed", seed)

	opts := related.Options{
		OwnAddresses: client.Config().OwnAddresses(),
		Finder:       finder,
		Accessor:     client,
	}
	res, err := related.Thread(ctx, related.NewCacheReader(client.Config().AccountCache), seed, opts)
	if err != nil {
		t.Fatalf("related.Thread: %v", err)
	}
	t.Logf("related.Thread returned %d/%d: %v (warning=%q folders=%v)",
		len(res.IDs), len(foundIDs), res.IDs, res.Warning, res.FolderMap)

	// Name the headers of every expected message now, after the
	// lookup, so a missing one can be told apart from one that
	// would not download or load at all.
	for _, id := range foundIDs {
		if em, err := client.GetMessageSummaryContext(ctx, id); err == nil {
			logThreadHeaders(t, "expected", em)
		} else {
			t.Logf("expected %s: summary unavailable: %v", id, err)
		}
	}

	// The subject search is a floor, not the answer: Outlook's search does
	// not read Junk Email, where it filed the Gmail half of the canary, and
	// the conversation lookup finds those too. Every match must be there.
	got := append([]string(nil), email.IDStrings(res.IDs)...)
	slices.Sort(got)
	for _, id := range email.IDStrings(foundIDs) {
		if _, ok := slices.BinarySearch(got, id); !ok {
			t.Fatalf("conversation IDs = %v, missing subject match %s (all: %v)", got, id, foundIDs)
		}
	}
}

// inboxCandidate is the first candidate the subject search found that
// the server places in INBOX: the seed V would be pressed on.
func inboxCandidate(t *testing.T, refs []cfg_acc.MessageFolderRef, found []email.ID) email.ID {
	t.Helper()
	wanted := make(map[email.ID]bool, len(found))
	for _, id := range found {
		wanted[id] = true
	}
	for _, ref := range refs {
		if wanted[ref.MessageID] && strings.EqualFold(ref.Folder, "INBOX") {
			return ref.MessageID
		}
	}
	// A provider may file the other account's mail elsewhere -- Outlook put the
	// Gmail half of the canary in Junk Email, which its search does not read --
	// so any received message of the thread will do as the seed.
	for _, ref := range refs {
		if !strings.Contains(strings.ToLower(ref.Folder), "sent") {
			return ref.MessageID
		}
	}
	t.Fatalf("no received candidate among %v; folders: %v", found, refs)
	return ""
}

// logThreadHeaders names one message's threading headers, the facts
// the header rule decides membership from.
func logThreadHeaders(t *testing.T, label string, em *email.Email) {
	t.Helper()
	t.Logf("%s %s date=%s messageID=%q references=%q inReplyTo=%q subject=%q",
		label, em.ID, em.EmailDate.Format("2006-01-02T15:04:05Z07:00"),
		em.MessageID, em.References, em.InReplyTo, em.Subject)
}
