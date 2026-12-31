package tui

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// Archive one message, snooze another, z: the archive must not be undone.
func TestUIReview2_UndoAfterSnoozeDoesNotReachPast(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.keys("E") // archive m1
	moves := len(b.mock.MovedEmails)
	b.selectID(t, "m2")
	press(b.m, "H")
	typeLine(b.m, "+2h")
	settle(b.m, press(b.m, "enter"))
	if len(b.mock.MovedEmails) != moves+1 {
		t.Fatalf("snooze made %d moves, want 1: %+v", len(b.mock.MovedEmails)-moves, b.mock.MovedEmails)
	}
	b.keys("z")
	for _, mv := range b.mock.MovedEmails[moves+1:] {
		if slices.Contains(mv.MessageIDs, "m1") {
			t.Fatalf("z after a snooze undid the older archive: %+v", mv)
		}
	}
}

// A failed unspam keeps the spam's undo entry.
func TestUIReview2_FailedUnspamKeepsUndo(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.keys("S", "y")
	if len(b.m.undoStack) != 1 {
		t.Fatalf("spam recorded %d undo entries", len(b.m.undoStack))
	}
	b.mock.FailOn = map[string]error{"MoveToInbox": fmt.Errorf("server said no")}
	b.m.currentF = "Spam"
	b.m.rawEmails = []email.Email{{ID: "m1", Subject: "Note 0", FromRaw: "S <s@undo.example>", IsSpam: true}}
	b.m.rebuildVisibleEmails()
	b.selectID(t, "m1")
	b.keys("u")
	if b.m.err == nil {
		t.Fatal("the refused move was not reported")
	}
	if len(b.m.undoStack) != 1 {
		t.Fatalf("a failed unspam left %d undo entries, want 1", len(b.m.undoStack))
	}
}

// Same-date messages keep one order however the input arrives.
func TestUIReview2_SameDateOrderIsStable(t *testing.T) {
	b := undoFixture(t, "jmap")
	d := time.Date(2026, 3, 3, 9, 0, 0, 0, time.UTC)
	var base []email.Email
	for i := 0; i < 12; i++ {
		base = append(base, email.Email{ID: email.ID(fmt.Sprintf("s%02d", i)), Subject: fmt.Sprintf("Same %d", i),
			FromRaw: "A <a@x.example>", EmailDate: d, DateReceived: d})
	}
	var first []email.ID
	for round := 0; round < 6; round++ {
		in := slices.Clone(base)
		rand.New(rand.NewSource(int64(round))).Shuffle(len(in), func(i, j int) { in[i], in[j] = in[j], in[i] })
		b.m.rawEmails = in
		b.m.rebuildVisibleEmails()
		var got []email.ID
		for _, e := range b.m.emails {
			got = append(got, e.ID)
		}
		if round == 0 {
			first = got
			continue
		}
		if !slices.Equal(got, first) {
			t.Fatalf("round %d order %v differs from %v", round, got, first)
		}
	}
}

// An unspam reports itself in the TUI's words, never the CLI's lines with the
// raw message ID in them.
func TestUIReview2_UnspamStatusHasNoRawID(t *testing.T) {
	b := undoFixture(t, "jmap")
	var lines []string
	b.m.rep = NewProgramReporter(func(msg any) {
		lines = append(lines, msg.(ReportMsg).Text)
	})
	b.selectID(t, "m1")
	b.keys("u")
	for _, line := range lines {
		if strings.Contains(line, "Successfully") || strings.Contains(line, "Training message") {
			t.Errorf("unspam sent the CLI line %q to the status", line)
		}
	}
	if b.m.saveStatus != "Unspammed; moved to Inbox" {
		t.Errorf("status after unspam = %q", b.m.saveStatus)
	}
}

// The folder refresh behind an archive may fail; the archive did not, and its
// status and undo offer stay on screen.
func TestUIReview3_FailedFolderRefreshKeepsActionStatus(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.folders = []label.Item{{Name: "INBOX", FullName: "INBOX"}}
	b.mock.FailOn = map[string]error{"GetLabelItems": fmt.Errorf("connection reset")}
	b.keys("E")
	if b.m.foldersFetching {
		t.Fatal("the failed refresh never landed")
	}
	if b.m.err != nil || b.m.showError {
		t.Errorf("a failed refresh shows %v over the archive", b.m.err)
	}
	if !strings.Contains(b.m.saveStatus, "Archived") {
		t.Errorf("status = %q, want the archive's", b.m.saveStatus)
	}
}

// With no folder list to keep, the failure is shown and the notice ends.
func TestUIReview3_FailedFirstFolderFetchIsShown(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.folders, b.m.showLoad = nil, "Downloading..."
	b.m.Update(foldersLoadedMsg{err: fmt.Errorf("connection reset")})
	if b.m.err == nil || b.m.showLoad != "" {
		t.Errorf("err = %v, notice = %q; want the error and no notice", b.m.err, b.m.showLoad)
	}
}
