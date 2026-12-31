package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// TestSnoozeIsUndoable: archiving then snoozing another message puts the
// snooze on the undo stack, so z undoes the snooze and its record rather than
// reaching past it to undo the older archive.
func TestSnoozeIsUndoable(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.keys("E")
	if len(b.m.undoStack) != 1 {
		t.Fatalf("precondition: archive recorded %d undo entries, want 1", len(b.m.undoStack))
	}
	b.selectID(t, "m2")
	press(b.m, "H")
	typeLine(b.m, "+2h")
	cmd := press(b.m, "enter")
	if cmd == nil {
		t.Fatal("Enter did not start the snooze")
	}
	done, ok := cmd().(snoozeDoneMsg)
	if !ok || done.err != nil {
		t.Fatalf("snooze command returned %#v", done)
	}
	_, next := b.m.Update(done)
	if len(b.m.undoStack) != 2 {
		t.Fatalf("after snooze done: %d undo entries, want archive and snooze", len(b.m.undoStack))
	}
	if got := snoozeRecord(t, b.m.cfg.CacheRoot); len(got) != 1 || got[0].ID != "m2" {
		t.Fatalf("snooze record = %+v, want m2", got)
	}
	settle(b.m, next)

	moves := len(b.mock.MovedEmails)
	b.keys("z")
	if len(b.mock.MovedEmails) != moves+1 {
		t.Fatalf("z made %d moves, want the snooze move back", len(b.mock.MovedEmails)-moves)
	}
	back := b.mock.MovedEmails[moves]
	if !sameIDs(back.MessageIDs, []email.ID{"m2"}) || back.SourceLabel != "Snoozed" || back.DestLabel != "INBOX" {
		t.Errorf("undo moved %+v; want m2 from Snoozed back to INBOX", back)
	}
	if got := snoozeRecord(t, b.m.cfg.CacheRoot); len(got) != 0 {
		t.Errorf("snooze record after undo = %+v, want withdrawn", got)
	}
	if len(b.m.undoStack) != 1 || b.m.undoStack[0].verb != "Archived" {
		t.Errorf("undo stack after snooze undo = %+v, want the older archive left", b.m.undoStack)
	}
}

// A failed move back keeps the snooze record, since the message still waits
// in Snoozed and only the record can bring it back.
func TestSnoozeUndoKeepsRecordWhenMoveFails(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.selectID(t, "m1")
	press(b.m, "H")
	typeLine(b.m, "+2h")
	cmd := press(b.m, "enter")
	done := cmd().(snoozeDoneMsg)
	if done.err != nil {
		t.Fatalf("snooze failed: %v", done.err)
	}
	_, next := b.m.Update(done)
	settle(b.m, next)
	if len(snoozeRecord(t, b.m.cfg.CacheRoot)) != 1 {
		t.Fatal("precondition: snooze recorded nothing")
	}
	b.mock.FailOn = map[string]error{"MoveEmail": errors.New("server refused the move back")}
	b.keys("z")
	if got := snoozeRecord(t, b.m.cfg.CacheRoot); len(got) != 1 || got[0].ID != "m1" {
		t.Errorf("snooze record after a failed move back = %+v, want kept", got)
	}
}

// TestUndoSnoozeSelection: after undo the list reloads with the restored
// message selected, not the neighbour the action left under the cursor.
func TestUndoSelectsRestoredMessage(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.selectID(t, "m1")
	b.keys("E")
	if b.m.selectedID == "m1" {
		t.Fatalf("precondition: cursor still on m1 after archive: %q", b.m.selectedID)
	}
	b.keys("z")
	if b.m.selectedID != "m1" {
		t.Errorf("selectedID after undo = %q, want restored m1", b.m.selectedID)
	}
	if b.m.eIdx < 0 || b.m.eIdx >= len(b.m.emails) || b.m.emails[b.m.eIdx].ID != "m1" {
		t.Errorf("cursor at %d after undo, want the restored m1", b.m.eIdx)
	}
}

