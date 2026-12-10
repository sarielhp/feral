package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

func typeKeys(m *tuiModel, text string) {
	for _, r := range text {
		m.Update(runeKey(string(r)))
	}
}

func searchRows(ids ...string) []email.Email {
	rows := make([]email.Email, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, email.Email{ID: email.ID(id), Subject: "subject " + id})
	}
	return rows
}

// cachedModel is on INBOX (a, b) with Archive (x) also in the cache, so "~"
// has a whole cache to put on screen.
func cachedModel(t *testing.T) *tuiModel {
	t.Helper()
	account := cachedir.At(t.TempDir())
	folders := map[string][]email.ID{"INBOX": {"a", "b"}, "Archive": {"x"}}
	for folder, ids := range folders {
		for i, id := range ids {
			raw := fmt.Sprintf("Date: Mon, %d Jan 2026 10:00:00 +0000\r\nFrom: s@example.com\r\nSubject: subject %s\r\n\r\nbody", i+1, id)
			if err := msg.Store(account, id, []byte(raw), time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		if err := folderindex.ReplaceAll(account, folder, ids); err != nil {
			t.Fatal(err)
		}
	}
	client := &mailclient.MockMailClient{Cfg: &cfg_g.Config{AccountCache: account}}
	m := newTuiModel(client, "INBOX", nil)
	m.width, m.height = 80, 40
	m.folders = []label.Item{{Name: "INBOX", FullName: "INBOX"}, {Name: "Archive", FullName: "Archive"}}
	m.currentF = "INBOX"
	m.rawEmails = searchRows("a", "b")
	m.rebuildVisibleEmails()
	return m
}

// Esc on the message-view prompt used to reach the global Esc first: it left
// the message with the prompt still open, and every message opened after
// showed "/" where its body should be. Letters the global keys own (q, f, h)
// were swallowed the same way.
func TestDetailSearch_EscClosesPromptAndBodyReturns(t *testing.T) {
	m := newDetailModel(t, 100, 30, "INBOX", searchRows("test-001"))
	m.Update(runeKey("/"))
	typeKeys(m, "qfh")
	if m.mode != modeDetail || m.detailSearch != "qfh" {
		t.Fatalf("typing into the prompt: mode %v, query %q", m.mode, m.detailSearch)
	}
	m.Update(escKey)
	if m.inDetailSearch || m.detailSearch != "" || m.mode != modeDetail {
		t.Fatalf("after Esc: open %v, query %q, mode %v", m.inDetailSearch, m.detailSearch, m.mode)
	}
	content := m.buildDetailContent(100)
	if !strings.Contains(content, "team meeting tomorrow") {
		t.Errorf("body missing after Esc:\n%s", content)
	}
}

// A committed filter is cleared by the first Esc; the second leaves.
func TestDetailSearch_CommittedFilterClearedBeforeLeaving(t *testing.T) {
	m := newDetailModel(t, 100, 30, "INBOX", searchRows("test-001"))
	m.Update(runeKey("/"))
	typeKeys(m, "Alice")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.inDetailSearch || m.detailSearch != "Alice" {
		t.Fatalf("after Enter: open %v, query %q", m.inDetailSearch, m.detailSearch)
	}
	m.Update(escKey)
	if m.detailSearch != "" || m.mode != modeDetail {
		t.Fatalf("first Esc: query %q, mode %v", m.detailSearch, m.mode)
	}
	m.Update(escKey)
	if m.mode != modeIndex {
		t.Fatalf("second Esc: mode %v", m.mode)
	}
}

// The filter belongs to the message it was typed on.
func TestDetailSearch_EndsWhenAnotherMessageOpens(t *testing.T) {
	m := newDetailModel(t, 100, 30, "INBOX", searchRows("test-001", "test-002"))
	m.Update(runeKey("/"))
	typeKeys(m, "zz")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.navigateDetailEmail(1)
	if m.inDetailSearch || m.detailSearch != "" {
		t.Fatalf("after opening the next message: open %v, query %q", m.inDetailSearch, m.detailSearch)
	}
}

// Leaving with q or Tab, with a committed filter, does not carry it along.
func TestDetailSearch_LeavingClearsFilter(t *testing.T) {
	for _, key := range []tea.KeyMsg{runeKey("q"), {Type: tea.KeyTab}} {
		m := newDetailModel(t, 100, 30, "INBOX", searchRows("test-001"))
		m.detailSearch = "Alice"
		m.Update(key)
		if m.mode != modeIndex || m.detailSearch != "" {
			t.Errorf("%q: mode %v, query %q", key.String(), m.mode, m.detailSearch)
		}
	}
}

// "~" puts the whole cache on screen; Esc on the committed filter has to put
// the folder's rows back, which only the prompt's own Esc used to do.
func TestListSearch_GlobalFilterRestoresFolderOnEsc(t *testing.T) {
	m := cachedModel(t)
	m.Update(runeKey("~"))
	if !m.fuzzyGlobal || len(m.rawEmails) != 3 {
		t.Fatalf("~ did not start a global filter")
	}
	m.Update(runeKey("~")) // a second ~ must not keep the cache as the folder
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(escKey)
	if m.fuzzySearch || m.fuzzyGlobal || m.searchQuery != "" || m.savedRawEmails != nil {
		t.Fatalf("filter still on: fuzzy %v global %v query %q", m.fuzzySearch, m.fuzzyGlobal, m.searchQuery)
	}
	if len(m.rawEmails) != 2 || m.currentF != "INBOX" {
		t.Fatalf("folder rows not restored: %d rows in %q", len(m.rawEmails), m.currentF)
	}
}

// "~" swaps the rows for the whole cache and the typed text filters those
// rows: a message that is only in another folder must appear, even when a
// reload of the folder on screen (the background classification finishing)
// lands while the search is being typed.
func TestListSearch_GlobalFuzzySurvivesClassifyReload(t *testing.T) {
	m := cachedModel(t)
	m.Update(runeKey("~"))
	m.Update(classifyDoneMsg{})
	if len(m.rawEmails) != 3 {
		t.Fatalf("classify reload replaced the whole-cache rows: %d rows, want 3", len(m.rawEmails))
	}
	typeKeys(m, "subject x")
	for _, e := range m.emails {
		if e.ID == "x" {
			return
		}
	}
	t.Fatalf("~ + typed text did not list the Archive-only message x: emails = %v", m.emails)
}

// A folder refresh that lands under "~" refreshes the rows Esc restores, and
// a message removed under "~" does not come back with them.
func TestListSearch_GlobalFilterKeepsFolderRowsCurrent(t *testing.T) {
	m := cachedModel(t)
	m.startFuzzySearch(true)

	m.handleEmailsLoaded(emailsLoadedMsg{folder: "INBOX", emails: searchRows("a", "b", "c")})
	if len(m.rawEmails) != 3 || m.savedRawEmails == nil || len(m.savedRawEmails) != 3 {
		t.Fatalf("refresh replaced the global rows: %v", m.rawEmails)
	}
	m.removeEmailByID("a")
	m.endListFilter()
	got := make([]string, 0, len(m.rawEmails))
	for _, e := range m.rawEmails {
		got = append(got, string(e.ID))
	}
	if strings.Join(got, ",") != "b,c" {
		t.Errorf("folder rows after Esc = %v, want b,c", got)
	}
}

// A filter does not follow the user into another folder.
func TestListSearch_EndsOnFolderChange(t *testing.T) {
	m := aliasModel(t)
	m.currentF = "INBOX"
	m.rawEmails = searchRows("a")
	m.rebuildVisibleEmails()
	m.Update(runeKey("/"))
	typeKeys(m, "zz")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.enterFolder("Archive")
	if m.searchQuery != "" || m.inSearch {
		t.Errorf("filter carried into Archive: %q (typing %v)", m.searchQuery, m.inSearch)
	}
}

// While a list filter is active the header says how many rows it shows,
// beside the folder's unread count, instead of leaving the folder count
// over a handful of rows.
func TestListFilter_HeaderSaysHowManyShown(t *testing.T) {
	m := newTuiModel(nil, "INBOX", nil)
	m.width, m.height = 120, 40
	m.currentF = "INBOX"
	m.rawEmails = []email.Email{
		{ID: "1", Subject: "alpha one", FromRaw: "A <a@example.com>"},
		{ID: "2", Subject: "alpha two", FromRaw: "B <b@example.com>", IsRead: true},
		{ID: "3", Subject: "beta", FromRaw: "C <c@example.com>"},
		{ID: "4", Subject: "gamma", FromRaw: "D <d@example.com>"},
	}
	m.rebuildVisibleEmails()
	if bar := email.StripEscapeSequences(renderTopBar(m)); strings.Contains(bar, "shown") {
		t.Errorf("unfiltered header already claims a shown count: %q", bar)
	}
	m.Update(runeKey("/"))
	typeKeys(m, "alpha")
	m.Update(tea.KeyEnter)
	if len(m.emails) != 2 {
		t.Fatalf("filter shows %d rows, want 2", len(m.emails))
	}
	bar := email.StripEscapeSequences(renderTopBar(m))
	if !strings.Contains(bar, "2 of 4 shown") {
		t.Errorf("filtered header = %q, want '2 of 4 shown'", bar)
	}
	if !strings.Contains(bar, "3 unread") {
		t.Errorf("filtered header lost the unread count: %q", bar)
	}
}

// A filter matching the list tag as drawn, brackets and all, matches
// literally; a filter matching nothing says so in a plain line instead
// of the empty-mailbox art.
func TestListFilter_BracketTagMatchesAndNoMatchesLine(t *testing.T) {
	m := newTuiModel(nil, "INBOX", nil)
	m.width, m.height = 120, 40
	m.currentF = "INBOX"
	m.rawEmails = []email.Email{
		{ID: "1", Subject: "Mouse support", ListID: "tui-dev.lists.example.org", FromRaw: "Priya <priya@tui-dev.example.org>"},
		{ID: "2", Subject: "Release checklist", ListID: "tui-dev.lists.example.org", FromRaw: "Tom <tom@tui-dev.example.org>"},
		{ID: "3", Subject: "Other", FromRaw: "Rosa <rosa@example.com>"},
	}
	m.rebuildVisibleEmails()
	m.setListFilter("[tui-dev]")
	if len(m.emails) != 2 {
		t.Fatalf("literal [tui-dev] filter shows %d rows, want the 2 list rows", len(m.emails))
	}
	if bar := email.StripEscapeSequences(renderTopBar(m)); !strings.Contains(bar, "2 of 3 shown") {
		t.Errorf("header = %q, want '2 of 3 shown'", bar)
	}

	m.setListFilter("nomatch")
	if len(m.emails) != 0 {
		t.Fatalf("nomatch filter shows %d rows, want 0", len(m.emails))
	}
	view := stripANSI(m.View())
	if !strings.Contains(view, "No matches for \"nomatch\" — Esc clears") {
		t.Errorf("empty filtered view lacks the plain no-matches line:\n%s", view)
	}
	if bar := email.StripEscapeSequences(renderTopBar(m)); !strings.Contains(bar, "0 of 3 shown") {
		t.Errorf("header = %q, want '0 of 3 shown'", bar)
	}
}

func TestDropLastRune(t *testing.T) {
	cases := map[string]string{"": "", "ab": "a", "שלום": "שלו", "é": ""}
	for in, want := range cases {
		if got := dropLastRune(in); got != want {
			t.Errorf("dropLastRune(%q) = %q, want %q", in, got, want)
		}
	}
}
