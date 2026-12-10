package mailclient

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
)

var errFlagRefused = errors.New("refused")

func TestMockSetFlaggedRecordsAcceptedOnly(t *testing.T) {
	m := &MockMailClient{
		RawMessages: map[email.ID][]byte{
			"m1": []byte("From: a@example.com\r\nSubject: one\r\n\r\nbody\r\n"),
		},
		FailOnMessage: map[email.ID]error{"m2": errFlagRefused},
	}
	err := m.SetFlagged([]email.ID{"m1", "m2", "m3"}, true)
	var partial *PartialMoveError
	if !errors.As(err, &partial) {
		t.Fatalf("err = %v, want a PartialMoveError", err)
	}
	if !slices.Equal(partial.Failed, []email.ID{"m2"}) {
		t.Errorf("Failed = %v, want [m2]", partial.Failed)
	}
	if partial.What != "flagged" {
		t.Errorf("What = %q, want flagged", partial.What)
	}
	if !strings.Contains(err.Error(), "not flagged") {
		t.Errorf("err = %q, want it to say not flagged, not not moved", err)
	}
	if len(m.FlaggedEmails) != 1 || !slices.Equal(m.FlaggedEmails[0].MessageIDs, []email.ID{"m1", "m3"}) || !m.FlaggedEmails[0].Flagged {
		t.Errorf("FlaggedEmails = %+v, want one accepted record for m1,m3 flagged", m.FlaggedEmails)
	}
	if !slices.Equal(m.FlaggedIDs, []email.ID{"m1", "m3"}) || len(m.UnflaggedIDs) != 0 {
		t.Errorf("FlaggedIDs = %v UnflaggedIDs = %v, want [m1 m3] and none", m.FlaggedIDs, m.UnflaggedIDs)
	}
	summary, summaryErr := m.GetMessageSummary("m1")
	if summaryErr != nil || !summary.Flagged {
		t.Errorf("summary after flagging = %+v (%v), want Flagged", summary, summaryErr)
	}

	m.FailOnMessage = nil
	if err := m.SetFlagged([]email.ID{"m1"}, false); err != nil {
		t.Fatalf("unflagging: %v", err)
	}
	if !slices.Equal(m.UnflaggedIDs, []email.ID{"m1"}) {
		t.Errorf("UnflaggedIDs = %v, want [m1]", m.UnflaggedIDs)
	}
	summary, _ = m.GetMessageSummary("m1")
	if summary.Flagged {
		t.Error("summary after unflagging still reads flagged")
	}
}

func TestMockSetFlaggedWholeFailureRecordsNothing(t *testing.T) {
	m := &MockMailClient{FailOn: map[string]error{"SetFlagged": errFlagRefused}}
	if err := m.SetFlagged([]email.ID{"m1"}, true); !errors.Is(err, errFlagRefused) {
		t.Fatalf("err = %v, want the configured failure", err)
	}
	if len(m.FlaggedEmails) != 0 || len(m.FlaggedIDs) != 0 {
		t.Errorf("a whole failure recorded %+v / %v, want nothing", m.FlaggedEmails, m.FlaggedIDs)
	}
	if m.SetFlaggedCalls != 1 {
		t.Errorf("SetFlaggedCalls = %d, want 1", m.SetFlaggedCalls)
	}
}

// A flag recorded locally for a change the server never got would show
// a star that is not there, so the read-only decorator refuses naming
// the account, and the delegate is never asked.
func TestReadOnlySetFlaggedRefused(t *testing.T) {
	mock := &MockMailClient{}
	ro := NewReadOnlyMailClient(mock, "test-acc")
	for _, flagged := range []bool{true, false} {
		err := ro.SetFlagged([]email.ID{"m1"}, flagged)
		if !errors.Is(err, ErrReadOnlyOperationBlocked) {
			t.Errorf("SetFlagged(%v) = %v, want ErrReadOnlyOperationBlocked", flagged, err)
		}
		if !strings.Contains(err.Error(), "test-acc") {
			t.Errorf("SetFlagged(%v) error %q does not name the account", flagged, err)
		}
	}
	if mock.SetFlaggedCalls != 0 {
		t.Errorf("SetFlagged reached the delegate %d time(s)", mock.SetFlaggedCalls)
	}
}