// TestThreadExpansionRestoredAfterDoneAndUndo: removing one message of a
// folded thread restores the thread's folded state when the action finishes,
// and an undo that brings the message back leaves it folded too.
func TestThreadExpansionRestoredAfterDoneAndUndo(t *testing.T) {
	b := threadUndoFixture(t)
	if len(b.m.emails) != 1 || b.m.emails[0].ID != "e0" || !b.m.emails[0].ThreadCollapsed {
		t.Fatalf("precondition: visible = %+v, want only folded root e0", b.m.emails)
	}
	b.keys("d", "y")
	if len(b.m.emails) != 1 || b.m.emails[0].ID != "e1" || !b.m.emails[0].ThreadCollapsed {
		t.Fatalf("after delete done: visible = %+v, want only folded remaining root e1", b.m.emails)
	}
	b.mock.DownloadedIDs["INBOX"] = []email.ID{"e0", "e1", "e2"}
	b.keys("z")
	if len(b.m.emails) != 1 || b.m.emails[0].ID != "e0" || !b.m.emails[0].ThreadCollapsed {
		t.Errorf("after undo: visible = %+v, want only folded root e0", b.m.emails)
	}
}

// Two removals from one folded thread overlap: the second starts while the
// first has the thread open, and took that for how the user had it, so the
// thread stayed unfolded.
func TestOverlappingRemovalsFoldTheThreadAgain(t *testing.T) {
	b := threadUndoFixture(t)
	b.m.expandThreadForRemoval("e1")
	b.m.expandThreadForRemoval("e2")
	b.m.restoreThreadExpansion("e1")
	b.m.restoreThreadExpansion("e2")
	if len(b.m.emails) != 1 || !b.m.emails[0].ThreadCollapsed {
		t.Errorf("visible = %+v, want the thread folded as it was", b.m.emails)
	}
}

