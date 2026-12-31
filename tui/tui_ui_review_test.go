package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/sarielhp/feral/terminal"
)

// Regression checks from the 2026-12-21 live UI review: the shared y / n-Esc-Enter
// dialog rule, dialogs that fit the terminal, and list state that follows the user.
func TestUIReview_RemoveDialogKeys(t *testing.T) {
	for _, key := range []string{"d", "S"} {
		b := undoFixture(t, "jmap")
		moves := len(b.mock.MovedEmails)
		b.keys(key)
		for _, k := range []string{"x", "d", "S", "j", "enter"} {
			if k == "enter" {
				b.keys(k)
				if b.m.removeConfirm != nil {
					t.Fatalf("%s: Enter did not close the dialog", key)
				}
				break
			}
			b.keys(k)
			if b.m.removeConfirm == nil {
				t.Fatalf("%s: unrelated key %q closed the dialog", key, k)
			}
		}
		if len(b.mock.MovedEmails) != moves || len(b.m.emails) != 3 {
			t.Fatalf("%s: Enter or a stray key acted", key)
		}
		for _, no := range []string{"n", "esc"} {
			b.keys(key, no)
			if b.m.removeConfirm != nil || len(b.m.emails) != 3 {
				t.Fatalf("%s: %q did not cancel", key, no)
			}
		}
		b.keys(key, "y")
		if len(b.m.emails) != 2 {
			t.Fatalf("%s: y did not act", key)
		}
	}
}

func TestUIReview_RemoveDialogFitsAndNamesSender(t *testing.T) {
	for _, w := range []int{120, 80, 60, 40, 30} {
		b := undoFixture(t, "jmap")
		b.m.width, b.m.height = w, 20
		b.keys("d")
		view := b.m.View()
		for i, line := range strings.Split(view, "\n") {
			if c := terminal.Cells(stripANSI(line)); c > w {
				t.Fatalf("width %d: line %d is %d cells: %q", w, i, c, stripANSI(line))
			}
		}
		plain := stripANSI(view)
		if w >= 60 && (!strings.Contains(plain, "Note 0") || !strings.Contains(plain, "S")) {
			t.Fatalf("width %d: dialog lost subject/sender:\n%s", w, plain)
		}
		if w >= 60 && !strings.Contains(plain, "From:") {
			t.Fatalf("width %d: no From line:\n%s", w, plain)
		}
		if !strings.Contains(plain, "[y]") || !strings.Contains(plain, "Esc") {
			t.Fatalf("width %d: hint row missing:\n%s", w, plain)
		}
	}
}

func TestUIReview_QuitDialogEscStays(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.history = nil
	b.keys("esc")
	if !b.m.quitConfirmOpen {
		t.Fatal("Esc on the bare list did not open the quit dialog")
	}
	for _, k := range []string{"x", "j"} {
		b.keys(k)
		if !b.m.quitConfirmOpen || b.m.done {
			t.Fatalf("stray %q closed or quit", k)
		}
	}
	b.keys("esc")
	if b.m.quitConfirmOpen || b.m.done {
		t.Fatal("Esc in the quit dialog must stay")
	}
	b.keys("esc", "enter")
	if b.m.done {
		t.Fatal("Enter quit")
	}
	b.keys("esc", "y")
	if !b.m.done {
		t.Fatal("y did not quit")
	}
}

// List state after reading a message and after a folder switch.
func TestUIReview_UnreadCountFollowsReads(t *testing.T) {
	b := undoFixture(t, "jmap")
	top := func() string { return stripANSI(b.m.View()) }
	if !strings.Contains(top(), "3 unread") {
		t.Skipf("fixture is not all unread: %q", top())
	}
	b.keys("enter")
	b.keys("esc")
	if !strings.Contains(top(), "2 unread") {
		t.Fatalf("after reading one: %q", top())
	}
}

func TestUIReview_FolderSwitchDropsOldRows(t *testing.T) {
	b := undoFixture(t, "jmap")
	if len(b.m.emails) == 0 {
		t.Fatal("fixture empty")
	}
	b.m.reopenFolder("Projects") // result ignored on purpose
	for _, e := range b.m.emails {
		if strings.HasPrefix(e.Subject, "Note ") {
			t.Fatalf("INBOX row %q still shown under Projects", e.Subject)
		}
	}
}

// Banners, status messages and the ; prefix with nothing tagged.
func TestUIReview_LongErrorKeepsTopBar(t *testing.T) {
	for _, sz := range [][2]int{{120, 40}, {80, 24}, {60, 20}} {
		b := undoFixture(t, "jmap")
		b.m.width, b.m.height = sz[0], sz[1]
		b.m.err = errors.New(strings.Repeat("the server said something long and unhelpful ", 8))
		b.m.showError = true
		lines := strings.Split(stripANSI(b.m.View()), "\n")
		if !strings.Contains(lines[0], "INBOX") {
			t.Fatalf("%v: top bar lost: %q", sz, lines[0])
		}
		if len(lines) > sz[1] {
			t.Fatalf("%v: %d lines", sz, len(lines))
		}
		for _, l := range lines {
			if terminal.Cells(l) > sz[0] {
				t.Fatalf("%v: line too wide: %q", sz, l)
			}
		}
	}
}

func TestUIReview_TagPrefixWithNothingTaggedSays(t *testing.T) {
	for _, k := range []string{"E", "d", "S"} {
		b := undoFixture(t, "jmap")
		before := stripANSI(b.m.View())
		b.keys(";", k)
		after := stripANSI(b.m.View())
		if after == before || !strings.Contains(strings.ToLower(after), "tag") {
			t.Fatalf(";%s with nothing tagged said nothing:\n%s", k, after)
		}
	}
}

func TestUIReview_EqualsKeyShowsStatus(t *testing.T) {
	b := undoFixture(t, "jmap")
	before := stripANSI(b.m.View())
	b.keys("=")
	if stripANSI(b.m.View()) == before {
		t.Fatal("= changed nothing on screen")
	}
}

// Prompts, overlays and labels at narrow widths.
func TestUIReview_FilterPromptShowsTypedTail(t *testing.T) {
	for _, w := range []int{80, 60} {
		b := undoFixture(t, "jmap")
		b.m.width, b.m.height = w, 20
		b.keys("/")
		for _, r := range "abcdefghijklmnopqrstuvwxyz0123456789XYZQ" {
			b.keys(string(r))
		}
		top := strings.Split(stripANSI(b.m.View()), "\n")[0]
		if !strings.Contains(top, "9XYZQ") {
			t.Fatalf("width %d: typed tail not visible: %q", w, top)
		}
	}
}

func TestUIReview_HelpKeepsListGeometry(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.width, b.m.height = 80, 24
	before := strings.Split(stripANSI(b.m.View()), "\n")
	b.keys("h")
	after := strings.Split(stripANSI(b.m.View()), "\n")
	if len(after) != len(before) {
		t.Fatalf("help changed the row count: %d -> %d", len(before), len(after))
	}
}

func TestUIReview_PipePromptLabelled(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.keys("|")
	if !strings.Contains(strings.ToLower(stripANSI(b.m.View())), "pipe") {
		t.Fatal("pipe prompt has no label")
	}
}
