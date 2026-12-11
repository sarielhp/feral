package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// flagFixture is a writable one-account session with three messages,
// the second of them already flagged.
func flagFixture(t *testing.T) (*tuiModel, *mailclient.MockMailClient) {
	t.Helper()
	cfg := &cfg_g.Config{
		Accounts:     []cfg_acc.AccountConfig{{Name: "Work", Type: "jmap"}},
		Paths:        cfg_g.Paths{CacheRoot: t.TempDir()},
		AccountCache: cachedir.At(t.TempDir()),
	}
	mock := &mailclient.MockMailClient{Cfg: cfg}
	m := newTuiModel(mock, "INBOX", nil)
	rows := []email.Email{
		{ID: "m1", Subject: "one"},
		{ID: "m2", Subject: "two", Flagged: true},
		{ID: "m3", Subject: "three"},
	}
	m.emails = rows
	m.rawEmails = rows
	m.eIdx = 0
	m.selectedID = "m1"
	return m, mock
}

func pressFlagKey(t *testing.T, m *tuiModel) *tuiModel {
	t.Helper()
	mMod, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'*'}})
	tm := mMod.(*tuiModel)
	if cmd == nil {
		t.Fatal("* must dispatch a server command")
	}
	done := cmd()
	flagDone, ok := done.(bulkFlagDoneMsg)
	if !ok {
		t.Fatalf("done message = %T, want bulkFlagDoneMsg", done)
	}
	updated, _ := tm.Update(flagDone)
	return updated.(*tuiModel)
}

// * on the current message flags it on the server and in the row,
// * again unflags it, and the status line offers undo for each.
func TestFlagKeyTogglesCurrentMessage(t *testing.T) {
	m, mock := flagFixture(t)

	m = pressFlagKey(t, m)
	if !m.emails[0].Flagged {
		t.Error("row does not show the flag after *")
	}
	if !slices.Equal(mock.FlaggedIDs, []email.ID{"m1"}) {
		t.Errorf("backend flagged %v, want [m1]", mock.FlaggedIDs)
	}
	if !strings.Contains(m.saveStatus, "Flagged 1 message(s)") || !strings.Contains(m.saveStatus, "to undo") {
		t.Errorf("status = %q, want the flag count with an undo offer", m.saveStatus)
	}
	if len(m.undoStack) != 1 {
		t.Fatalf("undo stack = %d entries, want the flag change recorded", len(m.undoStack))
	}

	m = pressFlagKey(t, m)
	if m.emails[0].Flagged {
		t.Error("row still shows the flag after the second *")
	}
	if !slices.Equal(mock.UnflaggedIDs, []email.ID{"m1"}) {
		t.Errorf("backend unflagged %v, want [m1]", mock.UnflaggedIDs)
	}
}

// With messages tagged, * acts on the tagged set: any unflagged among
// them flags all of them, the untagged row is untouched, and z puts
// each message back to the flag state it had -- the already-flagged
// one stays flagged, it is not unflagged by the undo.
func TestFlagKeyTaggedSetAndUndo(t *testing.T) {
	m, mock := flagFixture(t)
	m.taggedIDs = map[email.ID]bool{"m1": true, "m2": true}

	m = pressFlagKey(t, m)
	for i, want := range []bool{true, true, false} {
		if m.emails[i].Flagged != want {
			t.Errorf("row %s flagged = %v, want %v", m.emails[i].ID, m.emails[i].Flagged, want)
		}
	}
	if len(mock.FlaggedIDs) != 2 {
		t.Fatalf("backend flagged %v, want the tagged two", mock.FlaggedIDs)
	}

	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'z'}})
	if cmd == nil {
		t.Fatal("z after a flag change must dispatch the undo")
	}
	done := cmd()
	if _, ok := done.(undoDoneMsg); !ok {
		t.Fatalf("undo done = %T, want undoDoneMsg", done)
	}
	// The reversal runs one call per direction, previously-unflagged
	// first: unflag m1, then re-flag m2.
	last := mock.FlaggedEmails[len(mock.FlaggedEmails)-1]
	previous := mock.FlaggedEmails[len(mock.FlaggedEmails)-2]
	if previous.Flagged || !slices.Equal(previous.MessageIDs, []email.ID{"m1"}) {
		t.Errorf("first reversal = %+v, want unflag m1 (it was unflagged)", previous)
	}
	if !last.Flagged || !slices.Equal(last.MessageIDs, []email.ID{"m2"}) {
		t.Errorf("second reversal = %+v, want flag m2 (it was flagged)", last)
	}
}

// A refusal from the server reverts the row the key flipped: the
// marker must never show a star the server refused.
func TestFlagKeyRefusalRevertsRow(t *testing.T) {
	m, mock := flagFixture(t)
	mock.FailOnMessage = map[email.ID]error{"m1": errors.New("refused")}

	m = pressFlagKey(t, m)
	if m.emails[0].Flagged {
		t.Error("row shows a flag the server refused")
	}
	if m.err == nil {
		t.Error("a refused flag change reported no error")
	}
	if len(m.undoStack) != 0 {
		t.Errorf("undo stack = %d, want nothing recorded for a refused flag", len(m.undoStack))
	}
}

// * in a read-only session changes nothing and says so.
func TestFlagKeyRefusedInReadOnlyMode(t *testing.T) {
	m, mock := flagFixture(t)
	m.client.Config().ReadOnly = true

	mMod, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'*'}})
	tm := mMod.(*tuiModel)
	if !onlyNoticeExpiry(cmd) {
		t.Error("* must not dispatch in read-only mode")
	}
	assertReadOnlyNotice(t, tm, "Simulated: would flag 1 message — nothing changed")
	if mock.SetFlaggedCalls != 0 {
		t.Errorf("the backend was asked %d time(s) under --read-only", mock.SetFlaggedCalls)
	}
	if tm.emails[0].Flagged {
		t.Error("the row flipped under --read-only")
	}
}

// * works from the open message too, on the message being read.
func TestFlagKeyFromMessageView(t *testing.T) {
	m, mock := flagFixture(t)
	m.mode = modeDetail
	m.selectedID = "m2" // already flagged: * unflags it

	m = pressFlagKey(t, m)
	if m.emails[1].Flagged {
		t.Error("the open message still shows flagged after *")
	}
	if !slices.Equal(mock.UnflaggedIDs, []email.ID{"m2"}) {
		t.Errorf("backend unflagged %v, want [m2]", mock.UnflaggedIDs)
	}
}
