package tui

import (
	"fmt"
	"strings"
	"testing"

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
		// Whole hints from the end go first: at 60 the filter is the
		// last that fits, at 80 everything fits.
		if width == 60 && (!strings.Contains(line, "/ filter") || strings.Contains(line, "folders") || strings.Contains(line, "h help")) {
			t.Errorf("width 60: wrong hints kept: %q", line)
		}
		if width == 80 && (!strings.Contains(line, "f folders") || !strings.Contains(line, "h help")) {
			t.Errorf("width 80: wrong hints kept: %q", line)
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
