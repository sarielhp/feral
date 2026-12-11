package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/tui/render"

	"github.com/mattn/go-runewidth"
)

func TestMenuBar_SwitchMenusWithLeftRight(t *testing.T) {
	m := newTuiModel(nil, "INBOX", nil)
	press(m, "m")
	if !m.menuOpen || m.menuIndex != 0 || m.menuCursor != 0 {
		t.Fatalf("after m: open=%v idx=%d cur=%d", m.menuOpen, m.menuIndex, m.menuCursor)
	}
	press(m, "j")
	if m.menuCursor != 1 {
		t.Fatalf("after j: cursor=%d, want 1", m.menuCursor)
	}
	press(m, "right")
	if m.menuIndex != 1 || m.menuCursor != 0 {
		t.Fatalf("after right: idx=%d cur=%d, want 1, 0", m.menuIndex, m.menuCursor)
	}
	press(m, "tab")
	if m.menuIndex != 2 || m.menuCursor != 0 {
		t.Fatalf("after tab: idx=%d cur=%d, want 2, 0", m.menuIndex, m.menuCursor)
	}
	press(m, "l")
	if m.menuIndex != 0 {
		t.Fatalf("after l wrap: idx=%d, want 0", m.menuIndex)
	}
	press(m, "h")
	if m.menuIndex != 2 {
		t.Fatalf("after h wrap: idx=%d, want 2", m.menuIndex)
	}
	press(m, "esc")
	if m.menuOpen {
		t.Error("expected Esc to close menu")
	}
}

func TestMenuBar_DropdownAllLinesEqualWidth(t *testing.T) {
	m := newTuiModel(nil, "INBOX", nil)
	m.menuOpen = true
	for idx, menu := range m.topMenus() {
		m.menuIndex = idx
		m.menuCursor = 0
		lines := strings.Split(stripANSI(renderMenuDropdown(m)), "\n")
		want := runewidth.StringWidth(lines[0])
		for i, line := range lines {
			if w := runewidth.StringWidth(line); w != want {
				t.Errorf("menu %s line %d %q has width %d, want %d", menu.title, i, line, w, want)
			}
		}
	}
}

func TestMenuBar_OverlayDoesNotShiftIndex(t *testing.T) {
	m := newTuiModel(nil, "INBOX", nil)
	m.width = 100
	m.height = 24
	m.rawEmails = []email.Email{
		{ID: "m1", Subject: "TAILMARKER_ONE", FromRaw: "Alice <a@b.com>", EmailDate: time.Now()},
		{ID: "m2", Subject: "TAILMARKER_TWO", FromRaw: "Bob <b@b.com>", EmailDate: time.Now()},
	}
	m.rebuildVisibleEmails()

	closedLines := strings.Split(stripANSI(m.View()), "\n")
	colClosed := displayColumn(closedLines[1], "TAILMARKER_ONE")
	if colClosed < 0 {
		t.Fatalf("subject missing in closed view: %q", closedLines[1])
	}

	m.menuOpen = true
	m.menuIndex = 0
	openLines := strings.Split(stripANSI(m.View()), "\n")
	colOpen := displayColumn(openLines[1], "TAILMARKER_ONE")
	if colOpen != colClosed {
		t.Errorf("menu shifted subject from column %d to %d:\nclosed: %q\nopen:   %q", colClosed, colOpen, closedLines[1], openLines[1])
	}
	if !strings.Contains(openLines[1], "┌") {
		t.Errorf("expected menu dropdown floating at top of index, got %q", openLines[1])
	}
}

func TestTopBar_UnreadContrastNotGrayOnBlue(t *testing.T) {
	th := render.NewDefaultTheme()
	if bg := th.Get(render.ColorTopBg); !strings.HasPrefix(bg, "#") {
		t.Errorf("ColorTopBg = %q; want explicit hex color", bg)
	}
	m := newTuiModel(nil, "INBOX", nil)
	m.rawEmails = []email.Email{{ID: "u1", Subject: "Unread", IsRead: false}}
	m.rebuildVisibleEmails()

	info := m.buildTopBarInfo("work", "INBOX", "1 unread", 1)
	for _, seg := range info.Segments {
		if strings.Contains(seg.Text, "unread") && seg.Fg == render.ColorDate {
			t.Errorf("unread count still rendered in ColorDate (%d)", seg.Fg)
		}
	}
}
