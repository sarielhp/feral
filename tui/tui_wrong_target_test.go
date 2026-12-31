package tui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sarielhp/feral/bogofiltertest"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/train"

	tea "github.com/charmbracelet/bubbletea"
)

// reloadWithout delivers the folder's reload with one message gone from it, as
// when another program archived it.
func reloadWithout(m *tuiModel, gone email.ID) {
	var rows []email.Email
	for _, e := range m.rawEmails {
		if e.ID != gone {
			rows = append(rows, e)
		}
	}
	m.handleEmailsLoaded(emailsLoadedMsg{client: m.client, folder: m.currentF, emails: rows})
}

// A reload that no longer lists the open message moved the list cursor to
// another row while the reader went on showing the old text, so "d" deleted a
// message the user never saw.
func TestReaderKeysMeanTheMessageShown(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.keys("enter")
	if b.m.mode != modeDetail || !strings.Contains(b.m.detail, "Body.") {
		t.Fatalf("the reader is not open: mode %d, %q", b.m.mode, b.m.detail)
	}
	reloadWithout(b.m, "m1")
	if got := b.m.currentEmailID(); got != "m1" {
		t.Errorf("the reader shows m1 but its keys act on %q", got)
	}
	for _, k := range []string{"d", "y", "E", "S", "y"} {
		if b.m.mode == modeDetail {
			b.keys(k)
		}
	}
	if len(b.mock.MovedEmails) != 0 {
		t.Errorf("moved %+v; nothing on screen was in the folder", b.mock.MovedEmails)
	}
	if b.m.mode != modeDetail || !strings.Contains(b.m.saveStatus, "no longer in") {
		t.Errorf("mode %d, status %q; want the reader open and told why", b.m.mode, b.m.saveStatus)
	}
	if p := b.m.stateProblems(); len(p) != 0 {
		t.Errorf("state: %v", p)
	}
	b.keys("right")
	if got := b.m.currentEmailID(); got != "m2" {
		t.Errorf("next went to %q, want m2, the message after the one that left", got)
	}
}

// Messages tagged in one folder stayed tagged in the next, whose name a bulk
// action then gave the server as their source.
func TestTagsEndWithTheirFolder(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.taggedIDs = map[email.ID]bool{"m1": true}
	b.m.reopenFolder("INBOX")
	if len(b.m.taggedIDs) != 1 {
		t.Error("reopening the same folder dropped its tags")
	}
	b.m.reopenFolder("Projects")
	if len(b.m.taggedIDs) != 0 {
		t.Errorf("tags %v followed into Projects", b.m.taggedIDs)
	}
	b.m.taggedIDs = map[email.ID]bool{"m1": true}
	b.m.resetStateForAccountSwitch()
	if len(b.m.taggedIDs) != 0 {
		t.Errorf("tags %v followed into another account", b.m.taggedIDs)
	}
}

// Choosing another From in compose switched the client of the folder on
// screen, so after the message the list showed one account and its keys acted
// on the other.
func TestComposeAccountLeavesTheFoldersClient(t *testing.T) {
	m, _, _ := setupTestComposeModel(t, false)
	before := m.client
	m.compose = &composeState{AccountName: "Personal", To: "x@example.com", Subject: "s", Body: "b"}
	m.switchComposeAccountTo(1)
	if m.compose.AccountName != "Work" {
		t.Fatalf("sender = %q, want Work", m.compose.AccountName)
	}
	if m.client != before {
		t.Error("the folder on screen lost its client to the compose session")
	}
}

// A sender account that cannot be opened is refused: the From used to change
// anyway, and the message went out through the old account.
func TestComposeRefusesAnAccountItCannotOpen(t *testing.T) {
	m, _, _ := setupTestComposeModel(t, false)
	m.bk.Clients = stubClients{ForAccountFn: func(*cfg_g.Config, cfg_acc.AccountConfig) (mailclient.MailClient, error) {
		return nil, errors.New("no credentials")
	}}
	m.compose = &composeState{AccountName: "Personal", From: "user@personal.com", To: "x@example.com", Subject: "s", Body: "b"}
	m.switchComposeAccountTo(1)
	if m.compose.AccountName != "Personal" || m.compose.From != "user@personal.com" || !m.showError {
		t.Errorf("sender %q <%s>, error shown %v; want Personal kept and the failure shown", m.compose.AccountName, m.compose.From, m.showError)
	}
}

