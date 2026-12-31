package tui

import (
	"errors"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
)

// hintListModel is a message list at width x height with n rows, the
// key-hint line turned on, and the cursor on row 12 when there are that
// many rows.
func hintListModel(t *testing.T, width, height, n int) *tuiModel {
	t.Helper()
	var emails []email.Email
	for i := range n {
		emails = append(emails, *newTestEmail(fmt.Sprintf("m%02d", i+1),
			fmt.Sprintf("Subject %d", i+1), "A <a@example.com>", "a@example.com",
			"Sat, 20 Jun 2026 14:30:00 +0000"))
	}
	m := newDetailModel(t, width, height, "INBOX", emails)
	m.mode = modeIndex
	m.rawEmails = emails
	m.emails = emails
	m.eIdx = 0
	if n > 11 {
		m.eIdx = 11
	}
	if n > 0 {
		m.selectedID = emails[m.eIdx].ID
	}
	m.cfg = &cfg_g.Config{Prefs: cfg_g.Prefs{TuiKeyHints: true}}
	return m
}

func lastLine(screen string) string {
	lines := strings.Split(screen, "\n")
	return lines[len(lines)-1]
}

// TestListKeyHints_ShownInTheList: the bottom line names the keys a person
// needs to triage, built from the action table, with the cursor position
// right-aligned -- and only in the list, not in a message or over a dialog.
func TestListKeyHints_ShownInTheList(t *testing.T) {
	m := hintListModel(t, 120, 24, 30)
	screen := screenText(m)
	for _, want := range []string{"E archive", "H snooze", "I triage", "T tag", "/ filter", "f folders", "h help"} {
		if !strings.Contains(screen, want) {
			t.Errorf("list lacks hint %q:\n%s", want, screen)
		}
	}
	if line := lastLine(screen); !strings.HasSuffix(strings.TrimRight(line, " "), "12/30") {
		t.Errorf("hint line does not end with the cursor position 12/30: %q", line)
	}
	if m.bannerLines() != 1 {
		t.Errorf("bannerLines = %d, want the hint row counted", m.bannerLines())
	}

	m.mode = modeDetail
	if strings.Contains(screenText(m), "E archive") {
		t.Errorf("hint line drawn in the message view:\n%s", screenText(m))
	}

	m.mode = modeIndex
	m.treeOpen = true
	if strings.Contains(screenText(m), "E archive") {
		t.Errorf("hint line drawn over the folder tree:\n%s", screenText(m))
	}
}

// TestListKeyHints_DropsWholeHintsAtNarrowWidths: at 60 and 80 columns the
// line fits by dropping hints from the end, never by cutting a word, and
// the position stays.
func TestListKeyHints_DropsWholeHintsAtNarrowWidths(t *testing.T) {
	for _, width := range []int{60, 80} {
		m := hintListModel(t, width, 24, 30)
		screen := screenText(m)
		for _, line := range tooWide(screen, width) {
			t.Errorf("width %d: a line of %d cells: %q", width, terminal.Cells(line), line)
		}
		line := lastLine(screen)
		if !strings.HasSuffix(strings.TrimRight(line, " "), "12/30") {
			t.Errorf("width %d: position lost from %q", width, line)
		}
		if !strings.Contains(line, "E archive") {
			t.Errorf("width %d: first hint lost: %q", width, line)
		}
		if strings.Contains(line, "…") {
			t.Errorf("width %d: a hint was cut: %q", width, line)
		}
		// Whole hints from the end go first: at 60 the exit hints and the
		// first action hints fit, T tag and / filter are dropped; at 80
		// everything fits.
		if width == 60 && (!strings.Contains(line, "h help") || !strings.Contains(line, "f folders") ||
			strings.Contains(line, "T tag") || strings.Contains(line, "/ filter")) {
			t.Errorf("width 60: wrong hints kept: %q", line)
		}
		if width == 80 && (!strings.Contains(line, "h help") || !strings.Contains(line, "f folders") ||
			!strings.Contains(line, "/ filter")) {
			t.Errorf("width 80: wrong hints kept: %q", line)
		}
	}
}

