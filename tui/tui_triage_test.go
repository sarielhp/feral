package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// Triage (I): one message at a time over the list's cursor, deciding with
// the list's own actions. These tests drive it by the keys a person would
// press and check the screen, the cursor and the mock's moves.

func triageRaw(id, subject, body string) []byte {
	return []byte(fmt.Sprintf("Message-ID: <%s@x.example>\r\nDate: Mon, 20 Jul 2026 12:00:00 +0000\r\n"+
		"From: A <a@x.example>\r\nTo: Owner <o@x.example>\r\nSubject: %s\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: text/plain\r\n\r\n%s\r\n", id, subject, body))
}

func triageTestModel(t *testing.T, readOnly bool) (*tuiModel, *mailclient.MockMailClient) {
	t.Helper()
	m, mock, _ := setupTestComposeModel(t, readOnly)
	m.bk.Folders = stubFolders{
		ArchiveFn: fixedFolder("Archive"), TrashFn: fixedFolder("Trash"), SpamFn: fixedFolder("Spam"),
	}
	mock.RawMessages = map[email.ID][]byte{
		"t1": triageRaw("t1", "One", "Body one."),
		"t2": triageRaw("t2", "Two", "Body two."),
		"t3": triageRaw("t3", "Three", "Body three."),
	}
	at := time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)
	mk := func(id, subject string, mins int) email.Email {
		return email.Email{ID: email.ID(id), Subject: subject, MessageID: email.HeaderID("<" + id + "@x.example>"),
			FromRaw: "A <a@x.example>", EmailDate: at.Add(time.Duration(mins) * time.Minute)}
	}
	m.rawEmails = []email.Email{mk("t1", "One", 0), mk("t2", "Two", 1), mk("t3", "Three", 2)}
	m.rebuildVisibleEmails()
	m.eIdx, m.selectedID, m.mode = 0, "t1", modeIndex
	m.currentF = "INBOX"
	return m, mock
}

func openTriage(t *testing.T, m *tuiModel) {
	t.Helper()
	drain(t, m, press(m, "I"))
	if !m.triageOpen || m.keyScreen() != scrTriage {
		t.Fatalf("I did not open triage (open %v, screen %s)", m.triageOpen, m.keyScreen())
	}
}

// While the error bar is up, Esc dismisses it and stays in triage, so
// the footer must say that instead of "[q/Esc] leave".
func TestTriage_FooterSaysDismissWhileErrorUp(t *testing.T) {
	m, _ := triageTestModel(t, false)
	openTriage(t, m)
	if footer := strings.Join(m.triageFooterParts(), " "); !strings.Contains(footer, "[q/Esc] leave") {
		t.Fatalf("footer without an error = %q, want '[q/Esc] leave'", footer)
	}

	m.err = fmt.Errorf("simulated refusal")
	m.showError = true
	footer := strings.Join(m.triageFooterParts(), " ")
	if strings.Contains(footer, "[q/Esc] leave") {
		t.Errorf("footer with the error bar up still says Esc leaves: %q", footer)
	}
	if !strings.Contains(footer, "dismiss") {
		t.Errorf("footer with the error bar up lacks a dismiss hint: %q", footer)
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "dismiss") {
		t.Errorf("triage screen with the error bar up lacks the dismiss hint:\n%s", view)
	}
}

func triageHeader(t *testing.T, m *tuiModel, want string) {
	t.Helper()
	if view := m.View(); !strings.Contains(view, want) {
		t.Errorf("screen does not show %q:\n%s", want, view)
	}
	if m.selectedID == "" && !strings.HasPrefix(want, "Triage: INBOX -- 0 of 0") {
		t.Errorf("no message is selected, want %q", want)
	}
}

