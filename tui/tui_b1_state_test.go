package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// unreadTopBarFixture is a three-message INBOX with two unread messages.
func unreadTopBarFixture(t *testing.T) *tuiModel {
	t.Helper()
	cfg := &cfg_g.Config{
		SelectedAccount: "Work",
		Accounts:        []cfg_acc.AccountConfig{{Name: "Work", Type: "jmap"}},
		Paths:           cfg_g.Paths{CacheRoot: t.TempDir()},
		AccountCache:    cachedir.At(t.TempDir()),
	}
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg}, "INBOX", nil)
	m.width, m.height = 100, 30
	m.currentF = "INBOX"
	m.folders = []label.Item{{Name: "INBOX", FullName: "INBOX"}}
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	m.rawEmails = []email.Email{
		{ID: "m1", Subject: "one", EmailDate: base},
		{ID: "m2", Subject: "two", EmailDate: base.Add(time.Minute)},
		{ID: "m3", Subject: "three", EmailDate: base.Add(2 * time.Minute), IsRead: true},
	}
	m.sortOption = SortDate
	m.rebuildVisibleEmails()
	m.eIdx, m.selectedID = 0, "m1"
	return m
}

func topBarPlain(m *tuiModel) string {
	return email.StripEscapeSequences(renderTopBar(m))
}

// Opening a message and toggling read update the top bar's unread count at
// once, in both directions.
func TestTopBarUnreadFollowsReadMarksImmediately(t *testing.T) {
	m := unreadTopBarFixture(t)
	if bar := topBarPlain(m); !strings.Contains(bar, "2 unread") {
		t.Fatalf("initial top bar = %q, want 2 unread", bar)
	}
	press(m, "enter")
	if m.mode != modeDetail {
		t.Fatalf("Enter did not open the message: mode %v", m.mode)
	}
	if bar := topBarPlain(m); !strings.Contains(bar, "1 unread") {
		t.Errorf("after opening a message top bar = %q, want 1 unread", bar)
	}
	press(m, "esc")
	for i, e := range m.emails {
		if e.ID == "m2" {
			m.eIdx, m.selectedID = i, e.ID
		}
	}
	press(m, "N")
	if bar := topBarPlain(m); !strings.Contains(bar, "0 unread") {
		t.Errorf("after marking another message read top bar = %q, want 0 unread", bar)
	}
	press(m, "N")
	if bar := topBarPlain(m); !strings.Contains(bar, "1 unread") {
		t.Errorf("after marking it unread again top bar = %q, want 1 unread", bar)
	}
}

// Switching to a folder with no cached index must not keep the rows of the
// folder left underneath its title.
func TestFolderSwitchToUncachedFolderClearsOldRows(t *testing.T) {
	m, _ := recentFixture(t)
	if len(m.emails) == 0 {
		t.Fatal("fixture folder A has no rows")
	}
	m.enterFolder("Empty")
	if m.currentF != "Empty" {
		t.Fatalf("currentF = %q, want Empty", m.currentF)
	}
	if len(m.emails) != 0 || len(m.rawEmails) != 0 {
		t.Errorf("old rows kept on screen: %d visible, %d raw", len(m.emails), len(m.rawEmails))
	}
	if m.showLoad != "Downloading..." {
		t.Errorf("showLoad = %q, want Downloading...", m.showLoad)
	}
}

