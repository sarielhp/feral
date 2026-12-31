package tui

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sarielhp/feral/bogofiltertest"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

var errPartialRefused = errors.New("server refused this message")

// partialMoveClient turns the mock's per-message refusals into a
// *mailclient.PartialMoveError, as a batch backend (JMAP) returns: the
// accepted IDs moved on the server, the refused ones did not.
type partialMoveClient struct {
	cachingMock
	refused map[email.ID]bool
}

func (c partialMoveClient) refusedIDs(ids []email.ID) []email.ID {
	var failed []email.ID
	for _, id := range ids {
		if c.refused[id] {
			failed = append(failed, id)
		}
	}
	return failed
}

func (c partialMoveClient) MoveEmail(ids []email.ID, source, dest label.Folder) error {
	err := c.MockMailClient.MoveEmail(ids, source, dest)
	if err == nil {
		return nil
	}
	return &mailclient.PartialMoveError{Failed: c.refusedIDs(ids), Err: err}
}

func (c partialMoveClient) ReportSpam(ids []email.ID, source label.Folder) error {
	err := c.MockMailClient.ReportSpam(ids, source)
	if err == nil {
		return nil
	}
	return &mailclient.PartialMoveError{Failed: c.refusedIDs(ids), Err: err}
}

// partialMoveFixture is undoFixture with a backend that refuses the given
// messages per-message, behind the caching decorator.
func partialMoveFixture(t *testing.T, fail map[email.ID]error) *undoBox {
	t.Helper()
	b := undoFixture(t, "jmap")
	b.mock.FailOnMessage = fail
	refused := make(map[email.ID]bool, len(fail))
	for id := range fail {
		refused[id] = true
	}
	b.m.client = mailclient.NewCheckingMailClient(
		partialMoveClient{cachingMock: cachingMock{b.mock}, refused: refused}, "Home", nil)
	return b
}

func listHasID(m *tuiModel, id email.ID) bool {
	for _, e := range m.emails {
		if e.ID == id {
			return true
		}
	}
	return false
}

// A bulk move the server partly refuses moved the accepted messages: the
// outcome must count exactly those (mailclient.AcceptedIDs), and record undo
// for exactly those, while still reporting the refusal. Counting none of
// them loses the moved messages from the saved set and from undo.
func TestBulkMovePartialAcceptance(t *testing.T) {
	b := partialMoveFixture(t, map[email.ID]error{"m2": errPartialRefused})
	ids := []email.ID{"m1", "m2", "m3"}
	plan := b.m.planAction(ids, "INBOX")
	o := b.m.dispatchBulkMove(plan, ids, func(mailclient.MailClient) (label.Folder, error) {
		return label.FromServer("Archive"), nil
	})
	if o.err == nil {
		t.Fatal("a partly refused move reported no error")
	}
	if !sameIDs(o.done, []email.ID{"m1", "m3"}) {
		t.Errorf("done = %v, want the accepted [m1 m3]", o.done)
	}
	if len(o.undo) != 1 || !sameIDs(o.undo[0].ids, []email.ID{"m1", "m3"}) {
		t.Errorf("undo = %+v, want one batch holding the accepted [m1 m3]", o.undo)
	}
}

// Moving the tagged set to a folder chosen in the tree: when the server
// partly refuses, the accepted messages did move, so their undo must still
// be recorded (and they dropped from a saved set). Discarding the whole
// outcome whenever the error is non-nil loses the accepted subset.
func TestBulkMoveToFolderPartialAcceptance(t *testing.T) {
	b := partialMoveFixture(t, map[email.ID]error{"m2": errPartialRefused})
	b.m.taggedIDs = map[email.ID]bool{"m1": true, "m2": true}
	_, cmd := b.m.executeBulkMoveToFolder(label.FromServer("Projects"))
	settle(b.m, cmd)
	if len(b.m.undoStack) != 1 {
		t.Fatalf("undo stack holds %d entries after a partly accepted move, want the accepted m1 recorded", len(b.m.undoStack))
	}
	batch := b.m.undoStack[0].batches
	if len(batch) != 1 || !sameIDs(batch[0].ids, []email.ID{"m1"}) {
		t.Errorf("undo batches = %+v, want one batch holding only the accepted [m1]", batch)
	}
	if batch[0].from.String() != "Projects" || batch[0].to.String() != "INBOX" {
		t.Errorf("undo batch moves %s -> %s, want Projects -> INBOX", batch[0].from, batch[0].to)
	}
}