func seedFlaggedCache(t *testing.T, dir string, ids ...email.ID) {
	t.Helper()
	raw := []byte("From: a@example.com\r\nSubject: s\r\n\r\nbody\r\n")
	for _, id := range ids {
		if err := msg.Store(cachedir.At(dir), id, raw, time.Now()); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
}

// The caching decorator records the flag for the IDs the server
// accepted and no others, in the index and in the cached summary.
func TestCheckingSetFlaggedUpdatesCacheForAcceptedOnly(t *testing.T) {
	dir := t.TempDir()
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir}, AccountCache: cachedir.At(dir)}
	client, mock := newChecking(t, cfg, true)
	seedFlaggedCache(t, dir, "m1", "m2", "m3")
	// Warm m1's parsed summary so the flag has a summary to land in.
	if _, err := msg.CachedEmail(cachedir.At(dir), "m1"); err != nil {
		t.Fatalf("warm summary: %v", err)
	}
	mock.FailOnMessage = map[email.ID]error{"m2": errFlagRefused}

	err := client.SetFlagged([]email.ID{"m1", "m2", "m3"}, true)
	if err == nil {
		t.Fatal("a partial flag change returned nil")
	}
	for id, want := range map[email.ID]bool{"m1": true, "m2": false, "m3": true} {
		info, infoErr := msg.GetInfo(cachedir.At(dir), id)
		if infoErr != nil {
			t.Fatalf("GetInfo(%s): %v", id, infoErr)
		}
		if info.Flagged != want {
			t.Errorf("%s flagged in cache = %v, want %v", id, info.Flagged, want)
		}
	}
	cached, err := msg.CachedEmail(cachedir.At(dir), "m1")
	if err != nil || !cached.Flagged {
		t.Errorf("CachedEmail(m1) flagged = %v (%v), want true", cached.Flagged, err)
	}
	summary, err := msg.ReadParsedSummary(cachedir.At(dir), "m1")
	if err != nil || !strings.Contains(string(summary), `"Flagged":true`) {
		t.Errorf("cached summary = %s (%v), want Flagged:true", summary, err)
	}
}

// Under the read-only decorator inside the caching one, a flag change
// is refused whole and the cache records nothing.
func TestCheckingSetFlaggedReadOnlyRecordsNothing(t *testing.T) {
	dir := t.TempDir()
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir}, AccountCache: cachedir.At(dir)}
	mock := &MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"}
	client := NewCheckingMailClient(NewReadOnlyMailClient(mock, "acct"), "acct", nil)
	seedFlaggedCache(t, dir, "m1")

	err := client.SetFlagged([]email.ID{"m1"}, true)
	if !errors.Is(err, ErrReadOnlyOperationBlocked) {
		t.Fatalf("err = %v, want the read-only refusal", err)
	}
	info, infoErr := msg.GetInfo(cachedir.At(dir), "m1")
	if infoErr != nil {
		t.Fatalf("GetInfo: %v", infoErr)
	}
	if info.Flagged {
		t.Error("a refused flag change was recorded in the cache")
	}
	if mock.SetFlaggedCalls != 0 {
		t.Errorf("the delegate was asked %d time(s)", mock.SetFlaggedCalls)
	}
}

func TestAcceptedIDs(t *testing.T) {
	ids := []email.ID{"m1", "m2", "m3"}
	if got := AcceptedIDs(ids, nil); !slices.Equal(got, ids) {
		t.Errorf("nil error: AcceptedIDs = %v, want all", got)
	}
	partial := &PartialMoveError{Failed: []email.ID{"m2"}, Err: errFlagRefused}
	if got := AcceptedIDs(ids, partial); !slices.Equal(got, []email.ID{"m1", "m3"}) {
		t.Errorf("partial: AcceptedIDs = %v, want [m1 m3]", got)
	}
	if got := AcceptedIDs(ids, errFlagRefused); len(got) != 0 {
		t.Errorf("whole failure: AcceptedIDs = %v, want none", got)
	}
}
