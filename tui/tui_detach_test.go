package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"

	tea "github.com/charmbracelet/bubbletea"
)

func detachFixtureModel(t *testing.T, detachOn bool) *tuiModel {
	t.Helper()
	m := newTuiModel(nil, "INBOX", nil)
	m.cfg = &cfg_g.Config{Prefs: cfg_g.Prefs{DetachUnread: detachOn}}
	m.height = 24
	m.width = 100
	base := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	m.rawEmails = []email.Email{
		{ID: "e0", Subject: "Root", MessageID: "<e0>", EmailDate: base, IsRead: true},
		{ID: "e1", Subject: "Re: Root", MessageID: "<e1>", InReplyTo: "<e0>", EmailDate: base.Add(time.Minute), IsRead: true},
		{ID: "e2", Subject: "Re: Root", MessageID: "<e2>", InReplyTo: "<e1>", EmailDate: base.Add(2 * time.Minute), IsRead: false},
		{ID: "e3", Subject: "Standalone Unread", MessageID: "<e3>", EmailDate: base.Add(3 * time.Minute), IsRead: false},
	}
	return m
}

func TestDetachUnread_SeparatesUnreadAndShowsPuzzleIcon(t *testing.T) {
	m := detachFixtureModel(t, true)
	m.rebuildVisibleEmails()

	// Default (!sortReverse): folded thread (e0) first, detached unread (e2, e3) below.
	if len(m.emails) != 3 {
		t.Fatalf("got %d visible rows, want 3 (collapsed e0 + detached e2 + e3)", len(m.emails))
	}
	if m.emails[0].ID != "e0" || !m.emails[0].ThreadCollapsed || m.emails[0].ThreadRepliesCount != 1 {
		t.Errorf("row 0 = %+v; want collapsed e0 with 1 read reply", m.emails[0])
	}
	if m.emails[1].ID != "e2" || !m.emails[1].ThreadDetached || m.emails[1].ThreadDepth != 0 {
		t.Errorf("row 1 = %+v; want detached e2 with ThreadDetached=true", m.emails[1])
	}
	if m.emails[2].ID != "e3" || m.emails[2].ThreadDetached {
		t.Errorf("row 2 = %+v; want standalone unread e3 with ThreadDetached=false", m.emails[2])
	}

	// Reverse sort puts detached newest unread at the top, folded threads below.
	m.sortReverse = true
	m.rebuildVisibleEmails()
	if m.emails[0].ID != "e3" || m.emails[1].ID != "e2" || m.emails[2].ID != "e0" {
		t.Errorf("reverse order = [%s %s %s]; want [e3 e2 e0]", m.emails[0].ID, m.emails[1].ID, m.emails[2].ID)
	}
}

func TestDetachUnread_LazySettleAfter30sExcludesSelected(t *testing.T) {
	m := detachFixtureModel(t, true)
	m.rebuildVisibleEmails()

	// Mark e2 read while selected on e2.
	m.eIdx = 1
	m.selectedID = "e2"
	m.noteRead("e2", true)
	m.rebuildVisibleEmails()
	if len(m.emails) != 3 || m.emails[1].ID != "e2" || !m.emails[1].IsRead {
		t.Fatalf("reading e2 must keep it detached immediately: %+v", m.emails)
	}

	// Even after 35s idle, the currently selected row stays detached.
	m.lastActivityTime = time.Now().Add(-35 * time.Second)
	res, _ := m.Update(timeTickMsg{})
	m = res.(*tuiModel)
	if !m.detachedIDs["e2"] || len(m.emails) != 3 {
		t.Fatalf("selected e2 must stay detached after 35s: detached=%v len=%d", m.detachedIDs, len(m.emails))
	}

	// Move selection to e3; before 30s e2 still stays detached.
	m.eIdx = 2
	m.selectedID = "e3"
	m.lastActivityTime = time.Now().Add(-10 * time.Second)
	res, _ = m.Update(timeTickMsg{})
	m = res.(*tuiModel)
	if !m.detachedIDs["e2"] || len(m.emails) != 3 {
		t.Fatalf("before 30s idle e2 must stay detached: detached=%v len=%d", m.detachedIDs, len(m.emails))
	}

	// After 30s idle with cursor on e3, e2 folds back into e0's thread and cursor stays on e3.
	m.lastActivityTime = time.Now().Add(-35 * time.Second)
	res, _ = m.Update(timeTickMsg{})
	m = res.(*tuiModel)
	if m.detachedIDs["e2"] {
		t.Errorf("e2 should have folded into its thread after 30s idle")
	}
	if len(m.emails) != 2 || m.emails[0].ID != "e0" || m.emails[0].ThreadRepliesCount != 2 {
		t.Errorf("after settle rows = %+v; want collapsed e0 (2 replies) and e3", m.emails)
	}
	if m.currentEmailID() != "e3" || m.eIdx != 1 {
		t.Errorf("cursor drifted: eIdx=%d id=%q; want eIdx=1 id=e3", m.eIdx, m.currentEmailID())
	}
}