// The ;a move prompt within one account: a partly refused server move
// moved the accepted messages, so they must be returned as moved (and
// undoable) alongside the error, exactly as the cross-account arm (which
// returns what left the source) and the rule-apply move already do.
func TestAccountMovePartialAcceptance(t *testing.T) {
	b := partialMoveFixture(t, map[email.ID]error{"m2": errPartialRefused})
	ids := []email.ID{"m1", "m2"}
	plan := b.m.planAction(ids, "INBOX")
	moved, _, err := b.m.dispatchAccountMove(plan, ids, moveTarget{folder: "Projects"})
	if err == nil {
		t.Fatal("a partly refused move reported no error")
	}
	if len(moved) != 1 || !sameIDs(moved[0].ids, []email.ID{"m1"}) {
		t.Fatalf("moved batches = %+v, want one batch holding the accepted [m1]", moved)
	}
	if moved[0].blocked != "" {
		t.Errorf("within-account batch blocked (%q); its accepted move is undoable", moved[0].blocked)
	}
	if moved[0].from.String() != "Projects" || moved[0].to.String() != "INBOX" {
		t.Errorf("batch moves %s -> %s, want Projects -> INBOX", moved[0].from, moved[0].to)
	}
}

// A tagged spam report the server partly refuses filed the accepted
// messages into Spam: the outcome must count exactly those and record undo
// for exactly those (from the spam folder back), as a successful report
// does, while still reporting the refusal.
func TestBulkSpamPartialAcceptance(t *testing.T) {
	b := partialMoveFixture(t, map[email.ID]error{"m2": errPartialRefused})
	ids := []email.ID{"m1", "m2", "m3"}
	plan := b.m.planAction(ids, "INBOX")
	o := b.m.dispatchBulkSpam(plan, ids)
	if o.err == nil {
		t.Fatal("a partly refused spam report reported no error")
	}
	if !sameIDs(o.done, []email.ID{"m1", "m3"}) {
		t.Errorf("done = %v, want the accepted [m1 m3]", o.done)
	}
	if len(o.undo) != 1 || !sameIDs(o.undo[0].ids, []email.ID{"m1", "m3"}) {
		t.Errorf("undo = %+v, want one batch holding the accepted [m1 m3]", o.undo)
	}
}

// Undoing a delete whose move back is partly refused: the messages the
// server accepted are back in the folder, so their dropped spam overrides
// (and training) must be restored for exactly those. Returning on the
// error before restoring loses the override of every accepted message;
// restoring for all of them would record an override on a message that
// never came back.
func TestUndoPartialRestore(t *testing.T) {
	b := partialMoveFixture(t, map[email.ID]error{"m2": errPartialRefused})
	// As after a delete: both cached records are gone.
	for _, id := range []email.ID{"m1", "m2"} {
		if err := msg.Delete(b.acct, id); err != nil {
			t.Fatal(err)
		}
	}
	batch := newUndoBatch(b.m.client, label.FromServer("Trash"), label.FromServer("INBOX"), []email.ID{"m1", "m2"})
	batch.overrides = map[email.ID]msg.Override{
		"m1": msg.OverrideHam,
		"m2": msg.OverrideHam,
	}
	err := b.m.reverseBatch(batch)
	if err == nil {
		t.Fatal("a partly refused undo reported no error")
	}
	info, gerr := msg.GetInfo(b.acct, "m1")
	if gerr != nil || info.Override != msg.OverrideHam {
		t.Errorf("accepted m1 after partial undo: info %+v, %v; want its ham override restored", info, gerr)
	}
	if info, gerr := msg.GetInfo(b.acct, "m2"); gerr == nil && info.Override == msg.OverrideHam {
		t.Errorf("refused m2 gained a restored ham override though it never came back")
	}
}

// A bulk archive ghosts its messages pending and drops them from the rows at
// the key. Once the done message lands the operation is over, so the pending
// marks must be gone: an undo that brings the messages back reloads the
// folder from the server, and the reload must not filter the restored
// messages out as still in flight.
func TestBulkArchiveClearsPending(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.taggedIDs = map[email.ID]bool{"m1": true, "m2": true}
	b.keys(";", "E")
	// The server after the undo: everything is back in INBOX.
	b.mock.DownloadedIDs["INBOX"] = []email.ID{"m1", "m2", "m3"}
	b.keys("z")
	if len(b.m.pendingEmails) != 0 {
		t.Errorf("pending marks survived the completed bulk archive: %v", b.m.pendingEmails)
	}
	for _, id := range []email.ID{"m1", "m2", "m3"} {
		if !listHasID(b.m, id) {
			t.Errorf("after bulk archive + undo + reload, %s is missing from the list the server holds it in", id)
		}
	}
}