// Archive through triage moves the message on the mock, records undo from
// the done message, and shows the next message.
func TestTriage_ArchiveShowsNext(t *testing.T) {
	m, mock := triageTestModel(t, false)
	openTriage(t, m)
	triageHeader(t, m, "Triage: INBOX -- 1 of 3")
	if view := m.View(); !strings.Contains(view, "Body one.") || !strings.Contains(view, "[E] archive") {
		t.Errorf("first triage screen wrong:\n%s", view)
	}

	drain(t, m, press(m, "E"))
	if len(mock.MovedEmails) != 1 || mock.MovedEmails[0].MessageIDs[0] != "t1" ||
		mock.MovedEmails[0].DestLabel != "Archive" {
		t.Fatalf("moves = %+v; want t1 to Archive", mock.MovedEmails)
	}
	if len(m.undoStack) != 1 {
		t.Fatalf("the archive recorded %d undo entries, want 1", len(m.undoStack))
	}
	if m.selectedID != "t2" || !m.triageOpen {
		t.Fatalf("after the archive: selected %q, triage %v; want t2 shown", m.selectedID, m.triageOpen)
	}
	triageHeader(t, m, "Triage: INBOX -- 1 of 2")
	if view := m.View(); !strings.Contains(view, "Body two.") {
		t.Errorf("next message not shown:\n%s", view)
	}
}

// A decision a folder lock refuses keeps the current message, shows the
// notice, and moves nothing.
func TestTriage_RefusedActionKeepsPosition(t *testing.T) {
	m, mock := triageTestModel(t, false)
	m.lockedFolders["inbox"] = true
	openTriage(t, m)

	press(m, "E")
	if m.showError || m.selectedID != "t1" || len(m.emails) != 3 || len(mock.MovedEmails) != 0 {
		t.Fatalf("refused archive: error %v, selected %q, rows %d, moves %+v",
			m.showError, m.selectedID, len(m.emails), mock.MovedEmails)
	}
	assertReadOnlyNotice(t, m, "Simulated: would archive 1 message — nothing changed")
	if !m.triageOpen || m.triagePendingID != "" {
		t.Fatalf("triage after refusal: open %v, pending %q", m.triageOpen, m.triagePendingID)
	}
	triageHeader(t, m, "Triage: INBOX -- 1 of 3")
}

// A read-only account refuses archive in triage exactly as on the list: no
// server move, no row gone, still on the same message.
func TestTriage_ReadOnlyAccountRefusesArchive(t *testing.T) {
	m, mock := triageTestModel(t, true)
	openTriage(t, m)

	press(m, "E")
	if m.showError || len(mock.MovedEmails) != 0 || len(m.emails) != 3 {
		t.Fatalf("read-only archive: error %v, moves %+v, rows %d", m.showError, mock.MovedEmails, len(m.emails))
	}
	assertReadOnlyNotice(t, m, "Simulated: would archive 1 message — nothing changed")
	if m.selectedID != "t1" || !m.triageOpen {
		t.Fatalf("read-only archive moved triage: selected %q, open %v", m.selectedID, m.triageOpen)
	}
}

// n and Space skip forward, p goes back one, both clamped at the ends.
func TestTriage_SkipAndBack(t *testing.T) {
	m, _ := triageTestModel(t, false)
	openTriage(t, m)

	step := func(key, wantID, wantHeader string) {
		t.Helper()
		drain(t, m, press(m, key))
		if m.selectedID != email.ID(wantID) {
			t.Fatalf("%q: selected %q, want %s", key, m.selectedID, wantID)
		}
		triageHeader(t, m, wantHeader)
	}
	step("n", "t2", "Triage: INBOX -- 2 of 3")
	step(" ", "t3", "Triage: INBOX -- 3 of 3")
	// Past the last message the header ends triage instead of the
	// skip doing nothing; p comes back to the count.
	step("n", "t3", "End of triage -- p back, q leave")
	step(" ", "t3", "End of triage -- p back, q leave")
	step("p", "t2", "Triage: INBOX -- 2 of 3")
	step("p", "t1", "Triage: INBOX -- 1 of 3")
	step("p", "t1", "Triage: INBOX -- 1 of 3")
}

// Deciding the last message away reaches the end of triage, and
// the header says so with the way back and out; q still leaves.
func TestTriage_EndAfterLastDecision(t *testing.T) {
	m, _ := triageTestModel(t, false)
	openTriage(t, m)
	for range 3 {
		drain(t, m, press(m, "E"))
	}
	if len(m.emails) != 0 || m.selectedID != "" {
		t.Fatalf("after archiving all: %d rows (%q), want none left", len(m.emails), m.selectedID)
	}
	if !m.triageOpen {
		t.Fatal("triage closed itself at the end")
	}
	if view := m.View(); !strings.Contains(view, "End of triage -- p back, q leave") {
		t.Errorf("end of triage not shown:\n%s", view)
	}
	press(m, "q")
	if m.triageOpen || m.triageAtEnd {
		t.Fatalf("q did not leave a finished triage: open %v, atEnd %v", m.triageOpen, m.triageAtEnd)
	}
}

