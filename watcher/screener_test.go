package watcher

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/mute"
)

// screenFixture is an account with the screener on, "a" seeded in its
// watermark, and a known (whitelisted) and an approved sender. Messages
// arrive by setting the client's inbox ids and polling again.
type screenFixture struct {
	deps       Deps
	rep        *recordingReporter
	notifier   *fakeNotifier
	screenErr  error
	screenCall []email.ID
	archived   []email.ID
	client     *mailclient.MockMailClient
}

func screenRaw(subject, from, headers string) []byte {
	return []byte("From: " + from + "\r\n" +
		"Subject: " + subject + "\r\n" +
		"Date: Mon, 12 Oct 2026 10:00:00 +0000\r\n" +
		"Message-ID: <" + subject + "@example.com>\r\n" +
		headers + "\r\nBody\r\n")
}

func newScreenFixture(t *testing.T, seed bool) *screenFixture {
	t.Helper()
	f := &screenFixture{rep: &recordingReporter{}, notifier: &fakeNotifier{}}
	f.client = newMock([]cfg_acc.MessageFolderRef{{MessageID: "a", Folder: "Inbox"}}, map[email.ID][]byte{
		"a": rawMessage("old", "alice@example.com"),
		"k": screenRaw("knownmail", "known@example.com", ""),
		"p": screenRaw("approvedmail", "approved@example.com", ""),
		"u": screenRaw("strangermail", "stranger@example.com", ""),
		"v": screenRaw("othermail", "other@example.com", ""),
		"l": screenRaw("listmail", "lister@example.com", "List-Id: <dev.example.org>\r\n"),
		"m": screenRaw("mutedmail", "stranger@example.com", "References: <root@example.com>\r\n"),
	})
	f.deps = testDeps(t, f.client, f.rep)
	f.deps.Config.ConfigDir = t.TempDir()
	f.deps.Config.Accounts[0].Screener = true
	f.deps.Config.Accounts[0].Whitelist = []string{"known@example.com"}
	f.deps.Config.Accounts[0].ApprovedSenders = []string{"approved@example.com"}
	f.deps.screenTracker = &screenTracker{warned: map[string]bool{}}
	f.deps.Screen = func(_ context.Context, account cfg_acc.AccountConfig, ids []email.ID) error {
		if account.Name != "work" {
			t.Errorf("screened in %q, want the polled account", account.Name)
		}
		f.screenCall = append(f.screenCall, ids...)
		return f.screenErr
	}
	f.deps.Archive = func(_ context.Context, _ cfg_acc.AccountConfig, ids []email.ID) error {
		f.archived = append(f.archived, ids...)
		return nil
	}
	path, err := mute.Path(f.deps.Config.ConfigDir, "work")
	if err != nil {
		t.Fatal(err)
	}
	list := &mute.List{}
	list.Add(mute.Thread{Key: "<root@example.com>", Scheme: mute.SchemeHeaderRoot, MutedAt: fixedNow()})
	if err := list.Save(path); err != nil {
		t.Fatal(err)
	}
	if seed {
		f.poll(t, Options{}) // first run: records "a"
	}
	return f
}

func (f *screenFixture) poll(t *testing.T, opts Options) {
	t.Helper()
	if err := checkAccount(context.Background(), f.deps, opts, f.rep, f.notifier,
		f.deps.Config.Accounts[0], f.deps.Now); err != nil {
		t.Fatalf("checkAccount: %v", err)
	}
}

func (f *screenFixture) arrive(ids ...email.ID) { f.client.InboxIDs = ids }