// pickerFixture is a global folder tree with the cursor left on Projects
// while the list shows INBOX.
func pickerFixture(t *testing.T) *tuiModel {
	t.Helper()
	cfg := &cfg_g.Config{
		SelectedAccount: "Work",
		Accounts:        []cfg_acc.AccountConfig{{Name: "Work", Type: "jmap"}},
		Paths:           cfg_g.Paths{CacheRoot: t.TempDir()},
		AccountCache:    cachedir.At(t.TempDir()),
	}
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"}, "INBOX", nil)
	m.width, m.height = 100, 30
	m.currentF = "INBOX"
	m.folders = []label.Item{{Name: "INBOX", FullName: "INBOX"}, {Name: "Archive", FullName: "Archive"}, {Name: "Projects", FullName: "Projects"}}
	m.globalFolders = m.folders
	m.tree = label.BuildLabelTree(m.folders)
	m.globalTree = label.BuildLabelTree(m.folders)
	m.rawEmails = []email.Email{{ID: "m1", Subject: "one"}}
	m.rebuildVisibleEmails()
	m.eIdx, m.selectedID = 0, "m1"
	m.buildEntries()
	m.cursor = folderEntryIndex(m, "Projects")
	return m
}

func folderEntryIndex(m *tuiModel, folder string) int {
	for i, e := range m.entries {
		if e.Node != nil && e.Node.FullName == folder {
			return i
		}
	}
	return -1
}

func TestSaveFolderPickerStartsOnCurrentFolder(t *testing.T) {
	m := pickerFixture(t)
	want := folderEntryIndex(m, "INBOX")
	if want < 0 || m.cursor == want {
		t.Fatalf("fixture cursor %d, want stale vs INBOX %d", m.cursor, want)
	}
	m.promptSaveMessageToFolderWithID("m1")
	if m.cursor != want {
		t.Errorf("save picker cursor = %d (%q), want %d (INBOX)", m.cursor, m.entries[m.cursor].Node.FullName, want)
	}
}

func TestBulkMoveFolderPickerStartsOnCurrentFolder(t *testing.T) {
	m := pickerFixture(t)
	want := folderEntryIndex(m, "INBOX")
	if want < 0 || m.cursor == want {
		t.Fatalf("fixture cursor %d, want stale vs INBOX %d", m.cursor, want)
	}
	m.taggedIDs = map[email.ID]bool{"m1": true}
	m.promptBulkMoveToFolder()
	if m.cursor != want {
		t.Errorf("bulk move picker cursor = %d (%q), want %d (INBOX)", m.cursor, m.entries[m.cursor].Node.FullName, want)
	}
}

func TestRuleFolderPickerStartsOnCurrentFolder(t *testing.T) {
	m := pickerFixture(t)
	m.ruleForm = &ruleFormState{}
	want := folderEntryIndex(m, "INBOX")
	if want < 0 || m.cursor == want {
		t.Fatalf("fixture cursor %d, want stale vs INBOX %d", m.cursor, want)
	}
	m.openRuleFolderPicker()
	if m.cursor != want {
		t.Errorf("rule picker cursor = %d (%q), want %d (INBOX)", m.cursor, m.entries[m.cursor].Node.FullName, want)
	}
}

// Leaving a conversation view (V) restores the sort that was in effect before
// it opened, whether left with Esc or with history back.
func TestConversationLeavingRestoresSort(t *testing.T) {
	m, _ := conversationFixture(t, nil)
	m.sortOption = SortSubject
	m.sortReverse = true
	m.rebuildVisibleEmails()
	selectConversationRow(m, "b")

	drain(t, m, press(m, "V"))
	if m.sortOption != SortDate || m.sortReverse {
		t.Fatalf("conversation sort = %v reverse %v, want Date ascending", m.sortOption, m.sortReverse)
	}
	press(m, "esc")
	if m.sortOption != SortSubject || !m.sortReverse {
		t.Fatalf("after Esc sort = %v reverse %v, want Subject reversed", m.sortOption, m.sortReverse)
	}

	selectConversationRow(m, "b")
	drain(t, m, press(m, "V"))
	if m.sortOption != SortDate || m.sortReverse {
		t.Fatalf("second conversation sort = %v reverse %v, want Date ascending", m.sortOption, m.sortReverse)
	}
	m.Update(backKey)
	if m.sortOption != SortSubject || !m.sortReverse {
		t.Errorf("after Shift+Left sort = %v reverse %v, want Subject reversed", m.sortOption, m.sortReverse)
	}
}