// Esc leaves to the list on the last message seen.
func TestTriage_LeavePositionsTheList(t *testing.T) {
	m, _ := triageTestModel(t, false)
	openTriage(t, m)
	drain(t, m, press(m, "n"))
	drain(t, m, press(m, "n"))

	press(m, "esc")
	if m.triageOpen || m.mode != modeIndex || m.keyScreen() != scrList {
		t.Fatalf("after Esc: triage %v, mode %d, screen %s", m.triageOpen, m.mode, m.keyScreen())
	}
	if m.eIdx != 2 || m.selectedID != "t3" {
		t.Fatalf("list cursor at %d (%q), want t3 (index 2)", m.eIdx, m.selectedID)
	}
}

// Snooze from triage asks through the prompt over triage, then advances.
func TestTriage_SnoozeAsksAndAdvances(t *testing.T) {
	m, mock := triageTestModel(t, false)
	openTriage(t, m)

	press(m, "H")
	if !m.inSnoozePrompt || m.keyScreen() != scrSnoozePrompt {
		t.Fatalf("H in triage did not open the snooze prompt (screen %s)", m.keyScreen())
	}
	typeLine(m, "+2h")
	drain(t, m, press(m, "enter"))
	if len(mock.MovedEmails) != 1 || mock.MovedEmails[0].DestLabel != "Snoozed" {
		t.Fatalf("moves = %+v; want t1 to Snoozed", mock.MovedEmails)
	}
	if !m.triageOpen || m.selectedID != "t2" {
		t.Fatalf("after the snooze: triage %v, selected %q; want t2 shown", m.triageOpen, m.selectedID)
	}
	triageHeader(t, m, "Triage: INBOX -- 1 of 2")
}

// Delete asks first, over triage; cancelling keeps the message, confirming
// deletes it and advances.
func TestTriage_DeleteConfirmsAndAdvances(t *testing.T) {
	m, mock := triageTestModel(t, false)
	openTriage(t, m)

	press(m, "d")
	if m.keyScreen() != scrRemoveConfirm {
		t.Fatalf("d in triage reached %s, want the delete confirmation", m.keyScreen())
	}
	press(m, "n") // any other key keeps the message
	if m.keyScreen() != scrTriage || m.selectedID != "t1" || len(mock.MovedEmails) != 0 {
		t.Fatalf("cancelled delete: screen %s, selected %q, moves %+v", m.keyScreen(), m.selectedID, mock.MovedEmails)
	}

	press(m, "d")
	drain(t, m, press(m, "y"))
	if len(mock.MovedEmails) != 1 || mock.MovedEmails[0].DestLabel != "Trash" {
		t.Fatalf("moves = %+v; want t1 to Trash", mock.MovedEmails)
	}
	if !m.triageOpen || m.selectedID != "t2" {
		t.Fatalf("after the delete: triage %v, selected %q; want t2 shown", m.triageOpen, m.selectedID)
	}
}

// A rebound archive key is the key triage shows and acts on; the old one
// does nothing there.
func TestTriage_FollowsTheBoundKeys(t *testing.T) {
	m, mock := triageTestModel(t, false)
	// A is the attachment finder's key now, so archive takes a free one.
	m.keyMap = rebound(t, `{"list": {"archive": "9"}}`)
	openTriage(t, m)
	if view := m.View(); !strings.Contains(view, "[9] archive") || strings.Contains(view, "[E] archive") {
		t.Fatalf("footer does not show the rebound archive key:\n%s", view)
	}
	press(m, "E")
	if m.selectedID != "t1" || len(mock.MovedEmails) != 0 {
		t.Fatalf("E still archived in triage: selected %q, moves %+v", m.selectedID, mock.MovedEmails)
	}
	drain(t, m, press(m, "9"))
	if m.selectedID != "t2" || len(mock.MovedEmails) != 1 {
		t.Fatalf("9 did not archive in triage: selected %q, moves %+v", m.selectedID, mock.MovedEmails)
	}
}

