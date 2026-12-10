package followup

import (
	"context"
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
	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/fileformat"
	"github.com/sarielhp/feral/mailclient"
)

var (
	t0 = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
)

func loadEntries(t *testing.T, root string) []Entry {
	t.Helper()
	f, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return f.Entries
}

func TestLoadRefusesWhatItCannotRead(t *testing.T) {
	if got := loadEntries(t, t.TempDir()); len(got) != 0 {
		t.Fatalf("missing file: %v; want an empty record", got)
	}
	cases := []struct {
		name    string
		content string
		tooNew  bool
	}{
		{"damaged", `{"entries": [`, false},
		{"newer format", `{"format": 2, "entries": []}`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(Path(root), []byte(c.content), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := Load(root)
			if err == nil {
				t.Fatalf("read as %+v; want an error", f)
			}
			var tooNew *fileformat.TooNewError
			if isTooNew := errors.As(err, &tooNew); isTooNew != c.tooNew {
				t.Errorf("err = %v (too new %v); want too new %v", err, isTooNew, c.tooNew)
			}
		})
	}
}

func TestPutRemoveAndSurfaced(t *testing.T) {
	root := t.TempDir()
	e := Entry{Account: "work", ID: "m1", MessageID: "<m1@example.com>", Due: t0.Add(time.Hour), Created: t0}
	if err := Put(root, e); err != nil {
		t.Fatal(err)
	}
	// Re-recording the same message replaces, it does not duplicate.
	e.Due = e.Due.Add(time.Hour)
	if err := Put(root, e); err != nil {
		t.Fatal(err)
	}
	got := loadEntries(t, root)
	if len(got) != 1 || !got[0].Due.Equal(e.Due) {
		t.Fatalf("record = %+v", got)
	}
	raw, _ := os.ReadFile(Path(root))
	if !strings.Contains(string(raw), `"format": 1`) {
		t.Errorf("record carries no format: %s", raw)
	}
	// A removal decided on the earlier Due leaves the new one alone.
	if err := RemoveIfDue(root, "work", "m1", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(loadEntries(t, root)) != 1 {
		t.Fatal("mismatched Due removed the re-recorded entry")
	}
	if err := MarkSurfaced(root, "work", "m1"); err != nil {
		t.Fatal(err)
	}
	if got := loadEntries(t, root); !got[0].Surfaced {
		t.Errorf("not flagged surfaced: %+v", got)
	}
	if err := Remove(root, "work", "m1"); err != nil {
		t.Fatal(err)
	}
	if got := loadEntries(t, root); len(got) != 0 {
		t.Errorf("record = %+v; want empty", got)
	}
}

func TestRelabelIsIdempotent(t *testing.T) {
	root := t.TempDir()
	if err := Relabel(root, "old", "new"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Path(root)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("relabel of no record wrote one: %v", err)
	}
	for _, e := range []Entry{
		{Account: "old", ID: "a", Due: t0},
		{Account: "other", ID: "b", Due: t0},
	} {
		if err := Put(root, e); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := Relabel(root, "old", "new"); err != nil {
			t.Fatal(err)
		}
	}
	got := loadEntries(t, root)
	if got[0].Account != "new" || got[1].Account != "other" {
		t.Errorf("record = %+v", got)
	}
}

func TestSelectByFullAndShortID(t *testing.T) {
	entries := []Entry{{Account: "a", ID: "id-one"}, {Account: "b", ID: "id-two"}}
	shortLower := strings.ToLower(string(email.ComputeShortID("id-two")))
	matched, unknown := Select(entries, []string{"id-one", shortLower, "id-one", "nope"})
	ids := make([]email.ID, 0, len(matched))
	for _, e := range matched {
		ids = append(ids, e.ID)
	}
	if want := []email.ID{"id-one", "id-two"}; !slices.Equal(ids, want) {
		t.Errorf("matched IDs = %v; want %v (a repeat ref selects once)", ids, want)
	}
	if !slices.Equal(unknown, []string{"nope"}) {
		t.Errorf("unknown = %v; want [nope]", unknown)
	}
}

func TestPathIsInDownloadDir(t *testing.T) {
	if got := Path("/d"); got != filepath.Join("/d", "followups.json") {
		t.Errorf("Path = %s", got)
	}
}

type warnings struct{ lines []string }

func (w *warnings) Infof(string, ...any)    {}
func (w *warnings) Successf(string, ...any) {}
func (w *warnings) Errorf(string, ...any)   {}
func (w *warnings) Printf(string, ...any)   {}
func (w *warnings) Progress(int, int, string) {
}
func (w *warnings) Warnf(f string, a ...any) { w.lines = append(w.lines, fmt.Sprintf(f, a...)) }

const me = "me@example.com"

func rawMessage(id, from, subject string, date time.Time, extra string) []byte {
	return []byte(fmt.Sprintf("Message-ID: <%s@example.com>\r\nDate: %s\r\nFrom: %s\r\nTo: other@example.com\r\nSubject: %s\r\n%s\r\nbody\r\n",
		id, date.Format(time.RFC1123Z), from, subject, extra))
}

// threadFixture is an account cache holding the sent message and,
// optionally, a reply to it, with a mock client over the same cache.
type threadFixture struct {
	root     string
	account  cachedir.Account
	client   *mailclient.MockMailClient
	reporter *warnings
	sent     Entry
}

func newThreadFixture(t *testing.T) *threadFixture {
	t.Helper()
	root := t.TempDir()
	account := cachedir.ForAccount(root, "work")
	cfg := &cfg_g.Config{
		Paths:           cfg_g.Paths{CacheRoot: root},
		SelectedAccount: "work",
		AccountCache:    account,
	}
	f := &threadFixture{
		root: root, account: account, reporter: &warnings{},
		client: &mailclient.MockMailClient{Cfg: cfg, Labels: []string{"INBOX", "Sent"}},
		sent: Entry{
			Account: "work", ID: "sent-1", MessageID: "<sent-1@example.com>",
			Subject: "Question", Sent: t0, Due: t0.Add(24 * time.Hour), Created: t0,
		},
	}
	f.store(t, "sent-1", rawMessage("sent-1", "Me <"+me+">", "Question", t0, ""), "Sent")
	return f
}

func (f *threadFixture) store(t *testing.T, id email.ID, raw []byte, folder string) {
	t.Helper()
	if err := msg.Store(f.account, id, raw, t0); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.Add(f.account, folder, id); err != nil {
		t.Fatal(err)
	}
	if f.client.RawMessages == nil {
		f.client.RawMessages = map[email.ID][]byte{}
	}
	f.client.RawMessages[id] = raw
}

func (f *threadFixture) checker() *Checker {
	return &Checker{
		Root:         f.root,
		Accounts:     []cfg_acc.AccountConfig{{Name: "work", Type: "gmail"}},
		OwnAddresses: map[string]bool{me: true},
		Reporter:     f.reporter,
		ClientFor: func(cfg_acc.AccountConfig) (CheckClient, error) {
			return f.client, nil
		},
	}
}

func (f *threadFixture) seed(t *testing.T, e Entry) {
	t.Helper()
	if err := Put(f.root, e); err != nil {
		t.Fatal(err)
	}
}

func (f *threadFixture) awaitingView(t *testing.T) *virtual.Mailbox {
	t.Helper()
	view, err := virtual.Load(f.account, AwaitingView)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

// A reply in the cached thread settles the reminder silently: the entry
// is gone, nothing is surfaced, and no view is left behind.
func TestDueReplyInCacheClosesSilently(t *testing.T) {
	f := newThreadFixture(t)
	reply := rawMessage("reply-1", "Other <other@example.com>", "Re: Question",
		t0.Add(2*time.Hour), "In-Reply-To: <sent-1@example.com>\r\nReferences: <sent-1@example.com>\r\n")
	f.store(t, "reply-1", reply, "INBOX")
	f.seed(t, f.sent)

	surfaced, err := f.checker().Due(context.Background(), f.sent.Due)
	if err != nil || len(surfaced) != 0 {
		t.Fatalf("Due = %+v, %v; want no surfacing", surfaced, err)
	}
	if got := loadEntries(t, f.root); len(got) != 0 {
		t.Errorf("record = %+v; want the settled entry gone", got)
	}
	if _, err := virtual.Load(f.account, AwaitingView); !os.IsNotExist(err) {
		t.Errorf("awaiting view = %v; want none", err)
	}
	if f.client.ConversationCalls == 0 {
		t.Error("the server thread was never asked")
	}
}

// No reply surfaces the reminder once: flagged, in the awaiting view
// with its folder, and not surfaced again on the next poll.
func TestDueNoReplySurfacesOnceAndFillsTheView(t *testing.T) {
	f := newThreadFixture(t)
	// An earlier message from the other person, and a later one from me:
	// neither is a reply to the sent message. The own-address one would
	// join the thread only if it named the sent message, so it does not.
	f.store(t, "earlier", rawMessage("earlier", "Other <other@example.com>", "Before",
		t0.Add(-time.Hour), "References: <sent-1@example.com>\r\n"), "INBOX")
	f.store(t, "mine", rawMessage("mine", "Me <me@example.com>", "Re: Question",
		t0.Add(2*time.Hour), "In-Reply-To: <sent-1@example.com>\r\nReferences: <sent-1@example.com>\r\n"), "Sent")
	f.seed(t, f.sent)

	surfaced, err := f.checker().Due(context.Background(), f.sent.Due)
	if err != nil || len(surfaced) != 1 || surfaced[0].ID != "sent-1" {
		t.Fatalf("Due = %+v, %v; want sent-1 surfaced", surfaced, err)
	}
	got := loadEntries(t, f.root)
	if len(got) != 1 || !got[0].Surfaced {
		t.Fatalf("record = %+v; want the entry flagged surfaced", got)
	}
	view := f.awaitingView(t)
	// The cache names the folder as its index spells it ("Sent" decoded
	// lower-case, there being no cached server folder list here).
	if len(view.MessageIDs) != 1 || view.MessageIDs[0] != "sent-1" || !strings.EqualFold(view.FolderMap["sent-1"], "Sent") {
		t.Errorf("view = %+v; want sent-1 from Sent", view)
	}

	surfaced, err = f.checker().Due(context.Background(), f.sent.Due.Add(time.Hour))
	if err != nil || len(surfaced) != 0 {
		t.Fatalf("second Due surfaced %+v, %v; want none", surfaced, err)
	}
	if view := f.awaitingView(t); len(view.MessageIDs) != 1 {
		t.Errorf("view after the second poll = %+v; want sent-1 still awaiting", view)
	}
}

// A reply the cache has not got, but the server's thread names, settles
// the reminder: the candidates are loaded through the client.
func TestDueReplyOnlyOnTheServerClosesIt(t *testing.T) {
	f := newThreadFixture(t)
	reply := rawMessage("reply-9", "Other <other@example.com>", "Re: Question",
		t0.Add(3*time.Hour), "In-Reply-To: <sent-1@example.com>\r\nReferences: <sent-1@example.com>\r\n")
	f.client.RawMessages["reply-9"] = reply
	f.client.ConversationRefs = []cfg_acc.MessageFolderRef{{MessageID: "reply-9", Folder: "INBOX"}}
	f.seed(t, f.sent)

	surfaced, err := f.checker().Due(context.Background(), f.sent.Due)
	if err != nil || len(surfaced) != 0 {
		t.Fatalf("Due = %+v, %v", surfaced, err)
	}
	if got := loadEntries(t, f.root); len(got) != 0 {
		t.Errorf("record = %+v; want the settled entry gone", got)
	}
}

// A server that cannot be asked is not "no reply": the entry stays
// unflagged and out of the view, the failure is reported once, and the
// next poll -- once the server answers -- surfaces it.
func TestDueServerFailureIsNotNoReply(t *testing.T) {
	f := newThreadFixture(t)
	f.seed(t, f.sent)
	f.client.FailOn = map[string]error{"ConversationCandidates": errors.New("server boom")}

	checker := f.checker() // one checker for the run, as the watcher keeps
	for range 2 {
		surfaced, err := checker.Due(context.Background(), f.sent.Due)
		if err != nil || len(surfaced) != 0 {
			t.Fatalf("Due = %+v, %v; want nothing surfaced", surfaced, err)
		}
	}
	got := loadEntries(t, f.root)
	if len(got) != 1 || got[0].Surfaced {
		t.Fatalf("record = %+v; want the entry kept, unflagged", got)
	}
	if _, err := virtual.Load(f.account, AwaitingView); !os.IsNotExist(err) {
		t.Errorf("awaiting view = %v; want none", err)
	}
	if len(f.reporter.lines) != 1 || !strings.Contains(f.reporter.lines[0], "server boom") {
		t.Errorf("warnings = %v; want one server-boom warning", f.reporter.lines)
	}

	f.client.FailOn = nil
	surfaced, err := checker.Due(context.Background(), f.sent.Due)
	if err != nil || len(surfaced) != 1 {
		t.Fatalf("Due after the server recovers = %+v, %v; want surfaced", surfaced, err)
	}
}

// Under read-only the checker reads -- it asks the server -- but changes
// neither the record nor the view, whichever answer it gets.
func TestDueReadOnlyReadsButChangesNothing(t *testing.T) {
	f := newThreadFixture(t)
	reply := rawMessage("reply-1", "Other <other@example.com>", "Re: Question",
		t0.Add(2*time.Hour), "In-Reply-To: <sent-1@example.com>\r\nReferences: <sent-1@example.com>\r\n")
	f.store(t, "reply-1", reply, "INBOX")
	f.seed(t, f.sent)
	other := f.sent
	other.ID, other.MessageID = "sent-2", "<sent-2@example.com>"
	f.store(t, "sent-2", rawMessage("sent-2", "Me <me@example.com>", "Another", t0, ""), "Sent")
	f.seed(t, other)

	c := f.checker()
	c.ReadOnly = true
	surfaced, err := c.Due(context.Background(), f.sent.Due)
	if err != nil || len(surfaced) != 0 {
		t.Fatalf("Due = %+v, %v", surfaced, err)
	}
	if f.client.ConversationCalls == 0 {
		t.Error("read-only never asked the server")
	}
	got := loadEntries(t, f.root)
	if len(got) != 2 {
		t.Fatalf("record = %+v; want both entries kept", got)
	}
	for _, e := range got {
		if e.Surfaced {
			t.Errorf("read-only flagged %+v", e)
		}
	}
	if _, err := virtual.Load(f.account, AwaitingView); !os.IsNotExist(err) {
		t.Errorf("read-only wrote the view: %v", err)
	}
}

// A reminder for an account that is gone keeps its entry and is
// reported once, like a snoozed message whose account was removed.
func TestDueKeepsWhatItCannotCheck(t *testing.T) {
	f := newThreadFixture(t)
	gone := f.sent
	gone.Account, gone.ID = "gone", "orphan"
	f.seed(t, gone)

	checker := f.checker()
	for range 3 {
		surfaced, err := checker.Due(context.Background(), f.sent.Due)
		if err != nil || len(surfaced) != 0 {
			t.Fatalf("Due = %+v, %v", surfaced, err)
		}
	}
	if got := loadEntries(t, f.root); len(got) != 1 {
		t.Errorf("record = %+v; want the orphan kept", got)
	}
	if len(f.reporter.lines) != 1 || !strings.Contains(strings.Join(f.reporter.lines, "\n"), "no longer configured") {
		t.Errorf("warnings = %v; want one account-gone warning", f.reporter.lines)
	}
}

func TestDueDamagedRecordIsAnError(t *testing.T) {
	f := newThreadFixture(t)
	if err := os.WriteFile(Path(f.root), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := f.checker()
	c.ClientFor = func(cfg_acc.AccountConfig) (CheckClient, error) {
		return nil, errors.New("must not be asked")
	}
	if _, err := c.Due(context.Background(), t0); err == nil {
		t.Fatal("damaged record checked silently")
	}
}

// Only what is due is checked: a reminder whose time has not come is
// neither settled nor surfaced, and its account is not built.
func TestDueLeavesWhatIsNotYetDue(t *testing.T) {
	f := newThreadFixture(t)
	f.seed(t, f.sent)
	surfaced, err := f.checker().Due(context.Background(), f.sent.Due.Add(-time.Minute))
	if err != nil || len(surfaced) != 0 {
		t.Fatalf("Due early = %+v, %v", surfaced, err)
	}
	if f.client.ConversationCalls != 0 {
		t.Error("an unproven reminder was checked")
	}
}
