package tui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

func TestReviewDec29LostDraft(t *testing.T) {
	m, mock := composeWithTrash(t)
	m.cfg.ReadOnly = true
	if err := os.WriteFile(filepath.Join(m.cfg.AccountCache.Path(), "drafts"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	drain(t, m, press(m, "q"))
	if m.compose == nil && len(mock.UploadedEmails) == 0 {
		t.Fatalf("session closed with no upload, status %q", m.saveStatus)
	}
}

func TestReviewDec29UnifiedArchive(t *testing.T) {
	m, p, w := unifiedFixture()
	m.rawEmails = []email.Email{{ID: "same", Account: "Personal", Subject: "A"}, {ID: "same", Account: "Work", Subject: "B"}}
	m.emails = append([]email.Email(nil), m.rawEmails...)
	m.mode, m.eIdx, m.selectedID = modeIndex, 1, "same"
	_, cmd := m.archiveCurrentEmail()
	if cmd == nil {
		t.Fatal("archive was not dispatched")
	}
	cmd()
	if len(p.MovedEmails) != 0 || len(w.MovedEmails) != 1 || len(m.rawEmails) != 1 {
		t.Fatalf("selected Work, moved Personal=%d Work=%d remaining rows=%d", len(p.MovedEmails), len(w.MovedEmails), len(m.rawEmails))
	}
}

func TestReviewDec29UnifiedSave(t *testing.T) {
	m, p, w := unifiedFixture()
	w.RawMessages = map[email.ID][]byte{"w1": []byte("Subject: Work\r\n\r\nwork")}
	p.RawMessages = map[email.ID][]byte{"w1": []byte("Subject: Other\r\n\r\nother")}
	_, cmd := m.startSaveMessageToDisk("w1")
	got := cmd().(messageReadyToSaveMsg).raw
	if !strings.Contains(string(got), "work") {
		t.Fatalf("wrong body %q", got)
	}
}

func TestReviewDec29AttachmentOwner(t *testing.T) {
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir()), DryRun: true, ReadOnly: true}
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg}, "INBOX", nil)
	m.width, m.height, m.mode = 90, 30, modeIndex
	raw := func(id email.ID) []byte {
		return []byte("Subject: test\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nbody\r\n--x\r\nContent-Type: text/plain; name=same.txt\r\nContent-Disposition: attachment; filename=same.txt\r\n\r\nfile-" + string(id) + "\r\n--x--\r\n")
	}
	for _, id := range []email.ID{"a", "b"} {
		if err := msg.Store(cfg.AccountCache, id, raw(id), time.Now()); err != nil {
			t.Fatal(err)
		}
		m.emails = append(m.emails, email.Email{ID: id, Subject: string(id)})
	}
	m.rawEmails = append([]email.Email(nil), m.emails...)
	m.eIdx, m.selectedID = 0, "a"
	press(m, "v")
	if !m.attachmentListOpen || len(m.attachments) != 1 {
		t.Fatal("missing first attachment")
	}
	press(m, "esc")
	press(m, "j")
	if m.currentEmailID() != "b" {
		t.Fatalf("selection %q", m.currentEmailID())
	}
	press(m, "v")
	if !m.attachmentListOpen || len(m.attachments) != 1 {
		t.Fatal("missing second attachment")
	}
	if got := string(m.attachments[0].Data); !strings.Contains(got, "file-b") {
		t.Errorf("selected b, displayed %q", got)
	}
	press(m, "d")
	press(m, "esc")
	after, err := msg.Read(cfg.AccountCache, "b")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw("b"), after) {
		t.Errorf("dry run modified b, contains file-b=%t", bytes.Contains(after, []byte("file-b")))
	}
}

func TestReviewDec29LockedDestination(t *testing.T) {
	m, calls, _ := accountMoveFixture(t)
	m.cfg.Accounts[1].ReadOnlyFolders = []string{"receipts"}
	press(m, ";")
	press(m, "a")
	m.moveQuery = "Home:rece"
	if cmd := press(m, "enter"); cmd != nil {
		cmd()
	}
	if len(*calls) > 0 {
		t.Fatalf("locked folder received calls: %+v", *calls)
	}
}