// At narrow widths the list key bar keeps its way out longest: h help and
// f folders survive after the action hints have been dropped.
func TestListKeyHints_ExitHintsSurviveNarrowWidths(t *testing.T) {
	for _, width := range []int{40, 80} {
		m := hintListModel(t, width, 24, 30)
		line := lastLine(screenText(m))
		for _, want := range []string{"h help", "f folders"} {
			if !strings.Contains(line, want) {
				t.Errorf("width %d: exit hint %q lost: %q", width, want, line)
			}
		}
		if strings.Contains(line, "…") {
			t.Errorf("width %d: a hint was cut: %q", width, line)
		}
		if w := terminal.Cells(line); w > width {
			t.Errorf("width %d: hint line is %d cells: %q", width, w, line)
		}
		if !strings.HasSuffix(strings.TrimRight(line, " "), "12/30") {
			t.Errorf("width %d: position lost from %q", width, line)
		}
	}
}

// TestListKeyHints_RemappedKeyShowsAndOffHides: a rebound archive key shows
// in the hint line, and tui_key_hints: false turns the line off.
func TestListKeyHints_RemappedKeyShowsAndOffHides(t *testing.T) {
	m := hintListModel(t, 120, 24, 30)
	m.keyMap = rebound(t, `{"format": 1, "list": {"archive": "9"}}`)
	screen := screenText(m)
	if !strings.Contains(screen, "9 archive") || strings.Contains(screen, "E archive") {
		t.Errorf("remapped archive key not shown: %q", lastLine(screen))
	}

	m = hintListModel(t, 120, 24, 30)
	m.cfg.Prefs.TuiKeyHints = false
	if strings.Contains(screenText(m), "E archive") {
		t.Errorf("hint line drawn with tui_key_hints off:\n%s", screenText(m))
	}
	if m.bannerLines() != 0 {
		t.Errorf("bannerLines = %d with hints off, want 0", m.bannerLines())
	}
}

// TestTagPrefixMenu_OnBottomLine: ; puts the tagged-set menu on its own
// bottom line, whole entries only, instead of truncating it in the title.
func TestTagPrefixMenu_OnBottomLine(t *testing.T) {
	for _, width := range screenWidths {
		m := hintListModel(t, width, 24, 30)
		m.taggedIDs = map[email.ID]bool{"m01": true, "m02": true, "m03": true}
		press(m, ";")
		if !m.inTagPrefix {
			t.Fatalf("width %d: ; did not open the tag prefix", width)
		}
		screen := screenText(m)
		for _, line := range tooWide(screen, width) {
			t.Errorf("width %d: a line of %d cells: %q", width, terminal.Cells(line), line)
		}
		if line := lastLine(screen); !strings.Contains(line, "E:archive") {
			t.Errorf("width %d: menu not on the bottom line: %q", width, line)
		}
		first := strings.Split(screen, "\n")[0]
		if strings.Contains(first, "E:archive") {
			t.Errorf("width %d: menu still in the title line: %q", width, first)
		}
		if strings.Contains(lastLine(screen), "…") {
			t.Errorf("width %d: menu entry cut: %q", width, lastLine(screen))
		}
		// Whole entries from the end go first: at 60 the menu ends at
		// m:read, at 80 at S:spam, and at 120 everything fits.
		line := lastLine(screen)
		if width == 60 && (!strings.Contains(line, "m:read") || strings.Contains(line, "M:unread")) {
			t.Errorf("width 60: wrong menu entries kept: %q", line)
		}
		if width == 80 && (!strings.Contains(line, "S:spam") || strings.Contains(line, "v:save")) {
			t.Errorf("width 80: wrong menu entries kept: %q", line)
		}
		if width == 120 && !strings.Contains(line, "n:screener") {
			t.Errorf("width 120: whole menu should fit: %q", line)
		}
	}
}

