package tui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// readOnlyNoticeModel is a read-only list with n messages.
func readOnlyNoticeModel(t *testing.T, n int) *tuiModel {
	t.Helper()
	cfg := &cfg_g.Config{ReadOnly: true, SelectedAccount: "work", Accounts: []cfg_acc.AccountConfig{
		{Name: "work", Type: "gmail", ReadOnly: true},
	}, Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir())}
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg}, "INBOX", nil)
	m.cfg = cfg
	m.width, m.height = 120, 24
	for i := range n {
		em := email.Email{ID: email.ID("m"), Subject: "x"}
		em.ID = email.ID("m" + string(rune('a'+i)))
		m.emails = append(m.emails, em)
	}
	m.rawEmails = m.emails
	if n > 0 {
		m.eIdx = 0
		m.selectedID = m.emails[0].ID
	}
	return m
}

// assertReadOnlyNotice is the read-only outcome the list shows: a notice
// naming the action and count, never an error banner with a retry offer.
func assertReadOnlyNotice(t *testing.T, m *tuiModel, want string) {
	t.Helper()
	if m.showError || m.err != nil {
		t.Errorf("read-only outcome is an error (%v), want a notice", m.err)
	}
	if m.notice != want {
		t.Fatalf("notice = %q, want %q", m.notice, want)
	}
	screen := screenText(m)
	if !strings.Contains(screen, want) {
		t.Errorf("screen lacks %q:\n%s", want, screen)
	}
	if strings.Contains(screen, "Press R to retry") || strings.Contains(screen, "Error:") {
		t.Errorf("screen still offers a retry as an error:\n%s", screen)
	}
}

// Archive under --read-only, one message and a tagged dozen, names the
// action and how many.
func TestReadOnlyWould_Archive(t *testing.T) {
	m := readOnlyNoticeModel(t, 1)
	m2, _ := m.archiveCurrentEmail()
	assertReadOnlyNotice(t, m2.(*tuiModel), "Simulated: would archive 1 message — nothing changed")

	m = readOnlyNoticeModel(t, 12)
	for _, e := range m.emails {
		m.taggedIDs = appendTagged(m.taggedIDs, e.ID)
	}
	m2, _ = m.bulkArchiveTagged()
	assertReadOnlyNotice(t, m2.(*tuiModel), "Simulated: would archive 12 messages — nothing changed")
}

func appendTagged(set map[email.ID]bool, id email.ID) map[email.ID]bool {
	if set == nil {
		set = map[email.ID]bool{}
	}
	set[id] = true
	return set
}

// A ;a move under --read-only (and under --dry-run) names the count and
// the destination as typed.
func TestReadOnlyWould_Move(t *testing.T) {
	m := readOnlyNoticeModel(t, 3)
	for _, e := range m.emails {
		m.taggedIDs = appendTagged(m.taggedIDs, e.ID)
	}
	m2, _ := m.executeAccountMove("work:INBOX")
	assertReadOnlyNotice(t, m2.(*tuiModel), "Simulated: would move 3 to work:INBOX — nothing changed")

	m = readOnlyNoticeModel(t, 2)
	m.cfg.DryRun = true
	m.client.(*mailclient.MockMailClient).Cfg.DryRun = true
	for _, e := range m.emails {
		m.taggedIDs = appendTagged(m.taggedIDs, e.ID)
	}
	m2, _ = m.executeAccountMove("INBOX")
	assertReadOnlyNotice(t, m2.(*tuiModel), "Simulated: would move 2 to INBOX — nothing changed")
}

// Flag and snooze under --read-only name themselves, as the simulated
// banner never did.
func TestReadOnlyWould_FlagAndSnooze(t *testing.T) {
	m := readOnlyNoticeModel(t, 1)
	m2, _ := m.toggleFlagCurrentEmail()
	assertReadOnlyNotice(t, m2.(*tuiModel), "Simulated: would flag 1 message — nothing changed")

	m = readOnlyNoticeModel(t, 1)
	m2, _ = m.beginSnooze()
	assertReadOnlyNotice(t, m2.(*tuiModel), "Simulated: would snooze 1 message — nothing changed")
	if m2.(*tuiModel).inSnoozePrompt {
		t.Errorf("snooze prompt opened under read-only")
	}
}