func TestReviewDec29FutureSet(t *testing.T) {
	m, _ := taggedSetFixture(t)
	dir := filepath.Join(m.client.Config().AccountCache.Path(), "virtual")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "quarterly.json")
	future := `{"format":999,"name":"quarterly","message_ids":["keep"]}`
	if err := os.WriteFile(p, []byte(future), 0600); err != nil {
		t.Fatal(err)
	}
	press(m, ";")
	press(m, "v")
	typeName(m, "quarterly")
	got, err := os.ReadFile(p)
	if err != nil || string(got) != future {
		t.Fatalf("future set now %s, read err=%v, UI err=%v", got, err, m.err)
	}
}

func TestReviewDec29FailedRemoteSave(t *testing.T) {
	m, mock := composeWithTrash(t)
	mock.FailOn = map[string]error{"UploadRawEmail": os.ErrPermission}
	if err := os.WriteFile(filepath.Join(m.cfg.AccountCache.Path(), "drafts"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	original := m.compose
	drain(t, m, press(m, "q"))
	if m.compose != original || m.done || m.exitPending || !m.showError {
		t.Fatalf("editable copy lost or still pending: %q, %v", m.saveStatus, m.err)
	}
}

func sameIDModel() (*tuiModel, *mailclient.MockMailClient, *mailclient.MockMailClient) {
	m, p, w := unifiedFixture()
	m.rawEmails = []email.Email{{ID: "same", Account: "Personal"}, {ID: "same", Account: "Work"}}
	m.emails = append([]email.Email(nil), m.rawEmails...)
	m.mode, m.eIdx, m.selectedID = modeIndex, 1, "same"
	return m, p, w
}

func TestReviewDec29TaggedUndo(t *testing.T) {
	m, p, w := sameIDModel()
	m.toggleTag("same")
	_, cmd := m.bulkArchiveTagged()
	if cmd == nil {
		t.Fatal("no command")
	}
	m.client = w
	result := cmd().(bulkArchiveDoneMsg)
	m.handleBulkDone(result)
	if len(p.MovedEmails) != 0 || len(w.MovedEmails) != 1 || len(m.rawEmails) != 1 || m.rawEmails[0].Account != "Personal" {
		t.Fatalf("personal moves %d, work moves %d, rows %+v", len(p.MovedEmails), len(w.MovedEmails), m.rawEmails)
	}
	m.client = p
	m.eIdx = 0
	m.toggleTag("same")
	_, cmd = m.bulkArchiveTagged()
	if cmd == nil {
		t.Fatal("no second command")
	}
	m.handleBulkDone(cmd())
	if len(m.undoStack) != 2 || len(p.MovedEmails) != 1 {
		t.Fatalf("undo entries=%d personal moves=%d", len(m.undoStack), len(p.MovedEmails))
	}
}

func TestReviewDec29LateSaveResult(t *testing.T) {
	m, p, w := sameIDModel()
	p.RawMessages = map[email.ID][]byte{"same": []byte("Subject: Personal\r\n\r\nA")}
	w.RawMessages = map[email.ID][]byte{"same": []byte("Subject: Work\r\n\r\nB")}
	_, cmd := m.startSaveMessageToDisk("same")
	m.eIdx = 0
	m.startSaveMessageToDisk("same")
	got := cmd().(messageReadyToSaveMsg)
	m.handleMessageReadyToSave(got)
	if !strings.Contains(string(got.raw), "Work") || m.fileBrowserOpen {
		t.Fatalf("late save %q opened=%t", got.raw, m.fileBrowserOpen)
	}
}

func TestReviewDec29SameNameParts(t *testing.T) {
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir())}
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg}, "INBOX", nil)
	part := "\r\n--x\r\nContent-Type: text/plain; name=same.txt\r\nContent-Disposition: attachment; filename=same.txt\r\n\r\n"
	raw := []byte("Subject: msg\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nbody" + part + "first" + part + "second\r\n--x--\r\n")
	if err := msg.Store(cfg.AccountCache, "test", raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	m.width, m.height, m.mode = 90, 30, modeIndex
	m.emails = []email.Email{{ID: "test"}}
	m.rawEmails = append([]email.Email(nil), m.emails...)
	m.eIdx, m.selectedID = 0, "test"
	for _, k := range []string{"v", "d", "esc"} {
		press(m, k)
	}
	m.attachments = nil
	press(m, "v")
	if len(m.attachments) != 1 || string(m.attachments[0].Data) != "second" {
		t.Fatalf("wrong parts %+v err=%v", m.attachments, m.err)
	}
	data, err := msg.Read(cfg.AccountCache, "test")
	if err != nil || !bytes.Equal(raw, data) {
		t.Fatalf("changed original, err=%v", err)
	}
}