// TestMovePrompt_OnBottomLineTypedTextVisible: ;a's destination prompt is
// on the bottom line, and a destination longer than the line scrolls left
// so what was typed last is always on screen.
func TestMovePrompt_OnBottomLineTypedTextVisible(t *testing.T) {
	m := hintListModel(t, 60, 24, 30)
	m.taggedIDs = map[email.ID]bool{"m01": true, "m02": true, "m03": true}
	press(m, ";")
	press(m, "a")
	if !m.inMovePrompt {
		t.Fatal(";a did not open the move prompt")
	}
	m.moveQuery = "work:a-very-long-folder-name-that-goes-on-and-on-and-on"
	screen := screenText(m)
	for _, line := range tooWide(screen, 60) {
		t.Errorf("a line of %d cells: %q", terminal.Cells(line), line)
	}
	line := lastLine(screen)
	if !strings.Contains(line, "on-and-on-and-on") || !strings.Contains(line, "█") {
		t.Errorf("typed tail not visible on the bottom line: %q", line)
	}
	if !strings.Contains(line, "Move 3 to") {
		t.Errorf("move prompt label lost: %q", line)
	}
	if first := strings.Split(screen, "\n")[0]; strings.Contains(first, "Move 3 to") {
		t.Errorf("move prompt still in the title line: %q", first)
	}
}

// TestMovePrompt_EmptyDestinationSaysSo: Enter on an empty destination
// says so instead of closing the prompt silently.
func TestMovePrompt_EmptyDestinationSaysSo(t *testing.T) {
	m := hintListModel(t, 80, 24, 30)
	m.taggedIDs = map[email.ID]bool{"m01": true, "m02": true, "m03": true}
	press(m, ";")
	press(m, "a")
	m.moveQuery = ""
	press(m, "enter")
	if !strings.Contains(screenText(m), "No destination given") {
		t.Errorf("empty destination gave no message:\n%s", screenText(m))
	}
	if !m.inMovePrompt {
		t.Errorf("empty destination closed the prompt")
	}
	if m.countTagged() != 3 {
		t.Errorf("tagged set changed: %d", m.countTagged())
	}
	// The prompt keeps the bottom line; the notice is on the row above it,
	// and the screen is still exactly its height.
	lines := strings.Split(m.View(), "\n")
	if len(lines) != m.height {
		t.Fatalf("view has %d lines, want %d", len(lines), m.height)
	}
	if last := ansi.Strip(lines[len(lines)-1]); !strings.Contains(last, "Move 3 to") {
		t.Errorf("bottom line is not the move prompt: %q", last)
	}
	if above := ansi.Strip(lines[len(lines)-2]); !strings.Contains(above, "No destination given") {
		t.Errorf("notice is not on the row above the prompt: %q", above)
	}
}

// TestHeaderLevel_MarkerInSplitPreview: the split preview shows the same
// header-level marker as the message view, at brief as at every level.
func TestHeaderLevel_MarkerInSplitPreview(t *testing.T) {
	raw := "From: Ann <ann@example.com>\r\nTo: Bob <bob@example.com>\r\nSubject: Plans\r\nDate: Tue, 24 Nov 2026 09:00:00 +0000\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 80, raw)
	m.mode = modeIndex
	m.splitPreview = true
	m.emails = []email.Email{{ID: "hdr", Subject: "Plans"}}
	m.eIdx = 0
	if screen := screenText(m); !strings.Contains(screen, "Headers: brief (i)") {
		t.Errorf("split preview lacks the brief marker:\n%s", screen)
	}
}

