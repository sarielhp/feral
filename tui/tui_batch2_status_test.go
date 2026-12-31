package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
)

// Every status a list or message handler sets must be drawn: the transient
// line falls back to a fresh saveStatus, so keys that only set saveStatus are
// no longer silent.
func TestStatusMessages_AppearOnListAndMessageViews(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  tea.KeyMsg
		want string
	}{
		{"= plain message", runeKey("="), "did not come through a mailing list"},
		{"v no attachments", runeKey("v"), "No attachments on this message"},
		{"F9 mouse", tea.KeyMsg{Type: tea.KeyF9}, "Mouse off"},
		{"w browser", runeKey("w"), "Opening email in browser"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := hintListModel(t, 80, 24, 1)
			m.Update(tc.key)
			if screen := screenText(m); !strings.Contains(screen, tc.want) {
				t.Errorf("list view lacks %q:\n%s", tc.want, screen)
			}
		})
	}
	t.Run("w browser outcome", func(t *testing.T) {
		m := hintListModel(t, 80, 24, 1)
		m.Update(runeKey("w"))
		m.Update(browserOpenedMsg{id: "m01"})
		if screen := screenText(m); !strings.Contains(screen, "Opened message in browser") {
			t.Errorf("list view lacks the opened status:\n%s", screen)
		}
	})
	t.Run("w browser in message view", func(t *testing.T) {
		m := newDetailModel(t, 80, 24, "INBOX", []email.Email{{ID: "test-001", Subject: "Test"}})
		press(m, "w")
		if screen := screenText(m); !strings.Contains(screen, "Opening email in browser") {
			t.Errorf("message view lacks the opening status:\n%s", screen)
		}
	})
	t.Run("X unsubscribe clears stale notice and shows outcomes", func(t *testing.T) {
		m := hintListModel(t, 80, 24, 1)
		m.notice, m.noticeTime = "Old notice", time.Now()
		press(m, "X")
		screen := screenText(m)
		if strings.Contains(screen, "Old notice") {
			t.Errorf("stale notice survived X:\n%s", screen)
		}
		if !strings.Contains(screen, "Reading the unsubscribe header") {
			t.Errorf("list view lacks the reading status:\n%s", screen)
		}
		m.Update(unsubPreparedMsg{id: "m01", err: email.ErrNoListUnsubscribe})
		if screen := screenText(m); !strings.Contains(screen, "No List-Unsubscribe header") {
			t.Errorf("list view lacks the no-header outcome:\n%s", screen)
		}
		m.Update(unsubDoneMsg{unsub: email.Unsubscription{
			Sender: "list@example.org",
			Plan:   email.UnsubscribePlan{Method: email.UnsubscribeBrowser, Target: "https://example.org/u"},
		}})
		if screen := screenText(m); !strings.Contains(screen, "Opened the unsubscribe page") {
			t.Errorf("list view lacks the browser outcome:\n%s", screen)
		}
	})
}

// Quick save in the attachment viewer used to set saveStatus where the viewer
// drew no status line; the status must appear, and expire with the TTL.
func TestQuickSaveInAttachmentViewerShowsStatus(t *testing.T) {
	m := newDetailModel(t, 100, 30, "INBOX", []email.Email{{ID: "test-001", Subject: "Files"}})
	m.client.(*mailclient.MockMailClient).Cfg.AttachmentSaveDir = t.TempDir()
	m.attachments = []email.Attachment{{Filename: "notes.txt", ContentType: "text/plain", Data: []byte("hello")}}
	press(m, "v")
	press(m, "enter")
	if !m.attachmentViewerOpen {
		t.Fatal("Enter did not open the attachment viewer")
	}
	press(m, "S")
	if screen := screenText(m); !strings.Contains(screen, "Quick-saved to") {
		t.Errorf("attachment viewer lacks the quick-save status:\n%s", screen)
	}
	m.saveStatusTime = time.Now().Add(-10 * time.Second)
	if screen := screenText(m); strings.Contains(screen, "Quick-saved to") {
		t.Errorf("attachment viewer kept a stale status past its TTL:\n%s", screen)
	}
}