func listFilterModel(t *testing.T, selected string, eIdx int) *tuiModel {
	t.Helper()
	m := newTuiModel(nil, "INBOX", nil)
	m.width, m.height = 100, 30
	m.currentF = "INBOX"
	m.sortOption = SortUnsorted
	raw := []email.Email{
		{ID: "a", Subject: "alpha report"},
		{ID: "b", Subject: "beta note"},
		{ID: "c", Subject: "gamma alpha"},
	}
	m.rawEmails = raw
	m.searchQuery = "alpha"
	m.rebuildVisibleEmails()
	m.eIdx, m.selectedID = eIdx, email.ID(selected)
	m.inSearch = true
	return m
}

// Committing the list filter keeps the selected message when it is still
// shown, and otherwise clamps as live typing does -- never jumping to row 1.
func TestListFilterCommitKeepsSelection(t *testing.T) {
	for _, tc := range []struct {
		name     string
		key      tea.KeyMsg
		selected string
		want     string
	}{
		{"enter keeps selected row", tea.KeyMsg{Type: tea.KeyEnter}, "c", "c"},
		{"tab keeps selected row", tea.KeyMsg{Type: tea.KeyTab}, "c", "c"},
		{"enter clamps absent selection", tea.KeyMsg{Type: tea.KeyEnter}, "b", "c"},
		{"tab clamps absent selection", tea.KeyMsg{Type: tea.KeyTab}, "b", "c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := listFilterModel(t, tc.selected, 1)
			next, _ := m.Update(tc.key)
			tm := next.(*tuiModel)
			if tm.inSearch {
				t.Error("commit left the filter prompt open")
			}
			if tm.selectedID != email.ID(tc.want) || tm.eIdx != 1 {
				t.Errorf("after commit selection = %q at %d, want %q at 1", tm.selectedID, tm.eIdx, tc.want)
			}
		})
	}
}

// The message view's row number is the same number the list drew for it, even
// when a collapsed thread means ThreadIndex differs from the row's position.
func TestDetailRowNumberMatchesListNumber(t *testing.T) {
	m := newTuiModel(nil, "INBOX", nil)
	m.width, m.height = 100, 30
	base := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	e0 := email.Email{ID: "e0", Subject: "Thread root", MessageID: "<e0>", FromRaw: "Alice <a@example.com>", EmailDate: base}
	e1 := email.Email{ID: "e1", Subject: "Re: Thread root", MessageID: "<e1>", InReplyTo: "<e0>", FromRaw: "Bob <b@example.com>", EmailDate: base.Add(time.Minute)}
	e2 := email.Email{ID: "e2", Subject: "Re: Thread root", MessageID: "<e2>", InReplyTo: "<e1>", FromRaw: "Carol <c@example.com>", EmailDate: base.Add(2 * time.Minute)}
	e3 := email.Email{ID: "e3", Subject: "Unrelated", MessageID: "<e3>", FromRaw: "Dave <d@example.com>", EmailDate: base.Add(3 * time.Minute)}
	m.rawEmails = []email.Email{e0, e1, e2, e3}
	m.rebuildVisibleEmails()
	if len(m.emails) != 2 || m.emails[1].ThreadIndex != 4 {
		t.Fatalf("threaded fixture = %+v, want 2 rows with ThreadIndex 4 on the second", m.emails)
	}
	m.eIdx, m.selectedID = 1, "e3"
	listRow := email.StripEscapeSequences(m.emailRows(1, 2, m.width)[0])
	m.mode = modeDetail
	m.detail = "body"
	_ = m.renderDetailView("")
	detailRow := email.StripEscapeSequences(m.selectedRow.Plain())
	if !strings.HasPrefix(listRow, "   4") {
		t.Fatalf("list row = %q, want number 4", listRow)
	}
	if !strings.HasPrefix(detailRow, "   4") {
		t.Errorf("message view row = %q, want the list's number 4", detailRow)
	}
}