// A notice in the list takes the key-hint line for its TTL: the line
// count and indexLines are unchanged, and the hints come back after.
func TestNotice_OnHintLineNothingShifts(t *testing.T) {
	m := hintListModel(t, 120, 24, 30)
	linesWithout := m.indexLines()
	if cmd := m.showNotice("Saved locally"); cmd == nil {
		t.Fatal("showNotice gave no expiry tick")
	}
	lines := screenLines(screenText(m))
	if len(lines) != m.height {
		t.Errorf("view has %d lines with a notice, want %d", len(lines), m.height)
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, "Saved locally") || strings.Contains(last, "E archive") {
		t.Errorf("last line %q, want the notice and not the hints", last)
	}
	if got := m.indexLines(); got != linesWithout {
		t.Errorf("indexLines with a notice %d, want %d as without", got, linesWithout)
	}
	m.noticeTime = time.Now().Add(-noticeTTL - time.Second)
	if last := lastLine(screenText(m)); !strings.Contains(last, "E archive") || strings.Contains(last, "Saved locally") {
		t.Errorf("last line %q after the TTL, want the hints back", last)
	}
}

// While the ; menu is open it keeps the bottom line and the notice is
// not drawn at all.
func TestNotice_WaitsUnderTheTagMenu(t *testing.T) {
	m := hintListModel(t, 120, 24, 30)
	m.taggedIDs = map[email.ID]bool{"m01": true}
	press(m, ";")
	if !m.inTagPrefix {
		t.Fatal("; did not open the tag prefix")
	}
	_ = m.showNotice("Saved locally")
	lines := screenLines(screenText(m))
	if len(lines) != m.height {
		t.Errorf("view has %d lines, want %d", len(lines), m.height)
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, "E:archive") || strings.Contains(last, "Saved locally") {
		t.Errorf("last line %q, want the ; menu and not the notice", last)
	}
}

// In the message view a notice is drawn over the last row: the top bar
// and the selected row stay put and the line count is the height.
func TestNotice_OverLastRowInMessageView(t *testing.T) {
	m := hintListModel(t, 80, 24, 12)
	m.mode = modeDetail
	before := screenLines(screenText(m))
	_ = m.showNotice("Saved locally")
	lines := screenLines(screenText(m))
	if len(lines) != m.height {
		t.Fatalf("message view has %d lines with a notice, want %d", len(lines), m.height)
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, "Saved locally") {
		t.Errorf("last line %q, want the notice over it", last)
	}
	if lines[0] != before[0] {
		t.Errorf("top bar moved:\nbefore %q\nafter  %q", before[0], lines[0])
	}
	if lines[1] != before[1] {
		t.Errorf("selected row moved:\nbefore %q\nafter  %q", before[1], lines[1])
	}
}

// With the key hints off a notice replaces the last list row itself.
func TestNotice_ReplacesLastListRowWithoutHints(t *testing.T) {
	m := hintListModel(t, 80, 24, 30)
	m.cfg.Prefs.TuiKeyHints = false
	before := screenLines(screenText(m))
	_ = m.showNotice("Saved locally")
	lines := screenLines(screenText(m))
	if len(lines) != m.height {
		t.Fatalf("view has %d lines with a notice, want %d", len(lines), m.height)
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, "Saved locally") || strings.Contains(last, "Subject") {
		t.Errorf("last line %q, want the notice in place of the last list row", last)
	}
	if lines[len(lines)-2] != before[len(before)-2] {
		t.Errorf("row above the notice moved:\nbefore %q\nafter  %q", before[len(before)-2], lines[len(lines)-2])
	}
	if !strings.Contains(before[len(before)-1], "Subject") {
		t.Errorf("last row before the notice %q, want a list row it replaces", before[len(before)-1])
	}
}

// The error banner keeps the last line: a notice sits on the row above
// it, replacing the last content row.
func TestNotice_AboveTheErrorBanner(t *testing.T) {
	m := hintListModel(t, 80, 24, 30)
	m.cfg.Prefs.TuiKeyHints = false
	m.err = errors.New("invented failure")
	m.showError = true
	_ = m.showNotice("Saved locally")
	lines := screenLines(screenText(m))
	if len(lines) != m.height {
		t.Fatalf("view has %d lines, want %d", len(lines), m.height)
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, "invented failure") {
		t.Errorf("last line %q, want the error banner", last)
	}
	if above := lines[len(lines)-2]; !strings.Contains(above, "Saved locally") {
		t.Errorf("line above the error %q, want the notice", above)
	}
}

