package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// refusingCmdModel builds a model whose active client refuses server
// changes through its decorator (its config flags are clear), with a plan
// that resolves to that client. The entry gates (beginEmailAction and
// friends) are not involved: these tests call the inner commands directly,
// as a command already dispatched when the client turned out to refuse.
func refusingCmdModel(t *testing.T) (*tuiModel, email.ID, actionPlan) {
	t.Helper()
	cfg := &cfg_g.Config{
		SelectedAccount: "work",
		Accounts:        []cfg_acc.AccountConfig{{Name: "work", Type: "imap"}},
		Paths:           cfg_g.Paths{CacheRoot: t.TempDir()},
		AccountCache:    cachedir.At(t.TempDir()),
	}
	backend := &mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"}
	client := mailclient.NewReadOnlyMailClient(backend, "work")
	if !mailclient.Refuses(client) {
		t.Fatal("precondition: the wrapped client does not refuse changes")
	}
	bk := &Backend{Folders: stubFolders{
		ArchiveFn: func(mailclient.MailClient) (string, error) { return "Archive", nil },
		TrashFn:   func(mailclient.MailClient) (string, error) { return "Trash", nil },
		SpamFn:    func(mailclient.MailClient) (string, error) { return "Spam", nil },
	}}
	m := newTuiModel(client, "INBOX", bk)
	const id = email.ID("r1")
	m.cfg = cfg
	m.emails = []email.Email{{ID: id, Subject: "Memo"}}
	m.rawEmails = m.emails
	plan := actionPlan{active: client, folder: "INBOX"}
	return m, id, plan
}

// A done message tells the TUI the action happened -- the row goes, an undo
// batch is recorded, cache handling follows. When the resolved client
// refuses, the inner commands must therefore report the refusal as an
// error, with the same would-have-happened text the entry gate shows as a
// notice, not as a success.
func assertRefusingCmdYieldsErr(t *testing.T, msg interface{}) {
	t.Helper()
	em, ok := msg.(errMsg)
	if !ok {
		t.Fatalf("a refusing client yielded %T, want errMsg (not a done message)", msg)
	}
	if !errors.Is(em.err, mailclient.ErrReadOnlyOperationBlocked) ||
		!strings.HasPrefix(em.err.Error(), "Simulated: would ") ||
		!strings.HasSuffix(em.err.Error(), " — nothing changed") {
		t.Fatalf("the refusal error is %v, want the read-only would-have-happened text", em.err)
	}
}

func TestCmdArchiveRefusingClientYieldsErr(t *testing.T) {
	m, id, plan := refusingCmdModel(t)
	assertRefusingCmdYieldsErr(t, m.cmdArchive(id, plan)())
}

func TestCmdSpamRefusingClientYieldsErr(t *testing.T) {
	m, id, plan := refusingCmdModel(t)
	assertRefusingCmdYieldsErr(t, m.cmdSpam(id, plan)())
}

func TestCmdDeleteRefusingClientYieldsErr(t *testing.T) {
	m, id, plan := refusingCmdModel(t)
	assertRefusingCmdYieldsErr(t, m.cmdDelete(id, plan)())
}

// A message the cache does not hold is not marked, so the command must say
// so rather than report it done: a done message drops the row as if it had
// been moved to Spam.
func TestCmdSpamCacheMissYieldsErr(t *testing.T) {
	m, id, _ := refusingCmdModel(t)
	backend := &mailclient.MockMailClient{Cfg: m.cfg, InboxFolderVal: "INBOX"}
	m.client = backend
	plan := actionPlan{active: backend, folder: "INBOX"}
	em, ok := m.cmdSpam(id, plan)().(errMsg)
	if !ok || em.id != id || !strings.Contains(em.err.Error(), "not in the local cache") {
		t.Fatalf("a cache miss yielded %#v, want an errMsg naming the miss", em)
	}
	if backend.ReportSpamCalls != 0 {
		t.Fatalf("a message not in the cache reached the server: %d report(s)", backend.ReportSpamCalls)
	}
}