// A single-message archive ghosts the row pending while the move is in
// flight. When the server refuses and the error lands, the operation is
// over: the pending mark must be cleared so a reload lists the message
// the server still holds in this folder, instead of filtering it out as
// though its move were still in flight.
func TestFailedSingleArchiveClearsPending(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.mock.FailOn = map[string]error{"MoveEmail": errors.New("server refused the move")}
	b.keys("E") // archive m1, the selected message; the server refuses
	if !b.m.showError {
		t.Fatal("precondition: the refused archive showed no error")
	}
	settle(b.m, b.m.loadEmailsCmd("INBOX"))
	if len(b.m.pendingEmails) != 0 {
		t.Errorf("pending marks survived the failed archive: %v", b.m.pendingEmails)
	}
	if !listHasID(b.m, email.ID("m1")) {
		t.Errorf("after a refused archive and a reload, m1 is missing from the list though the server still holds it in INBOX")
	}
}

// Snooze moves a message into the Snoozed folder and records no undo for
// the move itself. Per the undo rules ("one that moves messages unrecorded
// calls forgetUndo"), the snooze must forget any older undo entry holding
// that message, or z would later try to move it back from the folder the
// older action filed it in -- a folder the server no longer holds it in.
func TestSnoozeForgetsUndo(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.keys("E") // archive m1: one undo entry holds it, from Archive
	if len(b.m.undoStack) != 1 {
		t.Fatalf("precondition: %d undo entries, want the archive recorded", len(b.m.undoStack))
	}
	// The snooze the prompt ran completes: m1 is now in Snoozed.
	b.m.Update(snoozeDoneMsg{id: "m1", until: time.Now().Add(time.Hour)})
	// The archive entry (Archive -> INBOX) is stale once the snooze has
	// filed m1 in Snoozed: z must not act on it. (Recording the snooze
	// itself as the replacing entry would also satisfy this, since
	// recordUndo forgets the older holders.)
	if undoEntryHolds(b.m, "Archive", "INBOX", "m1") {
		t.Error("snoozed m1 is still held by the stale archive undo entry (Archive -> INBOX); the snooze must forget it")
	}
}

// undoEntryHolds reports whether some entry moves id from -> to.
func undoEntryHolds(m *tuiModel, from, to string, id email.ID) bool {
	for _, e := range m.undoStack {
		for _, bt := range e.batches {
			if bt.from.String() == from && bt.to.String() == to && slices.Contains(bt.ids, id) {
				return true
			}
		}
	}
	return false
}

// A spam mark trains and *moves* the message before the TUI resolves where
// undo should move it back from. If that resolution fails, the move has
// still happened on the server, so something must stand on the undo stack
// for the message -- a blocked (final) entry, as a bulk spam report records
// for an unknown spam folder -- instead of silently discarding the undo
// and letting z reach past it to an older action.
func TestSpamUnknownFolderBlocksUndo(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.bk.Folders = stubFolders{
		ArchiveFn: fixedFolder("Archive"),
		TrashFn:   fixedFolder("Trash"),
		SpamFn: func(mailclient.MailClient) (string, error) {
			return "", errors.New("cannot name the spam folder")
		},
	}
	b.keys("S", "y")
	if b.mock.ReportSpamCalls == 0 {
		t.Fatal("precondition: the mark never reached the server (ReportSpam uncalled)")
	}
	if len(b.m.undoStack) != 1 {
		t.Fatalf("the server accepted the spam move, but %d undo entries stand for it, want one", len(b.m.undoStack))
	}
}

// Block-sender on a unified-inbox row from another account: the block must
// act on the account that holds the message -- its config gains the rule
// and its client files the message -- never on the active account, whose
// server does not hold that message under the view's name. Acting through
// the active client moves (or fails to move) an ID on the wrong server and
// records the local indexes and rules against the wrong account.
func TestBlockSenderUsesMessageAccount(t *testing.T) {
	m, personal, work := unifiedFixture()
	work.Labels = []string{"Inbox", "Trash"}
	work.Cfg.ConfigDir = t.TempDir()
	file := &cfg_g.FileConfig{Accounts: &[]cfg_acc.AccountConfig{{Name: "Work", Type: "jmap"}}}
	if err := cfg_g.SaveConfigFile(filepath.Join(work.Cfg.ConfigDir, "config.json"), file); err != nil {
		t.Fatal(err)
	}
	m.expandedThreads = make(map[threadKey]bool)
	m.detachedIDs = make(map[email.ID]bool)
	for i := range m.rawEmails {
		if m.rawEmails[i].ID == "w1" {
			m.rawEmails[i].FromRaw = "Boss <boss@example.com>"
			m.rawEmails[i].FromEmail = "boss@example.com"
		}
	}
	m.rebuildVisibleEmails()
	m.eIdx, m.selectedID = 0, "w1"
	for i := range m.emails {
		if m.emails[i].ID == "w1" {
			m.eIdx = i
		}
	}
	if target, ok := m.listTarget(); !ok || target != "w1" {
		t.Fatal("precondition: w1 is not the list target")
	}
	if _, cmd := m.promptBlockSender(); cmd != nil {
		t.Fatal("opening the block modal unexpectedly ran a command")
	}
	if m.blockMessageID != "w1" {
		t.Fatalf("precondition: block target is %q, want w1", m.blockMessageID)
	}
	_, cmd := m.executeBlock(blockDestTrash)
	if cmd == nil {
		t.Fatal("executeBlock ran no command")
	}
	msg := cmd().(blockDoneMsg)
	if msg.err != nil {
		t.Fatalf("block command failed: %v", msg.err)
	}
	if len(work.MovedEmails) != 1 || !sameIDs(work.MovedEmails[0].MessageIDs, []email.ID{"w1"}) {
		t.Errorf("Work (the message's account) moves = %+v, want w1 filed by Work's client", work.MovedEmails)
	}
	if len(personal.MovedEmails) != 0 {
		t.Errorf("active Personal client moved %+v, want nothing: it does not hold w1", personal.MovedEmails)
	}
}

