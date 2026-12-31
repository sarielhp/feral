package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/unicodetest"
)

// screenerFixture is an account "Home" whose Screener folder holds two
// messages from alice@new.example and one from bob@new.example, behind
// the caching decorator, with a real config.json on disk for approve to
// record into through cfg_g.
func screenerFixture(t *testing.T) (*tuiModel, *mailclient.MockMailClient, string) {
	t.Helper()
	cfg_g.ForbidConfigWrites(false)
	cacheDir := t.TempDir()
	cfgDir := t.TempDir()
	acct := cachedir.At(cacheDir)
	raw := func(id, from, subject string, day int) []byte {
		date := time.Date(2026, 1, day, 9, 0, 0, 0, time.UTC).Format(time.RFC1123Z)
		return []byte(fmt.Sprintf("Message-ID: <%s@new.example>\r\nDate: %s\r\nFrom: %s\r\n"+
			"To: Home <home@example.com>\r\nSubject: %s\r\n\r\nBody.\r\n", id, date, from, subject))
	}
	raws := map[email.ID][]byte{
		"scr1": raw("scr1", "Alice <alice@new.example>", "First hello", 1),
		"scr2": raw("scr2", "Alice <alice@new.example>", "Second hello", 3),
		"scr3": raw("scr3", "Bob <bob@new.example>", "Bob here", 2),
	}
	ids := []email.ID{"scr1", "scr2", "scr3"}
	for _, id := range ids {
		if err := msg.Store(acct, id, raws[id], time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := folderindex.ReplaceAll(acct, "Screener", ids); err != nil {
		t.Fatal(err)
	}
	seed := []byte(`{"accounts":[{"name":"Home","type":"gmail","username":"home@example.com"}]}`)
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), seed, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{
		SelectedAccount: "Home",
		Accounts:        []cfg_acc.AccountConfig{{Name: "Home", Type: "gmail", Username: "home@example.com"}},
		AccountCache:    acct,
		Paths:           cfg_g.Paths{CacheRoot: cacheDir, ConfigDir: cfgDir},
	}
	mock := &mailclient.MockMailClient{
		Cfg: cfg, RawMessages: raws, InboxFolderVal: "INBOX",
		Labels:        []string{"INBOX", "Screener", "Trash", "Spam"},
		DownloadedIDs: map[string][]email.ID{"Screener": ids},
	}
	client := mailclient.NewCheckingMailClient(cachingMock{mock}, "Home", nil)
	bk := &Backend{Folders: stubFolders{
		ArchiveFn: fixedFolder("Archive"), TrashFn: fixedFolder("Trash"), SpamFn: fixedFolder("Spam")}}
	m := newTuiModel(client, "INBOX", bk)
	m.cfg = cfg
	m.width, m.height = 100, 30
	m.currentF = "INBOX"
	m.loadCachedEmailsForFolder("INBOX")
	return m, mock, cfgDir
}

func screenerKeys(m *tuiModel, ks ...string) {
	for _, k := range ks {
		settle(m, press(m, k))
	}
}

func openScreenerView(t *testing.T, m *tuiModel) {
	t.Helper()
	screenerKeys(m, ";", "n")
	if m.screener == nil || !m.screener.open || m.keyScreen() != scrScreener {
		t.Fatalf(";n did not open the screener view (screen %s)", m.keyScreen())
	}
}

func approvedOnDisk(t *testing.T, cfgDir string) []string {
	t.Helper()
	list, err := cfg_g.LoadApprovedSenders(cfg_g.ApprovedSendersPath(cfgDir, "Home"))
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func screenerGroupAddrs(m *tuiModel) []string {
	var out []string
	for _, g := range m.screener.groups {
		out = append(out, g.addr)
	}
	return out
}

func TestScreener_GroupsBySender(t *testing.T) {
	m, _, _ := screenerFixture(t)
	if view := m.View(); !strings.Contains(view, "Screener: 3") {
		t.Fatalf("status line does not count the Screener folder:\n%s", view)
	}
	openScreenerView(t, m)
	if got := screenerGroupAddrs(m); !slices.Equal(got, []string{"alice@new.example", "bob@new.example"}) {
		t.Fatalf("groups = %v, want alice then bob (sorted by sender)", got)
	}
	alice := m.screener.groups[0]
	if alice.name != "Alice" || len(alice.ids) != 2 || alice.newestSubject != "Second hello" || alice.repID != "scr2" {
		t.Errorf("alice group = %+v, want 2 messages, newest 'Second hello'", alice)
	}
	view := m.View()
	for _, want := range []string{"Alice <alice@new.example>", "Second hello", "Bob here"} {
		if !strings.Contains(view, want) {
			t.Errorf("screener view does not show %q:\n%s", want, view)
		}
	}
	// l (later) leaves the sender waiting and moves the cursor on.
	screenerKeys(m, "l")
	if m.screener.cursor != 1 || m.screener.total() != 3 {
		t.Fatalf("after l: cursor %d, waiting %d; want cursor on bob, all still waiting",
			m.screener.cursor, m.screener.total())
	}
	screenerKeys(m, "esc")
	if m.screener != nil || m.keyScreen() != scrList {
		t.Fatalf("Esc did not close the screener view (screen %s)", m.keyScreen())
	}
}

func TestScreener_ApproveMovesThenRecords(t *testing.T) {
	m, mock, cfgDir := screenerFixture(t)
	openScreenerView(t, m)
	screenerKeys(m, "y")
	if len(mock.MovedEmails) != 1 {
		t.Fatalf("moves = %+v, want one MoveEmail to the inbox", mock.MovedEmails)
	}
	move := mock.MovedEmails[0]
	if !sameIDs(move.MessageIDs, []email.ID{"scr1", "scr2"}) || move.SourceLabel != "Screener" || move.DestLabel != "INBOX" {
		t.Errorf("move = %+v, want scr1+scr2 Screener -> INBOX", move)
	}
	if len(mock.MovedToInbox) != 0 {
		t.Errorf("approve used MoveToInbox (%v), which trains; want MoveEmail only", mock.MovedToInbox)
	}
	if got := approvedOnDisk(t, cfgDir); !slices.Equal(got, []string{"alice@new.example"}) {
		t.Fatalf("approved_senders on disk = %v, want alice recorded after the move", got)
	}
	if got := m.cfg.Accounts[0].ApprovedSenders; !slices.Equal(got, []string{"alice@new.example"}) {
		t.Errorf("in-memory approved senders = %v", got)
	}
	if got := screenerGroupAddrs(m); !slices.Equal(got, []string{"bob@new.example"}) {
		t.Errorf("groups after approve = %v, want only bob", got)
	}
	if !strings.Contains(m.saveStatus, "Approved alice@new.example") || !strings.Contains(m.saveStatus, "z to undo") {
		t.Errorf("status %q, want the approval reported with its undo offer", m.saveStatus)
	}
	if len(m.undoStack) != 1 {
		t.Fatalf("undo stack holds %d entries, want the approval recorded", len(m.undoStack))
	}
}

func TestScreener_ApproveFailedMoveRecordsNothing(t *testing.T) {
	m, mock, cfgDir := screenerFixture(t)
	mock.FailOn = map[string]error{"MoveEmail": errors.New("server refused the move")}
	openScreenerView(t, m)
	screenerKeys(m, "y")
	if len(mock.MovedEmails) != 0 {
		t.Fatalf("moves = %+v, want none accepted", mock.MovedEmails)
	}
	if got := approvedOnDisk(t, cfgDir); len(got) != 0 {
		t.Fatalf("approved_senders = %v after a failed move, want nothing recorded", got)
	}
	if m.screener.total() != 3 || len(m.undoStack) != 0 {
		t.Errorf("after a failed move: waiting %d, undo %d; want all still waiting, no undo entry",
			m.screener.total(), len(m.undoStack))
	}
	for _, want := range []string{"scr1", "scr2", "not recorded"} {
		if !strings.Contains(m.saveStatus, want) {
			t.Errorf("status %q does not say which messages failed (%q)", m.saveStatus, want)
		}
	}
	if !m.showError {
		t.Error("a failed approve is not shown as an error")
	}
}

// A partial move records no approval, but what did move is undoable: z
// moves it back to Screener and removes no approval, since none was added.
func TestScreener_ApprovePartialMoveRecordsNoApproval(t *testing.T) {
	m, mock, cfgDir := screenerFixture(t)
	mock.FailOn = map[string]error{"MoveEmail": &mailclient.PartialMoveError{
		Failed: []email.ID{"scr2"}, Err: errors.New("server refused scr2")}}
	openScreenerView(t, m)
	screenerKeys(m, "y")
	if got := approvedOnDisk(t, cfgDir); len(got) != 0 {
		t.Fatalf("approved_senders = %v after a partial move, want nothing recorded", got)
	}
	if len(m.undoStack) != 1 || len(m.undoStack[0].batches) != 1 {
		t.Fatalf("undo stack after a partial move = %+v, want one entry for what moved", m.undoStack)
	}
	if b := m.undoStack[0].batches[0]; !sameIDs(b.ids, []email.ID{"scr1"}) || b.approvedSender != "" {
		t.Errorf("undo batch = ids %v, approved sender %q; want only the moved scr1 and no approval", b.ids, b.approvedSender)
	}
	alice := m.screener.groups[0]
	if alice.addr != "alice@new.example" || !sameIDs(alice.ids, []email.ID{"scr2"}) {
		t.Errorf("alice group after the partial move = %+v, want only the failed scr2 left", alice)
	}
	if !strings.Contains(m.saveStatus, "scr2") || !strings.Contains(m.saveStatus, "not recorded") {
		t.Errorf("status %q does not name the message that failed", m.saveStatus)
	}
}

func TestScreener_UndoApproveMovesBackAndUnapproves(t *testing.T) {
	m, mock, cfgDir := screenerFixture(t)
	openScreenerView(t, m)
	screenerKeys(m, "y")
	if got := approvedOnDisk(t, cfgDir); !slices.Equal(got, []string{"alice@new.example"}) {
		t.Fatalf("approved = %v, want alice before undo", got)
	}
	moves := len(mock.MovedEmails)
	screenerKeys(m, "z")
	if len(mock.MovedEmails) != moves+1 {
		t.Fatalf("z made %d moves, want one back to Screener", len(mock.MovedEmails)-moves)
	}
	back := mock.MovedEmails[moves]
	if !sameIDs(back.MessageIDs, []email.ID{"scr1", "scr2"}) || back.SourceLabel != "INBOX" || back.DestLabel != "Screener" {
		t.Errorf("undo move = %+v, want scr1+scr2 INBOX -> Screener", back)
	}
	if got := approvedOnDisk(t, cfgDir); len(got) != 0 {
		t.Fatalf("approved_senders = %v after undo, want the approval removed", got)
	}
	if got := screenerGroupAddrs(m); !slices.Equal(got, []string{"alice@new.example", "bob@new.example"}) {
		t.Errorf("groups after undo = %v, want alice waiting again", got)
	}
	if m.saveStatus != "Undone: Approved 2" {
		t.Errorf("status %q, want %q", m.saveStatus, "Undone: Approved 2")
	}
}

func TestScreener_Refusals(t *testing.T) {
	cases := []struct {
		name string
		set  func(cfg *cfg_g.Config)
		want string
	}{
		{"read-only session", func(cfg *cfg_g.Config) { cfg.ReadOnly = true }, "Read-Only"},
		{"dry-run", func(cfg *cfg_g.Config) { cfg.DryRun = true }, "--dry-run"},
		{"refusing account", func(cfg *cfg_g.Config) { cfg.Accounts[0].ReadOnly = true }, "Read-Only"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, mock, cfgDir := screenerFixture(t)
			tc.set(m.cfg)
			openScreenerView(t, m)
			screenerKeys(m, "y")
			if len(mock.MovedEmails) != 0 {
				t.Errorf("y moved %+v under %s, want refused before acting", mock.MovedEmails, tc.name)
			}
			if got := approvedOnDisk(t, cfgDir); len(got) != 0 {
				t.Errorf("approved_senders = %v under %s, want nothing recorded", got, tc.name)
			}
			if !strings.Contains(m.saveStatus, tc.want) {
				t.Errorf("status %q does not refuse clearly (%q)", m.saveStatus, tc.want)
			}
			if m.screener.total() != 3 {
				t.Errorf("waiting = %d after the refused approve, want 3", m.screener.total())
			}
			screenerKeys(m, "B")
			if m.blockModalOpen {
				t.Error("B opened the block modal under a refusal, want refused before acting")
			}
		})
	}
}

func TestScreener_BlockUsesExistingPath(t *testing.T) {
	m, mock, cfgDir := screenerFixture(t)
	openScreenerView(t, m)
	screenerKeys(m, "j", "B") // bob's group
	if !m.blockModalOpen || m.blockSenderEmail != "bob@new.example" || m.blockMessageID != "scr3" {
		t.Fatalf("B opened block %v for %q (%s), want bob@new.example (scr3)",
			m.blockModalOpen, m.blockSenderEmail, m.blockMessageID)
	}
	screenerKeys(m, "t") // Trash, through the existing modal
	if m.blockModalOpen {
		t.Fatal("the block modal stayed open after choosing Trash")
	}
	fc, err := cfg_g.LoadConfigFile(filepath.Join(cfgDir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, acc := range *fc.Accounts {
		for _, r := range acc.Rules {
			if r.Sender == "bob@new.example" {
				found = true
			}
		}
	}
	if !found {
		t.Error("blocking from the screener wrote no rule through the existing block path")
	}
	if len(mock.MovedEmails) == 0 {
		t.Fatal("the block made no move")
	}
	last := mock.MovedEmails[len(mock.MovedEmails)-1]
	if !sameIDs(last.MessageIDs, []email.ID{"scr3"}) || last.SourceLabel != "Screener" || last.DestLabel != "Trash" {
		t.Errorf("block move = %+v, want scr3 Screener -> Trash", last)
	}
	if got := screenerGroupAddrs(m); !slices.Equal(got, []string{"alice@new.example"}) {
		t.Errorf("groups after blocking bob = %v, want only alice", got)
	}
}

// A block whose server rule could not be set still filed the message: the
// sender leaves the Screener, and the error is shown. The sender stayed listed,
// with a message no longer there.
func TestScreener_BlockWithoutServerRuleStillFilesTheMessage(t *testing.T) {
	m, mock, _ := screenerFixture(t)
	openScreenerView(t, m)
	mock.FailOn = map[string]error{"ExportRules": errors.New("403")}
	screenerKeys(m, "j", "B", "t")
	if got := screenerGroupAddrs(m); !slices.Equal(got, []string{"alice@new.example"}) {
		t.Errorf("groups after the block = %v, want only alice", got)
	}
	if !m.showError || m.err == nil || !strings.Contains(m.err.Error(), "403") {
		t.Errorf("error shown = %v, want the server's refusal", m.err)
	}

	mock.FailOn["MoveEmail"] = errors.New("no")
	screenerKeys(m, "B", "t")
	if got := screenerGroupAddrs(m); len(got) != 1 {
		t.Errorf("groups after a block that moved nothing = %v, want alice still waiting", got)
	}
}

func TestScreener_ViewFitsWidths(t *testing.T) {
	m, _, _ := screenerFixture(t)
	long := "山田 花子 <hanako@jp.example> and a subject with wide characters 日本語の長い件名です " +
		"and an emoji 👩‍💻 plus enough ordinary words to wrap past every pane width there is"
	m.screener = &screenerState{
		open: true, folder: "Screener", account: "Home",
		groups: []screenerGroup{
			{name: unicodetest.Zuzic.Name, addr: unicodetest.Zuzic.Email,
				ids: []email.ID{"u1", "u2"}, newestSubject: long, repID: "u2"},
			{name: unicodetest.People[12].Name, addr: unicodetest.People[12].Email,
				ids: []email.ID{"u3"}, newestSubject: "短い件名", repID: "u3"},
		},
	}
	for _, w := range []int{60, 80, 120} {
		m.width, m.height = w, 30
		for _, line := range tooWide(m.View(), w) {
			t.Errorf("screener at %d columns: a line is clipped: %q", w, line)
		}
	}
}

// A move that succeeded but whose approval could not be recorded is still
// undoable: the messages are in the inbox, and z must reach them.
func TestScreener_ApproveUnrecordedIsUndoable(t *testing.T) {
	m, _, cfgDir := screenerFixture(t)
	openScreenerView(t, m)
	cfg_g.ForbidConfigWrites(true)
	t.Cleanup(func() { cfg_g.ForbidConfigWrites(false) })
	screenerKeys(m, "y")
	if got := approvedOnDisk(t, cfgDir); len(got) != 0 {
		t.Fatalf("approved_senders = %v, want nothing recorded", got)
	}
	if !strings.Contains(m.saveStatus, "not recorded") {
		t.Fatalf("status %q does not say the approval was not recorded", m.saveStatus)
	}
	if len(m.undoStack) != 1 || len(m.undoStack[0].batches) != 1 {
		t.Fatalf("undo stack = %+v, want one entry for the moved messages", m.undoStack)
	}
	if b := m.undoStack[0].batches[0]; !sameIDs(b.ids, []email.ID{"scr1", "scr2"}) || b.approvedSender != "" {
		t.Errorf("undo batch = ids %v, approved sender %q; want scr1, scr2 and no approval", b.ids, b.approvedSender)
	}
}
