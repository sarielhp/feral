package mailclient

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
)

// The conversation finder is a read, so the decorator chain a real client
// is built from -- Checking over ReadOnly over the backend -- must pass it
// through unchanged, like the other role interfaces. A finder the
// decorators swallowed would leave the conversation view cache-only with
// no sign anything was missing.
func TestConversationFinderThroughDecorators(t *testing.T) {
	refs := []cfg_acc.MessageFolderRef{
		{MessageID: "m1", Folder: "INBOX"},
		{MessageID: "m2", Folder: "Sent"},
	}
	backend := mockWithMessages()
	backend.ConversationRefs = refs
	backend.RecentRefs = refs
	client := accessorChain(t, backend)

	ctx := context.Background()
	got, err := client.ConversationCandidates(ctx, "m1")
	if err != nil {
		t.Fatalf("ConversationCandidates: %v", err)
	}
	if len(got) != 2 || got[0] != refs[0] || got[1] != refs[1] {
		t.Errorf("ConversationCandidates = %v, want %v intact through both decorators", got, refs)
	}
	if backend.LastConversationID != "m1" {
		t.Errorf("backend was asked for %q, want m1", backend.LastConversationID)
	}

	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	own := []string{"me@example.com"}
	got, err = client.RecentWith(ctx, "alice@example.com", own, since, 200)
	if err != nil {
		t.Fatalf("RecentWith: %v", err)
	}
	if len(got) != 2 || got[1] != refs[1] {
		t.Errorf("RecentWith = %v, want %v intact through both decorators", got, refs)
	}
	if backend.LastRecentAddr != "alice@example.com" || !backend.LastRecentSince.Equal(since) || backend.LastRecentLimit != 200 {
		t.Errorf("backend RecentWith asked addr=%q since=%v limit=%d, want alice@example.com %v 200",
			backend.LastRecentAddr, backend.LastRecentSince, backend.LastRecentLimit, since)
	}
	if len(backend.LastRecentOwn) != 1 || backend.LastRecentOwn[0] != "me@example.com" {
		t.Errorf("backend RecentWith own = %v, want [me@example.com]", backend.LastRecentOwn)
	}
}

// Reading candidates is not a mutation, so read-only must not block it,
// and a backend failure must reach the caller as an error -- the caller
// falls back to the cache on it, which needs to know the server failed
// rather than guessing from an empty answer.
func TestConversationFinderReadOnlyAndFailure(t *testing.T) {
	backend := mockWithMessages()
	backend.ConversationRefs = []cfg_acc.MessageFolderRef{{MessageID: "m1", Folder: "INBOX"}}
	ro := NewReadOnlyMailClient(backend, "test-account")
	if _, err := ro.ConversationCandidates(context.Background(), "m1"); err != nil {
		t.Errorf("ConversationCandidates under read-only = %v, want nil", err)
	}
	if _, err := ro.RecentWith(context.Background(), "a@example.com", nil, time.Time{}, 10); err != nil {
		t.Errorf("RecentWith under read-only = %v, want nil", err)
	}

	backend.FailOn = map[string]error{
		"ConversationCandidates": errBackend,
		"RecentWith":             errBackend,
	}
	if _, err := ro.ConversationCandidates(context.Background(), "m1"); !errors.Is(err, errBackend) {
		t.Errorf("ConversationCandidates failure = %v, want the backend's error", err)
	}
	if _, err := ro.RecentWith(context.Background(), "a@example.com", nil, time.Time{}, 10); !errors.Is(err, errBackend) {
		t.Errorf("RecentWith failure = %v, want the backend's error", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ro.ConversationCandidates(ctx, "m1"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled ConversationCandidates = %v, want context.Canceled", err)
	}
	if _, err := ro.RecentWith(ctx, "a@example.com", nil, time.Time{}, 10); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled RecentWith = %v, want context.Canceled", err)
	}
}