// When both are showing the undo-spam banner wins over a notice: it
// names the key to press.
func TestUndoSpamBanner_WinsOverANotice(t *testing.T) {
	m := hintListModel(t, 120, 24, 30)
	m.undoSpamBanner = "Marked as spam. Undo spam marking by pressing 'u' (3s)"
	m.lastSpammedTime = time.Now()
	_ = m.showNotice("Saved locally")
	lines := screenLines(screenText(m))
	if len(lines) != m.height {
		t.Fatalf("view has %d lines, want %d", len(lines), m.height)
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, "Marked as spam") || strings.Contains(last, "Saved locally") {
		t.Errorf("last line %q, want the undo-spam banner and not the notice", last)
	}
	if strings.Contains(screenText(m), "Saved locally") {
		t.Errorf("notice drawn beside the undo-spam banner:\n%s", screenText(m))
	}
}

// Kinds carry their durations and colours, and every way of showing one
// returns the tick that redraws at its expiry.
func TestNoticeKinds_DurationsColoursAndTicks(t *testing.T) {
	if noticeTTL != 2*time.Second {
		t.Errorf("noticeTTL = %v, want 2s", noticeTTL)
	}
	if simulatedNoticeTTL != 3*time.Second {
		t.Errorf("simulatedNoticeTTL = %v, want 3s", simulatedNoticeTTL)
	}
	m := hintListModel(t, 80, 24, 3)
	if cmd := m.showNotice("Done locally"); cmd == nil || m.noticeKind != noticeDone {
		t.Errorf("showNotice: cmd nil %v, kind %v, want a tick and done", cmd == nil, m.noticeKind)
	}
	if cmd := m.showInfoNotice("For your information"); cmd == nil || m.noticeKind != noticeInfo {
		t.Errorf("showInfoNotice: cmd nil %v, kind %v, want a tick and info", cmd == nil, m.noticeKind)
	}
	m.noticeTime = time.Now().Add(-2500 * time.Millisecond)
	if m.noticeVisible() {
		t.Error("an info notice is still visible 2.5s on, want it gone at 2s")
	}
	if cmd := m.showReadOnlyWould("archive", 12, ""); cmd == nil || m.noticeKind != noticeSimulated {
		t.Errorf("showReadOnlyWould: cmd nil %v, kind %v, want a tick and simulated", cmd == nil, m.noticeKind)
	}
	m.noticeTime = time.Now().Add(-2500 * time.Millisecond)
	if !m.noticeVisible() {
		t.Error("a simulated notice is gone 2.5s on, want it held for 3s")
	}
	m.noticeTime = time.Now().Add(-3500 * time.Millisecond)
	if m.noticeVisible() {
		t.Error("a simulated notice is still visible 3.5s on, want it gone at 3s")
	}
	for _, tc := range []struct {
		kind noticeKind
		bg   string
		fg   string
	}{
		{noticeDone, "#2e7d32", "#ffffff"},
		{noticeInfo, "#1565c0", "#ffffff"},
		{noticeSimulated, "#ff8f00", "#000000"},
	} {
		if bg, fg := noticeColours(tc.kind); bg != tc.bg || fg != tc.fg {
			t.Errorf("noticeColours(%v) = %q on %q, want %q on %q", tc.kind, fg, bg, tc.fg, tc.bg)
		}
	}
}

// A notice longer than the screen is cut with terminal.Truncate
// semantics: never wider than the width in cells, cut marked.
func TestNotice_CutToTheWidth(t *testing.T) {
	m := hintListModel(t, 40, 24, 3)
	_ = m.showNotice(strings.Repeat("invented ", 20))
	line := email.StripEscapeSequences(renderNotice(m))
	if got := terminal.Cells(line); got > 40 {
		t.Errorf("rendered notice is %d cells at width 40: %q", got, line)
	}
	if !strings.Contains(line, "…") {
		t.Errorf("cut notice %q lacks the cut mark", line)
	}
}