// A block whose record cannot be saved is not a block: the message was moved
// and "Blocked" reported, and the sender's next message arrived as before.
func TestBlockThatIsNotSavedIsNotReported(t *testing.T) {
	b := undoFixture(t, "jmap")
	if err := os.MkdirAll(filepath.Join(b.m.cfg.ConfigDir, "config.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	b.keys("B", "t")
	if !b.m.showError || strings.Contains(b.m.saveStatus, "Block") {
		t.Errorf("error shown %v, status %q; want the failure alone", b.m.showError, b.m.saveStatus)
	}
	if len(b.mock.MovedEmails) != 0 {
		t.Errorf("moved %+v for a block that was not saved", b.mock.MovedEmails)
	}
	if !listHasID(b.m, "m1") {
		t.Error("the message left the list")
	}
}

// A click stands for Enter; with a prompt open Enter submits the prompt, so a
// click on a row ran a half-typed shell command.
func TestClickDoesNotSubmitAPrompt(t *testing.T) {
	b := undoFixture(t, "jmap")
	ran := 0
	previous := runProgram
	t.Cleanup(func() { runProgram = previous })
	runProgram = func(_ *exec.Cmd, fn tea.ExecCallback) tea.Cmd {
		ran++
		return func() tea.Msg { return fn(nil) }
	}
	b.keys("|", "r", "m")
	if b.m.keyScreen() != scrPipePrompt {
		t.Fatalf("screen %q, want the pipe prompt", b.m.keyScreen())
	}
	clickOn(t, b.m, "idx:"+strconv.Itoa(b.m.eIdx))
	if b.m.keyScreen() != scrPipePrompt || ran != 0 {
		t.Errorf("screen %q after the click, %d programs run", b.m.keyScreen(), ran)
	}
}

// The sender names the attachment, so saving one must not replace a file the
// user has under that name.
func TestSavingAnAttachmentKeepsTheExistingFile(t *testing.T) {
	b := undoFixture(t, "jmap")
	dir := t.TempDir()
	b.m.cfg.AttachmentSaveDir = dir
	mine := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(mine, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	att := email.Attachment{Filename: "notes.txt", Data: []byte("theirs")}
	b.m.handleAttachmentSave(att)
	b.m.icsFilename, b.m.icsData = att.Filename, att.Data
	b.m.saveICSAttachment()
	if got, _ := os.ReadFile(mine); string(got) != "mine" {
		t.Errorf("the user's file now holds %q", got)
	}
	if files, _ := os.ReadDir(dir); len(files) != 3 {
		t.Errorf("%d files, want the user's and two saved copies", len(files))
	}
}

// Marking tagged messages as spam teaches the filter each of them, as S does
// for one, and undo takes all of it back.
func TestBulkSpamTrainsAndUndoUntrains(t *testing.T) {
	b := undoFixture(t, "jmap")
	filter := bogofiltertest.InstallLearning(t)
	ledger := train.MessageIDPath(b.m.cfg.ConfigDir)
	b.m.taggedIDs = map[email.ID]bool{"m1": true, "m2": true}
	_, cmd := b.m.bulkSpamTagged()
	settle(b.m, cmd)
	trained := train.OpenOrEmpty(ledger)
	if filter.Count(t, "-s") != 2 || !trained.Has("m1") || !trained.Has("m2") {
		t.Fatalf("registered %d, recorded m1 %v m2 %v; want both taught", filter.Count(t, "-s"), trained.Has("m1"), trained.Has("m2"))
	}
	if info, err := msg.GetInfo(b.acct, "m1"); err != nil || info.Override != msg.OverrideSpam {
		t.Errorf("the decision about m1 is lost once it is in Spam: %+v, %v", info, err)
	}
	b.keys("z")
	trained = train.OpenOrEmpty(ledger)
	if filter.Count(t, "-S") != 2 || trained.Has("m1") || trained.Has("m2") {
		t.Errorf("undo unregistered %d, still recorded m1 %v m2 %v", filter.Count(t, "-S"), trained.Has("m1"), trained.Has("m2"))
	}
	if info, err := msg.GetInfo(b.acct, "m1"); err == nil && info.Override == msg.OverrideSpam {
		t.Error("m1 is back in the inbox still marked as spam")
	}
}

// A message the server refused to file stays as it was: neither taught to the
// filter, where a second try would teach it twice, nor marked.
func TestBulkSpamUnlearnsWhatWasRefused(t *testing.T) {
	b := partialMoveFixture(t, map[email.ID]error{"m2": errPartialRefused})
	filter := bogofiltertest.InstallLearning(t)
	ids := []email.ID{"m1", "m2"}
	o := b.m.dispatchBulkSpam(b.m.planAction(ids, "INBOX"), ids)
	if o.err == nil || !sameIDs(o.done, []email.ID{"m1"}) {
		t.Fatalf("done %v, err %v; want m1 alone and the refusal", o.done, o.err)
	}
	if filter.Count(t, "-s") != 2 || filter.Count(t, "-S") != 1 {
		t.Errorf("err %v; taught %d, taken back %d; want 2 and 1", o.err, filter.Count(t, "-s"), filter.Count(t, "-S"))
	}
	if train.OpenOrEmpty(train.MessageIDPath(b.m.cfg.ConfigDir)).Has("m2") {
		t.Error("the refused m2 is recorded as trained")
	}
	if info, err := msg.GetInfo(b.acct, "m2"); err != nil || info.Override != msg.OverrideNone {
		t.Errorf("m2: %+v, %v; want no override", info, err)
	}
}
