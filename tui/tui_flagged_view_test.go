package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// flaggedViewFixture is a session whose account cache holds three
// messages -- m1 in INBOX, m2 in INBOX, m3 in Archive -- of which
// the flagged ones carry the cache index flag bit `*` sets.
func flaggedViewFixture(t *testing.T, flagged map[email.ID]bool) *tuiModel {
	t.Helper()
	acc := cachedir.At(t.TempDir())
	raw := func(id, from, subject, date string) []byte {
		return []byte("Message-ID: <" + id + "@example.com>\r\nDate: " + date + "\r\n" +
			"From: " + from + "\r\nTo: Owner <o@example.com>\r\nSubject: " + subject +
			"\r\nContent-Type: text/plain\r\n\r\nbody of " + subject + "\r\n")
	}
	msgs := []struct {
		id, folder, subject, date string
	}{
		{"m1", "INBOX", "Flagged one", "Mon, 20 Jul 2026 12:00:00 +0000"},
		{"m2", "INBOX", "Plain one", "Mon, 20 Jul 2026 13:00:00 +0000"},
		{"m3", "Archive", "Flagged two", "Mon, 20 Jul 2026 14:00:00 +0000"},
	}
	raws := make(map[email.ID][]byte, len(msgs))
	byFolder := map[string][]email.ID{}
	for i, mm := range msgs {
		id := email.ID(mm.id)
		data := raw(mm.id, "A <a@example.com>", mm.subject, mm.date)
		raws[id] = data
		byFolder[mm.folder] = append(byFolder[mm.folder], id)
		if err := msg.Store(acc, id, data, time.Date(2026, 7, 20, 12+i, 0, 0, 0, time.UTC)); err != nil {
			t.Fatalf("Store %s: %v", id, err)
		}
		if flagged[id] {
			if err := msg.SetFlagged(acc, id, true); err != nil {
				t.Fatalf("SetFlagged %s: %v", id, err)
			}
		}
	}
	for folder, ids := range byFolder {
		if err := folderindex.ReplaceAll(acc, folder, ids); err != nil {
			t.Fatalf("index %s: %v", folder, err)
		}
	}
	items := []label.Item{
		{Name: "INBOX", FullName: "INBOX", IsLabel: true},
		{Name: "Archive", FullName: "Archive", IsLabel: true},
	}
	data, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(acc.Path(), "labels_cache.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	mock := &mailclient.MockMailClient{
		Cfg:            &cfg_g.Config{SelectedAccount: "Work", AccountCache: acc},
		RawMessages:    raws,
		LabelItems:     items,
		InboxFolderVal: "INBOX",
	}
	m := newTuiModel(mock, "INBOX", nil)
	m.width, m.height = 100, 40
	return m
}

func flaggedSubjects(m *tuiModel) []string {
	out := make([]string, 0, len(m.emails))
	for _, e := range m.emails {
		out = append(out, e.Subject)
	}
	slices.Sort(out)
	return out
}

func openFlagged(t *testing.T, m *tuiModel) {
	t.Helper()
	_, cmd := m.openFlaggedView()
	drain(t, m, cmd)
	if want := virtualFolderPrefix + flaggedViewName; m.currentF != want {
		t.Fatalf("currentF = %q, want %q", m.currentF, want)
	}
}

// The view holds exactly the flagged messages, from every folder,
// each row still knowing the folder it came from.
func TestFlaggedViewShowsOnlyFlagged(t *testing.T) {
	m := flaggedViewFixture(t, map[email.ID]bool{"m1": true, "m3": true})
	openFlagged(t, m)
	want := []string{"Flagged one", "Flagged two"}
	if got := flaggedSubjects(m); !slices.Equal(got, want) {
		t.Fatalf("subjects = %v, want %v", got, want)
	}
	if box := m.virtualBox; box == nil || box.FolderMap["m1"] != "INBOX" || box.FolderMap["m3"] != "Archive" {
		t.Fatalf("FolderMap = %+v, want m1 in INBOX and m3 in Archive", box)
	}
	if view := m.View(); !strings.Contains(view, "Flagged") || !strings.Contains(view, "Flagged one") {
		t.Errorf("view does not title or list the flagged mail:\n%s", view)
	}
}