// Replying from triage opens compose, and leaving compose comes back to
// triage on the same message.
func TestTriage_ReplyReturnsToTriage(t *testing.T) {
	fsmIsolate(t)
	box := newFSMMailbox(t)
	d := newFSMDriver(t, box)
	first := d.m.selectedID

	d.press("I")
	if d.m.keyScreen() != scrTriage {
		t.Fatalf("I reached %s, want triage", d.m.keyScreen())
	}
	d.press("r")
	if d.m.keyScreen() != scrCompose {
		t.Fatalf("r in triage reached %s, want compose", d.m.keyScreen())
	}
	d.press("q")
	if d.m.keyScreen() != scrTriage || !d.m.triageOpen {
		t.Fatalf("leaving compose reached %s (triage %v), want triage", d.m.keyScreen(), d.m.triageOpen)
	}
	if d.m.selectedID != first {
		t.Errorf("back in triage on %q, want the message replied to (%q)", d.m.selectedID, first)
	}
	for p, trail := range d.seen {
		t.Errorf("%s after %q", p, trail)
	}
}

// The triage screen fits 60, 80 and 120 columns: header, body and footer
// all inside the width (the viewport would clip a wider line silently).
func TestTriage_ScreenFitsWidths(t *testing.T) {
	for _, w := range screenWidths {
		m, _ := triageTestModel(t, false)
		m.width, m.height = w, 24
		openTriage(t, m)
		view := m.View()
		for _, line := range tooWide(view, w) {
			t.Errorf("triage at %d: a line of %d cells: %q", w, len(line), line)
		}
		for _, want := range []string{"Triage: INBOX -- 1 of 3", "Body one.", "[d] delete", "[n/Space] skip", "[q/Esc] leave"} {
			if !strings.Contains(view, want) {
				t.Errorf("triage at %d does not show %q:\n%s", w, want, view)
			}
		}
	}
}

// I on an empty folder opens nothing.
func TestTriage_EmptyFolderDoesNotOpen(t *testing.T) {
	m, _ := triageTestModel(t, false)
	m.rawEmails, m.emails, m.eIdx, m.selectedID = nil, nil, 0, ""
	press(m, "I")
	if m.triageOpen || m.keyScreen() == scrTriage {
		t.Fatal("I opened triage on an empty folder")
	}
}

// Flagging in triage flags the current message on the server and in its
// row, records undo, and does not advance: the same message, still first
// of three, with the footer naming the bound flag and undo keys.
func TestTriage_FlagDoesNotAdvance(t *testing.T) {
	m, mock := triageTestModel(t, false)
	openTriage(t, m)
	if view := m.View(); !strings.Contains(view, "[*] flag") || !strings.Contains(view, "[z] undo") {
		t.Fatalf("footer does not show the bound flag and undo keys:\n%s", view)
	}

	drain(t, m, press(m, "*"))
	if !slices.Equal(mock.FlaggedIDs, []email.ID{"t1"}) {
		t.Fatalf("backend flagged %v, want [t1]", mock.FlaggedIDs)
	}
	if !m.emails[0].Flagged || len(mock.MovedEmails) != 0 || len(m.undoStack) != 1 {
		t.Fatalf("row flagged %v, moves %+v, undo entries %d; want the marker only",
			m.emails[0].Flagged, mock.MovedEmails, len(m.undoStack))
	}
	if !m.triageOpen || m.selectedID != "t1" || m.eIdx != 0 || len(m.emails) != 3 {
		t.Fatalf("flagging advanced triage: open %v, selected %q at %d of %d rows",
			m.triageOpen, m.selectedID, m.eIdx, len(m.emails))
	}
	triageHeader(t, m, "Triage: INBOX -- 1 of 3")

	drain(t, m, press(m, "*"))
	if m.emails[0].Flagged || !slices.Equal(mock.UnflaggedIDs, []email.ID{"t1"}) || m.selectedID != "t1" {
		t.Fatalf("second *: flagged %v, backend unflagged %v, selected %q; want unflagged, still here",
			m.emails[0].Flagged, mock.UnflaggedIDs, m.selectedID)
	}
}