func TestDetachUnread_TabAttachesAndExpandsThread(t *testing.T) {
	m := detachFixtureModel(t, true)
	m.rebuildVisibleEmails()

	m.eIdx = 1
	m.selectedID = "e2"
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = res.(*tuiModel)

	if m.detachedIDs["e2"] || !m.attachedIDs["e2"] {
		t.Fatalf("Tab should attach e2 into its thread: detached=%v attached=%v", m.detachedIDs, m.attachedIDs)
	}
	if len(m.emails) != 4 {
		t.Fatalf("expected all 4 messages visible after attaching e2, got %d", len(m.emails))
	}
	if m.emails[0].ID != "e0" || m.emails[1].ID != "e1" || m.emails[2].ID != "e2" || m.emails[3].ID != "e3" {
		t.Errorf("order = [%s %s %s %s]; want [e0 e1 e2 e3]", m.emails[0].ID, m.emails[1].ID, m.emails[2].ID, m.emails[3].ID)
	}
	if m.currentEmailID() != "e2" || m.eIdx != 2 {
		t.Errorf("cursor = (%d, %q); want (2, e2)", m.eIdx, m.currentEmailID())
	}
}

// detachOrder is the rows on screen in screen order (visibleIDs sorts).
func detachOrder(m *tuiModel) string {
	ids := make([]string, 0, len(m.emails))
	for _, em := range m.emails {
		ids = append(ids, string(em.ID))
	}
	return strings.Join(ids, ",")
}

// A second Tab on the message the first Tab attached folds it back
// out of its thread, restoring the detached order it came from.
func TestDetachUnread_SecondTabRestoresDetachedOrder(t *testing.T) {
	m := detachFixtureModel(t, true)
	m.rebuildVisibleEmails()
	m.eIdx, m.selectedID = 1, "e2"

	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = res.(*tuiModel)
	if len(m.emails) != 4 || m.currentEmailID() != "e2" {
		t.Fatalf("first Tab: %d rows, cursor %q; want the thread unfolded on e2", len(m.emails), m.currentEmailID())
	}

	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = res.(*tuiModel)
	if len(m.emails) != 3 || m.emails[0].ID != "e0" || m.emails[1].ID != "e2" || m.emails[2].ID != "e3" {
		t.Fatalf("second Tab: rows = %v, want the detached order [e0 e2 e3]", detachOrder(m))
	}
	if !m.emails[1].ThreadDetached || !m.detachedIDs["e2"] || m.attachedIDs["e2"] {
		t.Errorf("second Tab: e2 detached=%v attached=%v row=%+v; want it detached again",
			m.detachedIDs["e2"], m.attachedIDs["e2"], m.emails[1])
	}
	if m.currentEmailID() != "e2" || m.eIdx != 1 {
		t.Errorf("cursor = (%d, %q); want (1, e2)", m.eIdx, m.currentEmailID())
	}
	if !m.emails[0].ThreadCollapsed {
		t.Errorf("second Tab: e0 = %+v; want the thread folded again", m.emails[0])
	}
}

// The same restore for a detached thread root: Tab attaches the root
// and jumps it ahead of the detached mail, and a second Tab puts it
// back in the chronological detached order.
func TestDetachUnread_SecondTabOnRootRestoresDetachedOrder(t *testing.T) {
	m := newTuiModel(nil, "INBOX", nil)
	m.cfg = &cfg_g.Config{Prefs: cfg_g.Prefs{DetachUnread: true}}
	m.width, m.height = 100, 24
	base := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	m.rawEmails = []email.Email{
		{ID: "s0", Subject: "Standalone first", MessageID: "<s0>", EmailDate: base},
		{ID: "r0", Subject: "Root", MessageID: "<r0>", EmailDate: base.Add(time.Minute)},
		{ID: "r1", Subject: "Re: Root", MessageID: "<r1>", InReplyTo: "<r0>", EmailDate: base.Add(2 * time.Minute)},
	}
	m.rebuildVisibleEmails()
	if got := detachOrder(m); got != "s0,r0,r1" {
		t.Fatalf("detached order = %s, want s0,r0,r1", got)
	}
	m.eIdx, m.selectedID = 1, "r0"

	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = res.(*tuiModel)
	if got := detachOrder(m); got != "r0,s0,r1" {
		t.Fatalf("first Tab: rows = %s, want the attached root first", got)
	}

	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = res.(*tuiModel)
	if got := detachOrder(m); got != "s0,r0,r1" {
		t.Errorf("second Tab: rows = %s, want the detached order restored", got)
	}
	if m.currentEmailID() != "r0" {
		t.Errorf("cursor = %q, want r0", m.currentEmailID())
	}
}

func TestDetachUnread_ConfigOffUsesClassicThreading(t *testing.T) {
	m := detachFixtureModel(t, false)
	m.rebuildVisibleEmails()

	if len(m.emails) != 2 {
		t.Fatalf("classic threading got %d rows, want 2 (e0 + e3)", len(m.emails))
	}
	if !m.emails[0].ThreadCollapsed || !m.emails[0].ThreadHiddenUnread {
		t.Errorf("classic e0 = %+v; want collapsed with ThreadHiddenUnread=true", m.emails[0])
	}
}