// The screener's Later key names the sender it leaves waiting, and the status
// lines that draw saveStatus themselves drop it after its TTL.
func TestScreenerLaterAndStatusLineTTL(t *testing.T) {
	m, _, _ := screenerFixture(t)
	openScreenerView(t, m)
	m.saveStatus, m.saveStatusTime = "old stale status", time.Now()
	screenerKeys(m, "l")
	if !strings.Contains(m.saveStatus, "alice@new.example") || !strings.Contains(m.saveStatus, "waiting") {
		t.Fatalf("after l: status = %q, want the sender left waiting", m.saveStatus)
	}
	screen := screenText(m)
	if !strings.Contains(screen, "alice@new.example") || strings.Contains(screen, "old stale status") {
		t.Errorf("screener view status after l:\n%s", screen)
	}
	m.saveStatusTime = time.Now().Add(-10 * time.Second)
	if screen := screenText(m); strings.Contains(screen, "Left ") {
		t.Errorf("screener status survived its TTL:\n%s", screen)
	}
}

func TestAttachmentStatusLinesHonourTTL(t *testing.T) {
	t.Run("attachment list", func(t *testing.T) {
		m := newDetailModel(t, 100, 30, "INBOX", []email.Email{{ID: "test-001", Subject: "Files"}})
		m.attachments = []email.Attachment{{Filename: "note.txt", ContentType: "text/plain", Data: []byte("x")}}
		m.attachmentDeleted = map[int]bool{}
		m.saveStatus, m.saveStatusTime = "stale-status-marker", time.Now()
		if view := stripANSI(m.renderAttachmentListMenu()); !strings.Contains(view, "stale-status-marker") {
			t.Fatalf("fresh status missing from the attachment list:\n%s", view)
		}
		m.saveStatusTime = time.Now().Add(-10 * time.Second)
		if view := stripANSI(m.renderAttachmentListMenu()); strings.Contains(view, "stale-status-marker") {
			t.Errorf("stale status kept in the attachment list:\n%s", view)
		}
	})
	t.Run("attachment finder", func(t *testing.T) {
		m, _ := attFinderModel(t)
		openFinder(t, m)
		m.saveStatus, m.saveStatusTime = "stale-status-marker", time.Now()
		if view := screenText(m); !strings.Contains(view, "stale-status-marker") {
			t.Fatalf("fresh status missing from the attachment finder:\n%s", view)
		}
		m.saveStatusTime = time.Now().Add(-10 * time.Second)
		if view := screenText(m); strings.Contains(view, "stale-status-marker") {
			t.Errorf("stale status kept in the attachment finder:\n%s", view)
		}
	})
}

func noErrorBanner(t *testing.T, screen string) {
	t.Helper()
	if strings.Contains(screen, "Error:") || strings.Contains(screen, "Press R to retry") {
		t.Errorf("screen shows an error banner where none belongs:\n%s", screen)
	}
}

func TestLockSuccessIsShownAsNotice(t *testing.T) {
	m := hintListModel(t, 80, 24, 3)
	m.Update(runeKey("L"))
	if m.showError || m.err != nil {
		t.Errorf("locking a folder set an error: %v", m.err)
	}
	screen := screenText(m)
	if !strings.Contains(screen, "locked as read-only") {
		t.Errorf("lock confirmation missing:\n%s", screen)
	}
	noErrorBanner(t, screen)
	m.Update(runeKey("L"))
	if m.showError || m.err != nil {
		t.Errorf("unlocking a folder set an error: %v", m.err)
	}
	screen = screenText(m)
	if !strings.Contains(screen, "unlocked") {
		t.Errorf("unlock confirmation missing:\n%s", screen)
	}
	noErrorBanner(t, screen)
}

func TestMuteReadOnlyIsShownAsNotice(t *testing.T) {
	m := muteModel(t)
	m.cfg.ReadOnly = true
	m.Update(runeKey("M"))
	if m.showError || m.err != nil {
		t.Errorf("read-only mute set an error: %v", m.err)
	}
	screen := screenText(m)
	if !strings.Contains(screen, "Simulated: would mute") {
		t.Errorf("read-only mute notice missing:\n%s", screen)
	}
	noErrorBanner(t, screen)
	if got := mutedRoots(t, m); len(got) != 0 {
		t.Errorf("refused mute wrote %v", got)
	}
}