// announced is the ordinary new-mail notifications: the ones naming a
// message. The screened aggregate names none, so it is not counted here.
func (f *screenFixture) announced() []email.ID {
	var ids []email.ID
	for _, n := range f.notifier.got {
		if n.ID != "" {
			ids = append(ids, n.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

func (f *screenFixture) aggregates() []Notification {
	var got []Notification
	for _, n := range f.notifier.got {
		if n.ID == "" {
			got = append(got, n)
		}
	}
	return got
}

func repLines(rep *recordingReporter, substr string) int {
	n := 0
	for _, line := range rep.lines {
		if strings.Contains(line, substr) {
			n++
		}
	}
	return n
}

// An unknown sender's mail is screened; a known and an approved sender's
// is announced as ever. Screened mail is recorded as seen, so the next
// poll does not screen it again.
func TestCheckAccountScreensUnknownSendersOnly(t *testing.T) {
	f := newScreenFixture(t, true)
	f.arrive("k", "p", "u")
	f.poll(t, Options{})
	if !slices.Equal(f.screenCall, []email.ID{"u"}) {
		t.Errorf("screened %v, want only the stranger's u", f.screenCall)
	}
	if got := f.announced(); !slices.Equal(got, []email.ID{"k", "p"}) {
		t.Errorf("announced %v, want the known and approved mail", got)
	}
	f.poll(t, Options{})
	if len(f.screenCall) != 1 {
		t.Errorf("a second poll screened again: %v", f.screenCall)
	}
}

func TestCheckAccountNeverScreensListMail(t *testing.T) {
	f := newScreenFixture(t, true)
	f.arrive("l", "u")
	f.poll(t, Options{})
	if !slices.Equal(f.screenCall, []email.ID{"u"}) {
		t.Errorf("screened %v, want only u; list mail is never screened", f.screenCall)
	}
	if got := f.announced(); !slices.Equal(got, []email.ID{"l"}) {
		t.Errorf("announced %v, want the list message", got)
	}
}

// Mute runs first: a muted thread's message from a new sender is
// archived, never also screened.
func TestCheckAccountMutedNewSenderIsArchivedNotScreened(t *testing.T) {
	f := newScreenFixture(t, true)
	f.arrive("m", "u")
	f.poll(t, Options{})
	if !slices.Equal(f.archived, []email.ID{"m"}) {
		t.Errorf("archived %v, want the muted m", f.archived)
	}
	if !slices.Equal(f.screenCall, []email.ID{"u"}) {
		t.Errorf("screened %v, want only u; the muted m was already archived", f.screenCall)
	}
	if got := f.announced(); len(got) != 0 {
		t.Errorf("announced %v, want nothing: m archived, u screened", got)
	}
}

func TestCheckAccountScreenerOffScreensNothing(t *testing.T) {
	f := newScreenFixture(t, true)
	f.deps.Config.Accounts[0].Screener = false
	f.arrive("u")
	f.poll(t, Options{})
	if len(f.screenCall) != 0 {
		t.Errorf("screened %v with the screener off", f.screenCall)
	}
	if got := f.announced(); !slices.Equal(got, []email.ID{"u"}) {
		t.Errorf("announced %v, want u", got)
	}
}

// When the known-sender lists cannot be read the set fails open: nothing
// is screened, everything is announced, and the refusal is reported
// once for the run even though later polls meet it again.
func TestCheckAccountFailOpenScreensNothingAndWarnsOnce(t *testing.T) {
	f := newScreenFixture(t, true)
	path := filepath.Join(f.deps.Config.ConfigDir, "contacts.json")
	if err := os.WriteFile(path, []byte("{damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.arrive("u")
	f.poll(t, Options{})
	if len(f.screenCall) != 0 {
		t.Errorf("screened %v on an unreadable known set", f.screenCall)
	}
	if got := f.announced(); !slices.Equal(got, []email.ID{"u"}) {
		t.Errorf("announced %v, want u", got)
	}
	f.arrive("v")
	f.poll(t, Options{})
	if len(f.screenCall) != 0 {
		t.Errorf("screened %v on the second poll", f.screenCall)
	}
	const want = "known-sender lists could not be read"
	if got := repLines(f.rep, want); got != 1 {
		t.Errorf("%q reported %d times, want once per run: %v", want, got, f.rep.lines)
	}
}

// Screened mail is silent only once it is filed: a failed move announces
// it as ordinary new mail, with no screened aggregate.
func TestCheckAccountAnnouncesScreenedMailItCannotFile(t *testing.T) {
	f := newScreenFixture(t, true)
	f.screenErr = errors.New("server said no")
	f.arrive("k", "u")
	f.poll(t, Options{})
	if got := f.announced(); !slices.Equal(got, []email.ID{"k", "u"}) {
		t.Errorf("announced %v, want both", got)
	}
	if got := f.aggregates(); len(got) != 0 {
		t.Errorf("aggregates %v for a filing that never happened", got)
	}
	if !f.rep.has("screening 1 message(s) from new senders failed") {
		t.Errorf("the failed screening was not reported: %v", f.rep.lines)
	}
}

// A partly successful filing is handled per message, as a partly
// successful mute archive is: what the server accepted stays screened
// and silent, and only the refused message is announced.
func TestCheckAccountPartialScreenAnnouncesOnlyRefused(t *testing.T) {
	f := newScreenFixture(t, true)
	f.screenErr = &mailclient.PartialMoveError{Failed: []email.ID{"v"}, Err: errors.New("server refused v")}
	f.arrive("k", "u", "v")
	f.poll(t, Options{})
	if !slices.Equal(f.screenCall, []email.ID{"u", "v"}) {
		t.Errorf("screening attempted for %v, want u and v", f.screenCall)
	}
	if got := f.announced(); !slices.Equal(got, []email.ID{"k", "v"}) {
		t.Errorf("announced %v, want k and the refused v", got)
	}
	agg := f.aggregates()
	if len(agg) != 1 || !strings.Contains(agg[0].Subject, "1 message") {
		t.Errorf("aggregates %+v, want one for the 1 message screened", agg)
	}
	if !f.rep.has("failed for 1 of 2 message(s)") {
		t.Errorf("the partial failure was not reported: %v", f.rep.lines)
	}
}

// Nothing is screened under --read-only, --dry-run, a refusing account,
// an mbox account, or an Outlook cache with default IDs: the mail is
// announced instead, no folder is filed to, and the reason is said once
// per run.
func TestCheckAccountScreensNothingWhenRefused(t *testing.T) {
	cases := map[string]struct {
		setup func(t *testing.T, f *screenFixture)
		want  string
	}{
		"read-only":        {func(_ *testing.T, f *screenFixture) { f.deps.Config.ReadOnly = true }, "--read-only"},
		"dry-run":          {func(_ *testing.T, f *screenFixture) { f.deps.Config.DryRun = true }, "--dry-run"},
		"refusing account": {func(_ *testing.T, f *screenFixture) { f.deps.Config.Accounts[0].ReadOnly = true }, "refuses changes"},
		"imap account":     {func(_ *testing.T, f *screenFixture) { f.deps.Config.Accounts[0].Type = "imap" }, "refuses changes"},
		"mbox account":     {func(_ *testing.T, f *screenFixture) { f.deps.Config.Accounts[0].Type = "mbox" }, "mbox"},
		"no screener":      {func(_ *testing.T, f *screenFixture) { f.deps.Screen = nil }, "no screener was supplied"},
		"outlook default ids": {
			func(t *testing.T, f *screenFixture) {
				acct := f.deps.Config.AccountCacheFor(f.deps.Config.Accounts[0])
				err := meta.Write(acct, meta.Manifest{Version: meta.CurrentVersion, Backend: "outlook", IDScheme: meta.SchemeGraphDefault})
				if err != nil {
					t.Fatal(err)
				}
			},
			"Outlook default IDs",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newScreenFixture(t, true)
			tc.setup(t, f)
			f.arrive("k", "u")
			f.poll(t, Options{})
			if len(f.screenCall) != 0 {
				t.Errorf("screened %v in a session that may not screen", f.screenCall)
			}
			if got := f.announced(); !slices.Equal(got, []email.ID{"k", "u"}) {
				t.Errorf("announced %v, want both", got)
			}
			if got := f.aggregates(); len(got) != 0 {
				t.Errorf("aggregates %v for mail that was not screened", got)
			}
			f.arrive("v")
			f.poll(t, Options{})
			if got := repLines(f.rep, tc.want); got != 1 {
				t.Errorf("%q reported %d times, want once per run: %v", tc.want, got, f.rep.lines)
			}
		})
	}
}

// The first run of an account records what it finds and screens
// nothing: turning the screener on screens only mail that arrives
// afterwards.
func TestCheckAccountFirstRunScreensNothing(t *testing.T) {
	f := newScreenFixture(t, false)
	f.arrive("k", "u")
	f.poll(t, Options{})
	if len(f.screenCall) != 0 {
		t.Errorf("screened %v on the first run", f.screenCall)
	}
	if len(f.notifier.got) != 0 {
		t.Fatalf("first run notified %+v, want none", f.notifier.got)
	}
	if !f.rep.has("first run") {
		t.Errorf("first run did not report itself: %v", f.rep.lines)
	}
}

// Screened mail is one aggregate notification per account per poll,
// and it is not counted in the ordinary new-mail notification.
func TestCheckAccountScreenedMailGetsOneAggregate(t *testing.T) {
	f := newScreenFixture(t, true)
	f.arrive("u", "v", "k")
	f.poll(t, Options{})
	agg := f.aggregates()
	if len(agg) != 1 {
		t.Fatalf("aggregates %+v, want exactly one", agg)
	}
	if agg[0].Account != "work" || !strings.Contains(agg[0].Subject, "2 message(s) from new senders screened") {
		t.Errorf("aggregate %+v, want work's 2 screened messages", agg[0])
	}
	if got := f.announced(); !slices.Equal(got, []email.ID{"k"}) {
		t.Errorf("announced %v, want only k; screened mail is not counted there", got)
	}
	if f.notifier.calls != 2 {
		t.Errorf("notifier calls %d, want the aggregate and the ordinary one", f.notifier.calls)
	}
	if !f.rep.has("2 message(s) from new senders screened") {
		t.Errorf("the aggregate was not logged: %v", f.rep.lines)
	}
}

// The --on-mail hook runs for announced mail only: a screened message
// never reaches it.
func TestCheckAccountHookNotRunForScreenedMail(t *testing.T) {
	f := newScreenFixture(t, true)
	out := filepath.Join(t.TempDir(), "hook.out")
	t.Setenv("WATCH_HOOK_OUT", out)
	script := filepath.Join(t.TempDir(), "hook.sh")
	body := "#!/bin/sh\nprintf '%s\\n' \"$FERAL_SUBJECT|$FERAL_ID\" >> \"$WATCH_HOOK_OUT\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	f.arrive("u", "k")
	f.poll(t, Options{OnMail: script})
	if !slices.Equal(f.screenCall, []email.ID{"u"}) {
		t.Fatalf("screened %v, want u filed before the hook could see it", f.screenCall)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("hook did not write its output: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "knownmail|k" {
		t.Errorf("hook saw %q, want only the announced known mail", got)
	}
}