// An empty Flagged view says so in the words that explain filling it.
func TestFlaggedViewEmptySaysHowToFlag(t *testing.T) {
	m := flaggedViewFixture(t, nil)
	openFlagged(t, m)
	if len(m.emails) != 0 {
		t.Fatalf("emails = %+v, want none", m.emails)
	}
	if view := m.View(); !strings.Contains(view, flaggedEmptyText) {
		t.Errorf("empty view lacks %q:\n%s", flaggedEmptyText, view)
	}
}

// Refreshing the view rebuilds it: a message unflagged since it
// opened is gone, not resurrected from the saved snapshot.
func TestFlaggedViewRefreshRebuilds(t *testing.T) {
	m := flaggedViewFixture(t, map[email.ID]bool{"m1": true, "m3": true})
	openFlagged(t, m)
	acc := m.client.Config().AccountCache
	if err := msg.SetFlagged(acc, "m1", false); err != nil {
		t.Fatal(err)
	}
	drain(t, m, press(m, "R"))
	if got := flaggedSubjects(m); !slices.Equal(got, []string{"Flagged two"}) {
		t.Fatalf("after unflagging m1 and R: %v, want only Flagged two", got)
	}
}

// The folder tree lists Flagged beside the server folders with its
// count, and Enter on it opens the view.
func TestFlaggedViewInFolderTreeWithCount(t *testing.T) {
	m := flaggedViewFixture(t, map[email.ID]bool{"m1": true, "m3": true})
	m.Update(foldersLoadedMsg{folders: []label.Item{
		{Name: "INBOX", FullName: "INBOX", IsLabel: true, MessagesTotal: 2, MessagesUnread: 2},
		{Name: "Archive", FullName: "Archive", IsLabel: true, MessagesTotal: 1, MessagesUnread: 1},
	}})
	var node *label.TreeNode
	for _, n := range m.globalTree {
		if n.FullName == flaggedTreeFolder {
			node = n
		}
	}
	if node == nil {
		t.Fatalf("folder tree lacks %q: %+v", flaggedTreeFolder, m.globalTree)
	}
	if node.MessagesTotal != 2 || node.MessagesUnread != 2 {
		t.Errorf("Flagged node counts = %d/%d, want 2 unread of 2", node.MessagesUnread, node.MessagesTotal)
	}
	press(m, "f")
	if view := email.StripEscapeSequences(m.View()); !strings.Contains(view, "Flagged (2/2)") {
		t.Errorf("tree does not show Flagged with its count:\n%s", view)
	}
	// Enter on the Flagged row opens the view.
	for i, e := range m.entries {
		if e.Node != nil && e.Node.FullName == flaggedTreeFolder {
			m.cursor = i
		}
	}
	drain(t, m, press(m, "enter"))
	if want := virtualFolderPrefix + flaggedViewName; m.currentF != want {
		t.Fatalf("tree Enter opened %q, want %q", m.currentF, want)
	}
	if got := flaggedSubjects(m); !slices.Equal(got, []string{"Flagged one", "Flagged two"}) {
		t.Fatalf("subjects from the tree = %v", got)
	}
}

// Help search finds the Flagged view as "flag" and "starred", and
// Enter on it opens it at once -- a view needs no confirm.
func TestFlaggedViewFromHelpSearch(t *testing.T) {
	m := flaggedViewFixture(t, map[email.ID]bool{"m1": true})
	for _, q := range []string{"flag", "starred"} {
		found := false
		for _, e := range searchHelpEntries(m.helpEntries(), q) {
			if e.view == flaggedViewName {
				found = true
			}
		}
		if !found {
			t.Errorf("help search %q does not find the Flagged view", q)
		}
	}
	press(m, "?")
	press(m, "/")
	typeText(m, "starred")
	cmd := press(m, "enter")
	if m.helpConfirm != nil {
		t.Fatal("opening the Flagged view asked to confirm")
	}
	drain(t, m, cmd)
	if m.currentF != virtualFolderPrefix+flaggedViewName {
		t.Fatalf("Enter opened %q, want the Flagged view", m.currentF)
	}
	if m.showHelp {
		t.Fatal("help stayed open after opening the Flagged view")
	}
	if got := flaggedSubjects(m); !slices.Equal(got, []string{"Flagged one"}) {
		t.Fatalf("subjects = %v, want only Flagged one", got)
	}
}