func TestScreenerReadOnlyRefusalIsNotAnError(t *testing.T) {
	m, mock, cfgDir := screenerFixture(t)
	m.cfg.ReadOnly = true
	openScreenerView(t, m)
	screenerKeys(m, "y")
	if m.showError || m.err != nil {
		t.Errorf("screener read-only refusal set an error: %v", m.err)
	}
	screen := screenText(m)
	if !strings.Contains(screen, "Screener actions are refused") {
		t.Errorf("screener refusal not shown:\n%s", screen)
	}
	noErrorBanner(t, screen)
	if len(mock.MovedEmails) != 0 || len(approvedOnDisk(t, cfgDir)) != 0 {
		t.Errorf("refused approve acted: moves %+v, approved %v", mock.MovedEmails, approvedOnDisk(t, cfgDir))
	}
}

func TestUndoReadOnlyRefusalIsNotAnError(t *testing.T) {
	b := undoFixture(t, "gmail")
	b.keys("E")
	if len(b.m.undoStack) != 1 {
		t.Fatalf("setup: undo stack has %d entries, want one archived action", len(b.m.undoStack))
	}
	b.m.cfg.ReadOnly = true
	b.keys("z")
	if b.m.showError || b.m.err != nil {
		t.Errorf("read-only undo refusal set an error: %v", b.m.err)
	}
	screen := screenText(b.m)
	if !strings.Contains(screen, "Read-Only Mode") || !strings.Contains(screen, "nothing to undo") {
		t.Errorf("read-only undo refusal not shown:\n%s", screen)
	}
	noErrorBanner(t, screen)
}

// ; then a tagged-set action with nothing tagged says so, as ;a and ;v did.
func TestTagPrefixWithoutTaggedSetSaysSo(t *testing.T) {
	for _, k := range []string{"E", "d", "s", "a", "m", "M", "S", "v", "x"} {
		t.Run(k, func(t *testing.T) {
			m := hintListModel(t, 80, 24, 3)
			press(m, ";")
			if !m.inTagPrefix {
				t.Fatal("; did not open the tag prefix")
			}
			press(m, k)
			want := "Tag messages with t first, then ;" + k
			if m.notice != want {
				t.Errorf("notice = %q, want %q", m.notice, want)
			}
			if screen := screenText(m); !strings.Contains(screen, want) {
				t.Errorf("list view lacks %q:\n%s", want, screen)
			}
			if m.inTagPrefix || m.inSaveNamePrompt || m.inMovePrompt {
				t.Errorf(";%s opened a prompt with nothing tagged", k)
			}
		})
	}
}

func TestLoadMoreOutsideSearchResultsSaysSo(t *testing.T) {
	m := hintListModel(t, 80, 24, 3)
	press(m, "+")
	if !strings.Contains(m.notice, "search results") {
		t.Errorf("notice = %q, want it to name search results", m.notice)
	}
	if screen := screenText(m); !strings.Contains(screen, "search results") {
		t.Errorf("list view lacks the + notice:\n%s", screen)
	}
}

func TestLongErrorBannerKeepsTopBarAndFits(t *testing.T) {
	longErr := errors.New(strings.Repeat("something went very wrong with the mail server ", 12))
	for _, size := range []struct {
		name string
		w, h int
	}{
		{"120x40", 120, 40},
		{"80x24", 80, 24},
		{"60x20", 60, 20},
	} {
		t.Run(size.name, func(t *testing.T) {
			m := hintListModel(t, size.w, size.h, 30)
			m.err, m.showError = longErr, true
			lines := strings.Split(screenText(m), "\n")
			if len(lines) != size.h {
				t.Errorf("view has %d lines, want %d", len(lines), size.h)
			}
			if len(lines) == 0 || !strings.Contains(lines[0], "unread") || !strings.Contains(lines[0], "default") {
				t.Errorf("line 0 is not the top bar: %q", firstLine(lines))
			}
			for _, line := range lines {
				if w := terminal.Cells(line); w > size.w {
					t.Errorf("line is %d cells at width %d: %q", w, size.w, line)
				}
			}
		})
	}
	m := hintListModel(t, 80, 24, 3)
	m.err, m.showError = longErr, true
	if got, want := folderVisibleHeight(m), m.height-2-m.bannerLines(); got != want {
		t.Errorf("folderVisibleHeight with error = %d, want %d", got, want)
	}
}

func firstLine(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[0]
}