// Unspam on a unified-inbox row from another account must act on that
// account: its cache holds the message, its client trains and moves it to
// its inbox. Going through the active account's client looks the ID up in
// the wrong cache, fails, and still ghosts the row pending -- the message
// the server holds in the other account's spam folder vanishes from the
// list while nothing moved.
func TestUnspamUsesMessageAccount(t *testing.T) {
	bogofiltertest.InstallLearning(t)
	dir := t.TempDir()
	personalAcc := cfg_acc.AccountConfig{Name: "Personal", Type: "gmail"}
	workAcc := cfg_acc.AccountConfig{Name: "Work", Type: "jmap"}
	root := &cfg_g.Config{
		Paths:    cfg_g.Paths{ConfigDir: dir, CacheRoot: dir},
		Accounts: []cfg_acc.AccountConfig{personalAcc, workAcc},
	}
	workCache := root.AccountCacheFor(workAcc)
	raw := []byte("Message-ID: <w1@work.example>\r\nDate: Mon, 01 Dec 2025 09:00:00 +0000\r\nFrom: Boss <boss@example.com>\r\nSubject: Job\r\n\r\nBody.\r\n")
	if err := msg.Store(workCache, "w1", raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(workCache, "Inbox", []email.ID{"w1"}); err != nil {
		t.Fatal(err)
	}

	personalCfg := *root
	personalCfg.SelectedAccount = "Personal"
	personalCfg.AccountCache = root.AccountCacheFor(personalAcc)
	workCfg := *root
	workCfg.SelectedAccount = "Work"
	workCfg.AccountCache = workCache

	personal := &mailclient.MockMailClient{Cfg: &personalCfg, InboxFolderVal: "INBOX"}
	work := &mailclient.MockMailClient{Cfg: &workCfg, InboxFolderVal: "Inbox", RawMessages: map[email.ID][]byte{"w1": raw}}

	m := &tuiModel{
		client:          personal,
		currentF:        UnifiedInboxFolder,
		isRead:          map[email.ID]bool{},
		pendingEmails:   map[email.ID]pendingOpType{},
		expandedThreads: make(map[threadKey]bool),
		cfg:             root,
		bk: &Backend{
			Clients: stubClients{ForAccountFn: func(_ *cfg_g.Config, acc cfg_acc.AccountConfig) (mailclient.MailClient, error) {
				if acc.Name == "Work" {
					return work, nil
				}
				if acc.Name == "Personal" {
					return personal, nil
				}
				return nil, errors.New("no credentials")
			}},
		},
		rawEmails: []email.Email{{ID: "w1", Account: "Work", Subject: "Job", FromRaw: "Boss <boss@example.com>"}},
	}
	m.rebuildVisibleEmails()
	m.eIdx, m.selectedID = 0, "w1"

	// Run the unspam command synchronously: it sleeps out a second, which
	// settle's short timeout would abandon mid-flight.
	_, cmd := m.unspamEmailByID("w1")
	if cmd == nil {
		t.Fatal("unspam ran no command")
	}
	m.Update(cmd())
	if m.showError {
		t.Fatalf("unspam of Work's w1 failed through the active account: %v", m.err)
	}
	if !sameIDs(work.MovedToInbox, []email.ID{"w1"}) {
		t.Errorf("Work moved-to-inbox = %v, want [w1] through Work's client", work.MovedToInbox)
	}
	if len(personal.MovedToInbox) != 0 {
		t.Errorf("active Personal client unspammed %+v, want nothing: it does not hold w1", personal.MovedToInbox)
	}
	ids, err := folderindex.IDs(workCache, "INBOX")
	if err != nil || !sameIDs(ids, []email.ID{"w1"}) {
		t.Errorf("Work INBOX index = %v, %v; want w1 filed there", ids, err)
	}
}