// threadUndoFixture is an account whose INBOX holds one folded thread
// e0 <- e1 <- e2, behind the caching decorator so undo can reload it.
func threadUndoFixture(t *testing.T) *undoBox {
	t.Helper()
	dir := t.TempDir()
	acct := cachedir.At(dir)
	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	raws := map[email.ID][]byte{
		"e0": []byte(fmt.Sprintf("Message-ID: <e0@undo.example>\r\nDate: %s\r\nFrom: S <s@undo.example>\r\nSubject: Thread\r\n\r\nRoot.\r\n", base.Format(time.RFC1123Z))),
		"e1": []byte(fmt.Sprintf("Message-ID: <e1@undo.example>\r\nIn-Reply-To: <e0@undo.example>\r\nDate: %s\r\nFrom: S <s@undo.example>\r\nSubject: Re: Thread\r\n\r\nFirst reply.\r\n", base.Add(time.Minute).Format(time.RFC1123Z))),
		"e2": []byte(fmt.Sprintf("Message-ID: <e2@undo.example>\r\nIn-Reply-To: <e1@undo.example>\r\nDate: %s\r\nFrom: S <s@undo.example>\r\nSubject: Re: Thread\r\n\r\nSecond reply.\r\n", base.Add(2*time.Minute).Format(time.RFC1123Z))),
	}
	ids := []email.ID{"e0", "e1", "e2"}
	for _, id := range ids {
		if err := msg.Store(acct, id, raws[id], time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := folderindex.ReplaceAll(acct, "INBOX", ids); err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{SelectedAccount: "Home", Accounts: []cfg_acc.AccountConfig{{Name: "Home", Type: "jmap"}},
		AccountCache: acct, Paths: cfg_g.Paths{CacheRoot: dir, ConfigDir: t.TempDir()}, Policy: cfg_g.Policy{SpamFolder: "Spam"}}
	mock := &mailclient.MockMailClient{Cfg: cfg, RawMessages: raws, InboxFolderVal: "INBOX", BackendTypeVal: "jmap",
		Labels: []string{"INBOX", "Archive", "Trash", "Spam"}, DownloadedIDs: map[string][]email.ID{"INBOX": ids}}
	client := mailclient.NewCheckingMailClient(cachingMock{mock}, "Home", nil)
	bk := &Backend{Folders: stubFolders{ArchiveFn: fixedFolder("Archive"), TrashFn: fixedFolder("Trash"), SpamFn: fixedFolder("Spam")}}
	m := newTuiModel(client, "INBOX", bk)
	m.cfg = cfg
	m.width, m.height = 100, 30
	m.mode = modeIndex
	m.currentF = "INBOX"
	m.loadCachedEmailsForFolder("INBOX")
	b := &undoBox{m: m, mock: mock, acct: acct}
	b.selectID(t, "e0")
	return b
}

// TestSameDateOrderStableAcrossRebuilds: messages sharing a date keep one
// order across rebuilds even when the input rows arrive shuffled.
func TestSameDateOrderStableAcrossRebuilds(t *testing.T) {
	base := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	rows := make([]email.Email, 0, 6)
	for i := range 6 {
		id := fmt.Sprintf("m%d", i)
		rows = append(rows, email.Email{
			ID: email.ID(id), Subject: "Subject " + id, MessageID: email.HeaderID("<" + id + "@x>"),
			FromRaw: "A <a@b.com>", EmailDate: base,
		})
	}
	shuffles := [][]int{{0, 1, 2, 3, 4, 5}, {5, 3, 1, 0, 2, 4}, {2, 4, 0, 5, 1, 3}, {1, 5, 4, 2, 3, 0}}
	for _, opt := range []SortOption{SortThreads, SortDate, SortDateReceived, SortFrom, SortTo, SortSubject, SortSize, SortScore} {
		t.Run(opt.String(), func(t *testing.T) {
			var want []email.ID
			for _, perm := range shuffles {
				m := newTuiModel(nil, "INBOX", nil)
				m.sortOption = opt
				m.rawEmails = nil
				for _, idx := range perm {
					m.rawEmails = append(m.rawEmails, rows[idx])
				}
				m.rebuildVisibleEmails()
				got := make([]email.ID, len(m.emails))
				for i, e := range m.emails {
					got[i] = e.ID
				}
				if want == nil {
					want = got
					continue
				}
				if !slices.Equal(got, want) {
					t.Fatalf("order changed from %v to %v for shuffled input %v", want, got, perm)
				}
			}
		})
	}
}

// folderFetchCounter records how many folder listings were asked of the
// backend, so a test can prove N, x and opening a message fetch none.
type folderFetchCounter struct {
	*mailclient.MockMailClient
	calls int
}

func (c *folderFetchCounter) GetLabelItems() ([]cfg_acc.Item, error) {
	c.calls++
	return c.MockMailClient.GetLabelItems()
}

func folderRefreshFixture(t *testing.T, items []cfg_acc.Item) (*tuiModel, *folderFetchCounter, *cfg_g.Config) {
	t.Helper()
	dir := t.TempDir()
	cfg := &cfg_g.Config{SelectedAccount: "Work", Accounts: []cfg_acc.AccountConfig{{Name: "Work", Type: "jmap"}},
		Paths: cfg_g.Paths{CacheRoot: dir}, AccountCache: cachedir.At(dir)}
	mock := &mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX", LabelItems: items}
	counter := &folderFetchCounter{MockMailClient: mock}
	bk := &Backend{Folders: stubFolders{ArchiveFn: fixedFolder("Archive"), TrashFn: fixedFolder("Trash"), SpamFn: fixedFolder("Spam")}}
	m := newTuiModel(counter, "INBOX", bk)
	m.cfg = cfg
	m.width, m.height = 100, 30
	m.mode = modeIndex
	m.currentF = "INBOX"
	m.Update(foldersLoadedMsg{folders: items})
	return m, counter, cfg
}

func treeNode(t *testing.T, m *tuiModel, name string) *label.TreeNode {
	t.Helper()
	for _, root := range m.globalTree {
		var find func(n *label.TreeNode) *label.TreeNode
		find = func(n *label.TreeNode) *label.TreeNode {
			if strings.EqualFold(n.FullName, name) {
				return n
			}
			for _, c := range n.Children {
				if got := find(c); got != nil {
					return got
				}
			}
			return nil
		}
		if got := find(root); got != nil {
			return got
		}
	}
	return nil
}

// TestSnoozeDoneAddsSnoozedFolder: after a snooze completes, the folder the
// snooze just created appears in the folder list without an account switch.
func TestSnoozeDoneAddsSnoozedFolder(t *testing.T) {
	before := []cfg_acc.Item{
		{Name: "INBOX", FullName: "INBOX", IsLabel: true, MessagesTotal: 1, MessagesUnread: 1},
	}
	m, mock, _ := setupTestComposeModel(t, false)
	m.bk.Folders = stubFolders{ArchiveFn: fixedFolder("Archive"), TrashFn: fixedFolder("Trash"), SpamFn: fixedFolder("Spam")}
	m.Update(foldersLoadedMsg{folders: before})
	const id = email.ID("snz-j")
	m.emails = []email.Email{{ID: id, Subject: "Later", FromRaw: "Alice <alice@example.com>"}}
	m.rawEmails = []email.Email{{ID: id, Subject: "Later", FromRaw: "Alice <alice@example.com>"}}
	m.eIdx, m.selectedID, m.mode, m.currentF = 0, id, modeIndex, "INBOX"

	press(m, "H")
	typeLine(m, "+2h")
	cmd := press(m, "enter")
	if cmd == nil {
		t.Fatal("Enter did not start the snooze")
	}
	done, ok := cmd().(snoozeDoneMsg)
	if !ok || done.err != nil {
		t.Fatalf("snooze returned %#v", done)
	}
	mock.LabelItems = append(append([]cfg_acc.Item(nil), before...),
		cfg_acc.Item{Name: "Snoozed", FullName: "Snoozed", IsLabel: true, MessagesTotal: 1, MessagesUnread: 0})
	_, next := m.Update(done)
	drain(t, m, next)
	if treeNode(t, m, "Snoozed") == nil {
		t.Fatalf("Snoozed folder missing from tree after snooze done: %+v", m.folders)
	}
}

// TestMoveDoneRefreshesFolderCounts: an archive done re-fetches the folder
// list, and the tree shows the counts the server now reports.
func TestMoveDoneRefreshesFolderCounts(t *testing.T) {
	before := []cfg_acc.Item{
		{Name: "INBOX", FullName: "INBOX", IsLabel: true, MessagesTotal: 2, MessagesUnread: 2},
		{Name: "Archive", FullName: "Archive", IsLabel: true, MessagesTotal: 0, MessagesUnread: 0},
	}
	m, counter, _ := folderRefreshFixture(t, before)
	at := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	rows := []email.Email{
		{ID: "m1", Subject: "one", MessageID: "<m1>", EmailDate: at},
		{ID: "m2", Subject: "two", MessageID: "<m2>", EmailDate: at.Add(time.Minute)},
	}
	m.rawEmails = rows
	m.rebuildVisibleEmails()
	m.eIdx, m.selectedID = 0, "m1"
	cmd := press(m, "E")
	if cmd == nil {
		t.Fatal("E did not dispatch the archive")
	}
	done, ok := cmd().(archiveDoneMsg)
	if !ok {
		t.Fatalf("archive command returned %#v", done)
	}
	counter.MockMailClient.LabelItems = []cfg_acc.Item{
		{Name: "INBOX", FullName: "INBOX", IsLabel: true, MessagesTotal: 1, MessagesUnread: 1},
		{Name: "Archive", FullName: "Archive", IsLabel: true, MessagesTotal: 1, MessagesUnread: 1},
	}
	_, next := m.Update(done)
	drain(t, m, next)
	inbox := treeNode(t, m, "INBOX")
	archive := treeNode(t, m, "Archive")
	if inbox == nil || inbox.MessagesTotal != 1 || inbox.MessagesUnread != 1 {
		t.Errorf("INBOX node = %+v, want 1 total / 1 unread after refresh", inbox)
	}
	if archive == nil || archive.MessagesTotal != 1 || archive.MessagesUnread != 1 {
		t.Errorf("Archive node = %+v, want 1 total / 1 unread after refresh", archive)
	}
	if counter.calls == 0 {
		t.Error("archive done did not re-fetch the folder list")
	}
}

// TestUnreadChangesAdjustTreeLocallyWithoutFetch: N, x and opening a message
// change the tree's unread count locally and ask the server for no folder
// listing.
func TestUnreadChangesAdjustTreeLocallyWithoutFetch(t *testing.T) {
	items := []cfg_acc.Item{
		{Name: "INBOX", FullName: "INBOX", IsLabel: true, MessagesTotal: 3, MessagesUnread: 3},
	}
	t.Run("N toggles the current message", func(t *testing.T) {
		m, counter, _ := folderRefreshFixture(t, append([]cfg_acc.Item(nil), items...))
		at := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
		m.rawEmails = []email.Email{{ID: "m1", Subject: "one", MessageID: "<m1>", EmailDate: at}}
		m.rebuildVisibleEmails()
		m.eIdx, m.selectedID = 0, "m1"
		press(m, "N")
		if node := treeNode(t, m, "INBOX"); node == nil || node.MessagesUnread != 2 {
			t.Errorf("after marking read: node = %+v, want 2 unread", node)
		}
		press(m, "N")
		if node := treeNode(t, m, "INBOX"); node == nil || node.MessagesUnread != 3 {
			t.Errorf("after marking unread: node = %+v, want 3 unread", node)
		}
		if counter.calls != 0 {
			t.Errorf("N fetched folders %d times, want 0", counter.calls)
		}
	})
	t.Run("x marks the folder read", func(t *testing.T) {
		m, counter, _ := folderRefreshFixture(t, append([]cfg_acc.Item(nil), items...))
		at := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
		m.rawEmails = []email.Email{
			{ID: "m1", Subject: "one", MessageID: "<m1>", EmailDate: at},
			{ID: "m2", Subject: "two", MessageID: "<m2>", EmailDate: at.Add(time.Minute)},
		}
		m.rebuildVisibleEmails()
		press(m, "x")
		if node := treeNode(t, m, "INBOX"); node == nil || node.MessagesUnread != 1 {
			t.Errorf("after x: node = %+v, want 1 unread (3 - 2 read)", node)
		}
		if counter.calls != 0 {
			t.Errorf("x fetched folders %d times, want 0", counter.calls)
		}
	})
	t.Run("opening a message marks it read", func(t *testing.T) {
		m, counter, _ := folderRefreshFixture(t, append([]cfg_acc.Item(nil), items...))
		m.client.(*folderFetchCounter).MockMailClient.RawMessages = map[email.ID][]byte{
			"m1": []byte("Message-ID: <m1>\r\nFrom: A <a@b.com>\r\nSubject: one\r\n\r\nbody\r\n"),
		}
		m.rawEmails = []email.Email{{ID: "m1", Subject: "one", MessageID: "<m1>", EmailDate: time.Now()}}
		m.rebuildVisibleEmails()
		m.eIdx, m.selectedID = 0, "m1"
		press(m, "enter")
		if node := treeNode(t, m, "INBOX"); node == nil || node.MessagesUnread != 2 {
			t.Errorf("after opening: node = %+v, want 2 unread", node)
		}
		if counter.calls != 0 {
			t.Errorf("opening a message fetched folders %d times, want 0", counter.calls)
		}
	})
}

// TestFolderRefreshCoalesces: several actions completing while one folder
// fetch is in flight ask for at most one more fetch, not one per action.
func TestFolderRefreshCoalesces(t *testing.T) {
	items := []cfg_acc.Item{{Name: "INBOX", FullName: "INBOX", IsLabel: true, MessagesTotal: 3, MessagesUnread: 3}}
	m, counter, _ := folderRefreshFixture(t, items)
	at := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	m.rawEmails = []email.Email{
		{ID: "m1", Subject: "one", MessageID: "<m1>", EmailDate: at},
		{ID: "m2", Subject: "two", MessageID: "<m2>", EmailDate: at.Add(time.Minute)},
		{ID: "m3", Subject: "three", MessageID: "<m3>", EmailDate: at.Add(2 * time.Minute)},
	}
	m.rebuildVisibleEmails()
	var first tea.Cmd
	for i, id := range []email.ID{"m1", "m2", "m3"} {
		_, cmd := m.Update(archiveDoneMsg{id: id})
		if i == 0 {
			first = cmd
		} else if cmd != nil {
			t.Fatal("an archive done while one fetch is in flight returned a second fetch")
		}
	}
	if first == nil {
		t.Fatal("archive done did not start a folder fetch")
	}
	settle(m, first)
	if counter.calls != 2 {
		t.Fatalf("GetLabelItems calls = %d, want 2 (first fetch plus one coalesced pending)", counter.calls)
	}
}

// TestFolderTreeCursorKeptAcrossRefresh: a refresh that inserts folders before
// the cursor keeps the cursor on the same folder, not the same row index.
func TestFolderTreeCursorKeptAcrossRefresh(t *testing.T) {
	items := []cfg_acc.Item{
		{Name: "INBOX", FullName: "INBOX", IsLabel: true},
		{Name: "Work", FullName: "Work", IsLabel: true},
		{Name: "Zeta", FullName: "Zeta", IsLabel: true},
	}
	m, _, _ := folderRefreshFixture(t, items)
	m.treeOpen, m.showGlobalTree = true, true
	m.buildEntries()
	m.cursor = -1
	for i, e := range m.entries {
		if e.Node != nil && e.Node.FullName == "Zeta" {
			m.cursor = i
		}
	}
	if m.cursor < 0 {
		t.Fatal("Zeta not in the tree")
	}
	updated := append(append([]cfg_acc.Item(nil), items...), cfg_acc.Item{Name: "Aardvark", FullName: "Aardvark", IsLabel: true})
	m.Update(foldersLoadedMsg{folders: updated})
	if m.cursor < 0 || m.cursor >= len(m.entries) || m.entries[m.cursor].Node == nil || m.entries[m.cursor].Node.FullName != "Zeta" {
		got := ""
		if m.cursor >= 0 && m.cursor < len(m.entries) && m.entries[m.cursor].Node != nil {
			got = m.entries[m.cursor].Node.FullName
		}
		t.Errorf("cursor after refresh = %d (%q), want Zeta", m.cursor, got)
	}
}

// TestFailedUnspamKeepsUndoEntry: forgetting the older entry happens when the
// unspam really succeeded, not at the key, so a refusal leaves z able to undo
// the spam mark.
func TestFailedUnspamKeepsUndoEntry(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.keys("S", "y")
	if len(b.m.undoStack) != 1 {
		t.Fatalf("precondition: spam mark recorded %d entries, want 1", len(b.m.undoStack))
	}
	_, cmd := b.m.unspamEmailByID("m1")
	if cmd == nil {
		t.Fatal("unspam dispatched no command")
	}
	if len(b.m.undoStack) != 1 {
		t.Fatalf("unspam key press forgot the undo entry before the server answered")
	}
	b.m.Update(errMsg{id: "m1", err: errors.New("server refused the unspam")})
	if !b.m.showError {
		t.Fatal("precondition: refusal was not reported")
	}
	if len(b.m.undoStack) != 1 {
		t.Errorf("failed unspam left %d undo entries, want the spam entry kept", len(b.m.undoStack))
	}
}

// TestSpamBannerNamesUndoKey: the short banner after S names z, and U within
// its window is the ordinary unspam of the current selection, not a hidden
// retarget to the message just marked.
func TestSpamBannerNamesUndoKey(t *testing.T) {
	m := newTuiModel(nil, "", nil)
	m.mode, m.currentF, m.width, m.height = modeIndex, "INBOX", 120, 24
	at := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	m.rawEmails = []email.Email{
		{ID: "e0", Subject: "First", MessageID: "<e0>", FromRaw: "A <a@b.com>", EmailDate: at},
		{ID: "e1", Subject: "Second", MessageID: "<e1>", FromRaw: "B <b@b.com>", EmailDate: at.Add(time.Minute)},
	}
	m.rebuildVisibleEmails()
	m.eIdx, m.selectedID = 0, "e0"
	press(m, "S")
	press(m, "y")
	if !strings.Contains(m.undoSpamBanner, "z") || !strings.Contains(m.undoSpamBanner, "to undo") {
		t.Fatalf("banner = %q, want the undo key hint", m.undoSpamBanner)
	}
	if strings.Contains(m.undoSpamBanner, "pressing") || strings.Contains(m.undoSpamBanner, "'U'") {
		t.Errorf("banner still points at U: %q", m.undoSpamBanner)
	}
	if view := screenText(m); !strings.Contains(view, "z to undo") || strings.Contains(view, "pressing 'U'") {
		t.Errorf("screen does not show the undo hint:\n%s", view)
	}
	m.selectedID = "e1"
	m.eIdx = 1
	_, cmd := m.Update(key("U"))
	if cmd == nil {
		t.Fatal("U dispatched no command")
	}
	if m.pendingEmails["e1"] != pendingUnspam {
		t.Errorf("U unspammed %v, want the current selection e1", m.pendingEmails)
	}
	if m.pendingEmails["e0"] == pendingUnspam {
		t.Errorf("U retargeted to the just-spammed e0: %v", m.pendingEmails)
	}
}