// A read-only account refuses flagging in triage as on the list: no server
// call, no marker, still on the same message.
func TestTriage_FlagRefusedReadOnly(t *testing.T) {
	m, mock := triageTestModel(t, true)
	openTriage(t, m)

	press(m, "*")
	if m.showError || mock.SetFlaggedCalls != 0 || m.emails[0].Flagged || m.selectedID != "t1" {
		t.Fatalf("read-only flag: error %v, backend calls %d, flagged %v, selected %q",
			m.showError, mock.SetFlaggedCalls, m.emails[0].Flagged, m.selectedID)
	}
	assertReadOnlyNotice(t, m, "Simulated: would flag 1 message — nothing changed")
}

// Undo in triage runs the list's undo: archiving the first message and
// pressing z moves it back into INBOX on the server and, once the reload
// lands, steps triage back onto it.
func TestTriage_UndoStepsBackOntoRestored(t *testing.T) {
	b := undoFixture(t, "jmap")
	openTriage(t, b.m)
	triageHeader(t, b.m, "Triage: INBOX -- 1 of 3")

	b.keys("E")
	if b.m.selectedID != "m2" || !b.m.triageOpen {
		t.Fatalf("after the archive: selected %q, triage %v; want m2 shown", b.m.selectedID, b.m.triageOpen)
	}
	// The mock lists a folder only when asked: what INBOX holds after the
	// archive, and -- set before the undo's reload asks -- after undoing it.
	b.mock.DownloadedIDs["INBOX"] = []email.ID{"m2", "m3"}
	cmd := press(b.m, "z")
	b.mock.DownloadedIDs["INBOX"] = []email.ID{"m1", "m2", "m3"}
	settle(b.m, cmd)

	last := b.mock.MovedEmails[len(b.mock.MovedEmails)-1]
	if !slices.Equal(last.MessageIDs, []email.ID{"m1"}) || last.SourceLabel != "Archive" || last.DestLabel != "INBOX" {
		t.Fatalf("undo moved %+v; want m1 Archive -> INBOX", last)
	}
	if !b.m.triageOpen || b.m.selectedID != "m1" || b.m.eIdx != 0 {
		t.Fatalf("after undo: triage %v, selected %q at %d; want stepped back onto m1",
			b.m.triageOpen, b.m.selectedID, b.m.eIdx)
	}
	triageHeader(t, b.m, "Triage: INBOX -- 1 of 3")
	if view := b.m.View(); !strings.Contains(view, "[*] flag") {
		t.Errorf("triage footer lost the flag hint:\n%s", view)
	}
	// No status assertion: loading the restored message clears it, as it
	// does for any message triage shows after a decision.
	if len(b.m.undoStack) != 0 {
		t.Errorf("%d undo entries left, want the archive consumed", len(b.m.undoStack))
	}
}

// Undoing a flag change in triage reverses the server flag but restores
// no message into the folder, so triage stays on the message it is
// showing; with the stack then empty, z says there is nothing to undo.
func TestTriage_UndoFlagChangeStaysOnMessage(t *testing.T) {
	b := undoFixture(t, "jmap")
	openTriage(t, b.m)

	b.keys("*")
	if !b.m.emails[0].Flagged || b.m.selectedID != "m1" {
		t.Fatalf("flagged %v, selected %q; want m1 flagged and still showing", b.m.emails[0].Flagged, b.m.selectedID)
	}
	b.keys("z")
	if !slices.Equal(b.mock.UnflaggedIDs, []email.ID{"m1"}) {
		t.Fatalf("undo unflagged %v, want [m1]", b.mock.UnflaggedIDs)
	}
	if !b.m.triageOpen || b.m.selectedID != "m1" || b.m.emails[0].Flagged {
		t.Fatalf("after undoing the flag: triage %v, selected %q, flagged %v; want still on m1, unflagged",
			b.m.triageOpen, b.m.selectedID, b.m.emails[0].Flagged)
	}
	triageHeader(t, b.m, "Triage: INBOX -- 1 of 3")

	b.keys("z")
	if b.m.saveStatus != "Nothing to undo" || b.m.selectedID != "m1" {
		t.Fatalf("empty-stack z: status %q, selected %q", b.m.saveStatus, b.m.selectedID)
	}
}
