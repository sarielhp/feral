package tui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
)

// A thread summary is built for the seed message's own account: the
// cache it reads, the client it fetches bodies through and the cache it
// stores the summary in are that account's (tui_unified.go:
// clientForAccountName "never substitutes another account's client").
// In the unified inbox the seed can belong to an account other than the
// active one, and backend IDs are per-account: the same ID in the
// active account's cache names a different message. The LLM prompt
// must never contain that other account's same-ID message.
func TestThreadSummarySeedAccountNotActive(t *testing.T) {
	m, _, srv, _ := llmThreadFixture(t, "**TL;DR**: summarized.", nil)

	// The active account (Work, the fixture's) holds a/b/c in its cache,
	// including b with body "own-text-b". The seed on screen is account
	// Other's message, which happens to share backend ID "b".
	m.Config().Accounts = append(m.Config().Accounts,
		cfg_acc.AccountConfig{Name: "Other", Username: "me@other.example"})
	seed := email.Email{
		ID:            "b",
		Account:       "Other",
		AccountIndex:  1,
		MessageID:     "<b@other.example>",
		References:    "<a@other.example> <b@other.example>",
		InReplyTo:     "<a@other.example>",
		FromRaw:       "Olga <olga@other.example>",
		Subject:       "Other thread",
		FormattedDate: "Thu, 1 Jan 2026 10:00:00 +0000",
		EmailDate:     llmThreadBase,
	}
	m.emails = []email.Email{seed}
	m.rawEmails = []email.Email{seed}
	m.currentF = UnifiedInboxFolder
	m.eIdx, m.selectedID = 0, "b"

	drain(t, m, press(m, "ctrl+t"))

	if user := srv.userText(); strings.Contains(user, "own-text-b") {
		t.Errorf("thread summary prompt contains the active account's same-ID cached message (own-text-b), not the seed's account mail:\n%s", truncateForTest(user, 400))
	}
}
