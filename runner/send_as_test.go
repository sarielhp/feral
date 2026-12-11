package runner

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// captureReporter records every levelled line a service reports.
type captureReporter struct{ lines []string }

func (c *captureReporter) record(format string, a ...any) {
	c.lines = append(c.lines, fmt.Sprintf(format, a...))
}
func (c *captureReporter) Infof(f string, a ...any)    { c.record(f, a...) }
func (c *captureReporter) Successf(f string, a ...any) { c.record(f, a...) }
func (c *captureReporter) Warnf(f string, a ...any)    { c.record(f, a...) }
func (c *captureReporter) Errorf(f string, a ...any)   { c.record(f, a...) }
func (c *captureReporter) Printf(f string, a ...any)   { c.record(f, a...) }
func (c *captureReporter) Progress(int, int, string)   {}

func (c *captureReporter) text() string { return strings.Join(c.lines, "\n") }

// sendAsListerStub is a mock client that lists send-as addresses, the way
// JMAP and Gmail do.
type sendAsListerStub struct {
	*mailclient.MockMailClient
	list  []string
	err   error
	calls int
}

func (s *sendAsListerStub) SendAsAddresses() ([]string, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return s.list, nil
}

var sendAsFixedTime = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

const sendAsTestToken = "abc123def456"

type sendAsFixture struct {
	svc    SendAsService
	config *cfg_g.Config
	dir    string
	acc    cfg_acc.AccountConfig
	mock   *mailclient.MockMailClient
	stub   *sendAsListerStub
	rep    *captureReporter
	out    *bytes.Buffer
}

func baseSendAsAccount() cfg_acc.AccountConfig {
	return cfg_acc.AccountConfig{
		Name: "work", Type: "jmap", Username: "me@example.com", UserName: "Worker",
	}
}

// sendAsFixtureFor builds a service over a mock client and a real config
// directory holding acc, so recording is exercised through SaveConfigFile.
func sendAsFixtureFor(t *testing.T, acc cfg_acc.AccountConfig) *sendAsFixture {
	t.Helper()
	dir := t.TempDir()
	fc := &cfg_g.FileConfig{Accounts: &[]cfg_acc.AccountConfig{acc}}
	path := dir + "/config.json"
	if err := cfg_g.SaveConfigFile(path, fc); err != nil {
		t.Fatal(err)
	}
	config := &cfg_g.Config{
		Paths:           cfg_g.Paths{ConfigDir: dir, CacheRoot: dir},
		Accounts:        []cfg_acc.AccountConfig{acc},
		SelectedAccount: "work",
	}
	mockCfg := *config
	mock := &mailclient.MockMailClient{
		Cfg:         &mockCfg,
		Labels:      []string{"INBOX", "Inbox", "Sent", "Trash"},
		RawMessages: map[email.ID][]byte{},
	}
	stub := &sendAsListerStub{MockMailClient: mock, list: []string{"me@example.com", "alias@example.com", "*@example.org"}}
	rep := &captureReporter{}
	out := &bytes.Buffer{}
	f := &sendAsFixture{config: config, dir: dir, acc: acc, mock: mock, stub: stub, rep: rep, out: out}
	f.svc = SendAsService{
		Rep:          rep,
		Out:          out,
		Now:          func() time.Time { return sendAsFixedTime },
		Token:        func() string { return sendAsTestToken },
		PollInterval: time.Second,
		Sleep:        func(time.Duration) {},
		ClientFor: func(_ *cfg_g.Config, _ string) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
			account := f.acc
			return stub, &account, nil
		},
	}
	return f
}

// arriveAt sets the mock up as the check message already arrived: a Sent
// copy (no Received header, not in the inbox) and the received copy,
// whose From is fromAddr.
func (f *sendAsFixture) arriveAt(fromAddr string) {
	subject := "feral send-as check " + sendAsTestToken
	sentRaw := "From: Alias <alias@example.com>\r\nTo: me@example.com\r\nSubject: " + subject + "\r\n\r\ncheck\r\n"
	recvRaw := "From: " + fromAddr + "\r\nTo: me@example.com\r\nSubject: " + subject + "\r\n" +
		"Received: from mail.example by mx.example for <me@example.com>\r\n\r\ncheck\r\n"
	f.mock.RawMessages["sent-1"] = []byte(sentRaw)
	f.mock.RawMessages["recv-1"] = []byte(recvRaw)
	f.mock.SearchResults = map[string][]email.ID{"": {"sent-1", "recv-1"}}
	f.mock.InboxIDs = []email.ID{"recv-1"}
}

func (f *sendAsFixture) recordedSendAs(t *testing.T) []cfg_acc.SendAsAddress {
	t.Helper()
	fc, err := cfg_g.LoadConfigFile(f.dir + "/config.json")
	if err != nil {
		t.Fatal(err)
	}
	acc, err := cfg_g.Lookup(*fc.Accounts, "work")
	if err != nil {
		t.Fatal(err)
	}
	return acc.SendAs
}

// freezeConfigMtime sets the config file's mtime to a known past time, so
// a test can prove a run saved nothing by seeing that time survive —
// saving the same canonical bytes would still move it.

func (f *sendAsFixture) freezeConfigMtime(t *testing.T) time.Time {
	t.Helper()
	return freezeConfigMtimeIn(t, f.dir)
}

func (f *sendAsFixture) assertConfigUntouched(t *testing.T, before []byte, when time.Time) {
	t.Helper()
	assertConfigUntouchedIn(t, f.dir, before, when)
}

// freezeConfigMtimeIn is freezeConfigMtime for the config.json in dir,
// shared by the send-as fixtures.
func freezeConfigMtimeIn(t *testing.T, dir string) time.Time {
	t.Helper()
	when := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(dir+"/config.json", when, when); err != nil {
		t.Fatal(err)
	}
	return when
}

// assertConfigUntouchedIn fails unless dir/config.json still has the bytes
// before and the mtime when: a run that saved nothing.
func assertConfigUntouchedIn(t *testing.T, dir string, before []byte, when time.Time) {
	t.Helper()
	after, err := os.ReadFile(dir + "/config.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("config.json changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	info, err := os.Stat(dir + "/config.json")
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(when) {
		t.Errorf("config.json was saved (mtime %v, want %v)", info.ModTime(), when)
	}
}

func (f *sendAsFixture) trashedIDs() []string {
	var out []string
	for _, moved := range f.mock.MovedEmails {
		if !strings.Contains(strings.ToLower(moved.DestLabel), "trash") {
			continue
		}
		for _, id := range moved.MessageIDs {
			out = append(out, string(id))
		}
	}
	return out
}

func TestSendAsAdd_VerifiesRecordsAndTrashesCheck(t *testing.T) {
	f := sendAsFixtureFor(t, baseSendAsAccount())
	f.arriveAt("Alias <alias@example.com>")

	err := f.svc.Add(f.config, cli.SendAsAddOptions{Address: " Alias@Example.com ", Name: "Alias", Wait: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.mock.SentRawEmails) != 1 {
		t.Fatalf("test sends = %d, want 1 direct SendEmail", len(f.mock.SentRawEmails))
	}
	sent := string(f.mock.SentRawEmails[0])
	for _, want := range []string{"From: Alias <alias@example.com>", "To: me@example.com", "Subject: feral send-as check " + sendAsTestToken} {
		if !strings.Contains(sent, want) {
			t.Errorf("check message lacks %q:\n%s", want, sent)
		}
	}
	if f.stub.calls != 1 {
		t.Errorf("server precheck calls = %d, want 1", f.stub.calls)
	}
	got := f.recordedSendAs(t)
	if len(got) != 1 || got[0].Address != "alias@example.com" || got[0].Name != "Alias" || got[0].Verified != "2026-12-10T12:00:00Z" {
		t.Fatalf("recorded = %+v, want alias/Alias/2026-12-10T12:00:00Z", got)
	}
	trashed := f.trashedIDs()
	if len(trashed) != 2 {
		t.Fatalf("trashed = %v, want both check copies", trashed)
	}
	if f.config.Accounts[0].SendAs == nil {
		t.Error("the session config was not updated in memory")
	}
}

func TestSendAsAdd_RefusedBeforeAnySend(t *testing.T) {
	cases := []struct {
		name    string
		acc     cfg_acc.AccountConfig
		mutate  func(f *sendAsFixture)
		address string
		want    string
	}{
		{"read-only", baseSendAsAccount(), func(f *sendAsFixture) { f.config.ReadOnly = true }, "alias@example.com", "--read-only"},
		{"dry-run", baseSendAsAccount(), func(f *sendAsFixture) { f.config.DryRun = true }, "alias@example.com", "--dry-run"},
		{"mbox", cfg_acc.AccountConfig{Name: "work", Type: "mbox", Path: "/tmp/x.mbox", Username: "me@example.com"}, func(*sendAsFixture) {}, "alias@example.com", "mbox"},
		{"invalid", baseSendAsAccount(), func(*sendAsFixture) {}, "not an address", "not a valid email address"},
		{"primary", baseSendAsAccount(), func(*sendAsFixture) {}, "me@example.com", "primary send address"},
		{"duplicate", func() cfg_acc.AccountConfig {
			acc := baseSendAsAccount()
			acc.SendAs = []cfg_acc.SendAsAddress{{Address: "alias@example.com", Verified: "2026-01-01T00:00:00Z"}}
			return acc
		}(), func(*sendAsFixture) {}, "alias@example.com", "already a verified send address"},
		{"refusing client", baseSendAsAccount(), func(f *sendAsFixture) { f.mock.Cfg.ReadOnly = true }, "alias@example.com", "refuses changes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := sendAsFixtureFor(t, tc.acc)
			tc.mutate(f)
			err := f.svc.Add(f.config, cli.SendAsAddOptions{Address: tc.address, Wait: time.Second})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if len(f.mock.SentRawEmails) != 0 {
				t.Errorf("a refused add sent %d message(s)", len(f.mock.SentRawEmails))
			}
		})
	}
}

func TestSendAsAdd_PrecheckNotListedSendsNothing(t *testing.T) {
	f := sendAsFixtureFor(t, baseSendAsAccount())
	f.stub.list = []string{"me@example.com"}
	err := f.svc.Add(f.config, cli.SendAsAddOptions{Address: "alias@example.com", Wait: time.Second})
	if err == nil || !strings.Contains(err.Error(), "not listed") || !strings.Contains(err.Error(), "Settings -> Sending identities") {
		t.Fatalf("err = %v, want the not-listed refusal naming the Fastmail setting", err)
	}
	if len(f.mock.SentRawEmails) != 0 {
		t.Errorf("sent %d message(s) after a failed precheck", len(f.mock.SentRawEmails))
	}
}

func TestSendAsAdd_PrecheckErrorWarnsAndSends(t *testing.T) {
	f := sendAsFixtureFor(t, baseSendAsAccount())
	f.stub.err = errors.New("missing scope")
	f.arriveAt("Alias <alias@example.com>")
	if err := f.svc.Add(f.config, cli.SendAsAddOptions{Address: "alias@example.com", Wait: 30 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.rep.text(), "missing scope") {
		t.Errorf("the precheck failure was not warned about:\n%s", f.rep.text())
	}
	if len(f.recordedSendAs(t)) != 1 {
		t.Error("the verified address was not recorded after a warned precheck failure")
	}
}

func TestSendAsAdd_NoListerSaysTestSendIsTheOnlyCheck(t *testing.T) {
	f := sendAsFixtureFor(t, cfg_acc.AccountConfig{Name: "work", Type: "outlook", Username: "me@example.com", UserName: "Worker"})
	plain := f.mock
	f.svc.ClientFor = func(_ *cfg_g.Config, _ string) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
		account := f.acc
		return plain, &account, nil
	}
	f.arriveAt("Alias <alias@example.com>")
	if err := f.svc.Add(f.config, cli.SendAsAddOptions{Address: "alias@example.com", Wait: 30 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.rep.text(), "the test send is the only check") {
		t.Errorf("no-lister backend did not say the test send is the only check:\n%s", f.rep.text())
	}
}

func TestSendAsAdd_RewrittenFromRecordsNothingAndTrashes(t *testing.T) {
	f := sendAsFixtureFor(t, baseSendAsAccount())
	f.arriveAt("Worker <me@example.com>")
	err := f.svc.Add(f.config, cli.SendAsAddOptions{Address: "alias@example.com", Wait: 30 * time.Second})
	want := "the server sent it as me@example.com, not alias@example.com: it is not allowed to send as alias@example.com"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if got := f.recordedSendAs(t); len(got) != 0 {
		t.Errorf("recorded = %+v after a rewritten From, want nothing", got)
	}
	if len(f.trashedIDs()) != 2 {
		t.Errorf("trashed = %v, want both check copies moved to the trash", f.trashedIDs())
	}
}

func TestSendAsAdd_TimeoutRecordsNothingAndNamesToken(t *testing.T) {
	f := sendAsFixtureFor(t, baseSendAsAccount())
	err := f.svc.Add(f.config, cli.SendAsAddOptions{Address: "alias@example.com", Wait: 3 * time.Second})
	if err == nil || !strings.Contains(err.Error(), sendAsTestToken) || !strings.Contains(err.Error(), "did not arrive within 3s") || !strings.Contains(err.Error(), "nothing recorded") {
		t.Fatalf("err = %v, want a timeout naming the wait, the token and that nothing was recorded", err)
	}
	if got := f.recordedSendAs(t); len(got) != 0 {
		t.Errorf("recorded = %+v after a timeout, want nothing", got)
	}
	if len(f.mock.SentRawEmails) != 1 {
		t.Errorf("test sends = %d, want the one check send (left for the user to find by token)", len(f.mock.SentRawEmails))
	}
}

func TestSendAsAdd_SendOutcomeUnknownRecordsNothing(t *testing.T) {
	f := sendAsFixtureFor(t, baseSendAsAccount())
	f.mock.FailOn = map[string]error{"SendEmail": fmt.Errorf("answered 500: %w", mailclient.ErrSendOutcomeUnknown)}
	err := f.svc.Add(f.config, cli.SendAsAddOptions{Address: "alias@example.com", Wait: time.Second})
	if !errors.Is(err, mailclient.ErrSendOutcomeUnknown) {
		t.Fatalf("err = %v, want it to wrap ErrSendOutcomeUnknown", err)
	}
	if !strings.Contains(err.Error(), "outcome is unknown") {
		t.Errorf("err = %v, want it to say the outcome is unknown", err)
	}
	if got := f.recordedSendAs(t); len(got) != 0 {
		t.Errorf("recorded = %+v after an unknown outcome, want nothing", got)
	}
	if f.mock.LastSearchQuery != "" {
		t.Errorf("polled for the check after an unknown send outcome (query %q)", f.mock.LastSearchQuery)
	}
}

func TestSendAsAdd_RecheckUpdatesVerifiedAndKeepsName(t *testing.T) {
	acc := baseSendAsAccount()
	acc.SendAs = []cfg_acc.SendAsAddress{{Address: "alias@example.com", Name: "Old Alias", Verified: "2026-01-01T00:00:00Z"}}
	f := sendAsFixtureFor(t, acc)
	f.arriveAt("Alias <alias@example.com>")
	err := f.svc.Add(f.config, cli.SendAsAddOptions{Address: "alias@example.com", Wait: 30 * time.Second, Recheck: true})
	if err != nil {
		t.Fatal(err)
	}
	got := f.recordedSendAs(t)
	if len(got) != 1 || got[0].Verified != "2026-12-10T12:00:00Z" || got[0].Name != "Old Alias" {
		t.Fatalf("rechecked = %+v, want the date refreshed and the name kept", got)
	}
}

func TestSendAsListAndRemove(t *testing.T) {
	acc := baseSendAsAccount()
	acc.SendAs = []cfg_acc.SendAsAddress{{Address: "alias@example.com", Name: "Alias", Verified: "2026-01-01T00:00:00Z"}}
	f := sendAsFixtureFor(t, acc)

	if err := f.svc.List(f.config); err != nil {
		t.Fatal(err)
	}
	out := f.out.String()
	for _, want := range []string{"me@example.com", "alias@example.com", "2026-01-01T00:00:00Z"} {
		if !strings.Contains(out, want) {
			t.Errorf("list output lacks %q:\n%s", want, out)
		}
	}

	f.config.DryRun = true
	if err := f.svc.Remove(f.config, "alias@example.com"); err == nil || !strings.Contains(err.Error(), "--dry-run") {
		t.Fatalf("rm under --dry-run err = %v, want a refusal", err)
	}
	f.config.DryRun = false
	f.config.ReadOnly = true // allowed, like display-name
	if err := f.svc.Remove(f.config, "ALIAS@example.com"); err != nil {
		t.Fatal(err)
	}
	if got := f.recordedSendAs(t); len(got) != 0 {
		t.Errorf("after rm recorded = %+v, want none", got)
	}
}

// Import copies the addresses the server lists that feral does not know
// yet — the primary, an already-recorded address, a repeat and a
// wildcard aside — with Verified empty, in server order, and sends no
// mail.
func TestSendAsImport_AddsNewListedInServerOrder(t *testing.T) {
	acc := baseSendAsAccount()
	acc.SendAs = []cfg_acc.SendAsAddress{{Address: "existing@example.com", Name: "Existing", Verified: "2026-01-01T00:00:00Z"}}
	f := sendAsFixtureFor(t, acc)
	f.stub.list = []string{"me@example.com", "First@Example.com", "existing@example.com", "second@example.com", "first@example.com", "*@example.org", "  "}

	if err := f.svc.Import(f.config); err != nil {
		t.Fatal(err)
	}
	got := f.recordedSendAs(t)
	if len(got) != 3 {
		t.Fatalf("recorded = %+v, want the existing entry and the two new addresses", got)
	}
	if got[0].Address != "existing@example.com" || got[0].Name != "Existing" || got[0].Verified != "2026-01-01T00:00:00Z" {
		t.Errorf("existing entry changed: %+v", got[0])
	}
	if got[1].Address != "first@example.com" || got[1].Name != "" || got[1].Verified != "" {
		t.Errorf("first imported = %+v, want first@example.com with name and verified empty", got[1])
	}
	if got[2].Address != "second@example.com" || got[2].Name != "" || got[2].Verified != "" {
		t.Errorf("second imported = %+v, want second@example.com with name and verified empty", got[2])
	}
	for _, want := range []string{
		"*@example.org: any address at example.org is allowed; add one with feral account send-as add <address>",
		"Added first@example.com (listed by the server, not test-sent).",
		"Added second@example.com (listed by the server, not test-sent).",
		"Added 2 address(es) to work.",
	} {
		if !strings.Contains(f.rep.text(), want) {
			t.Errorf("import report lacks %q:\n%s", want, f.rep.text())
		}
	}
	if len(f.mock.SentRawEmails) != 0 {
		t.Errorf("import sent %d message(s), want none", len(f.mock.SentRawEmails))
	}
	if f.stub.calls != 1 {
		t.Errorf("server list calls = %d, want 1", f.stub.calls)
	}
	if len(f.config.Accounts[0].SendAs) != 3 {
		t.Errorf("session config not updated in memory: %+v", f.config.Accounts[0].SendAs)
	}
}

func TestSendAsImport_DryRunListsWithoutSaving(t *testing.T) {
	f := sendAsFixtureFor(t, baseSendAsAccount())
	before, err := os.ReadFile(f.dir + "/config.json")
	if err != nil {
		t.Fatal(err)
	}
	when := f.freezeConfigMtime(t)
	f.config.DryRun = true

	if err := f.svc.Import(f.config); err != nil {
		t.Fatal(err)
	}
	f.assertConfigUntouched(t, before, when)
	if !strings.Contains(f.rep.text(), "Would add alias@example.com") {
		t.Errorf("dry-run import did not list the addition:\n%s", f.rep.text())
	}
	if got := f.recordedSendAs(t); len(got) != 0 {
		t.Errorf("recorded = %+v after a dry run, want nothing", got)
	}
	if len(f.mock.SentRawEmails) != 0 {
		t.Errorf("dry-run import sent %d message(s)", len(f.mock.SentRawEmails))
	}
}

func TestSendAsImport_NothingNewSavesNothing(t *testing.T) {
	acc := baseSendAsAccount()
	acc.SendAs = []cfg_acc.SendAsAddress{{Address: "alias@example.com", Verified: "2026-01-01T00:00:00Z"}}
	f := sendAsFixtureFor(t, acc)
	before, err := os.ReadFile(f.dir + "/config.json")
	if err != nil {
		t.Fatal(err)
	}
	when := f.freezeConfigMtime(t)

	if err := f.svc.Import(f.config); err != nil {
		t.Fatal(err)
	}
	f.assertConfigUntouched(t, before, when)
	for _, want := range []string{
		"Nothing new: every address work allows is already known.",
		"*@example.org: any address at example.org is allowed; add one with feral account send-as add <address>",
	} {
		if !strings.Contains(f.rep.text(), want) {
			t.Errorf("import report lacks %q:\n%s", want, f.rep.text())
		}
	}
	if got := f.recordedSendAs(t); len(got) != 1 || got[0].Verified != "2026-01-01T00:00:00Z" {
		t.Errorf("recorded = %+v, want the one existing entry unchanged", got)
	}
}

func TestSendAsImport_NoListerError(t *testing.T) {
	f := sendAsFixtureFor(t, cfg_acc.AccountConfig{Name: "work", Type: "outlook", Username: "me@example.com", UserName: "Worker"})
	plain := f.mock
	f.svc.ClientFor = func(_ *cfg_g.Config, _ string) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
		account := f.acc
		return plain, &account, nil
	}

	err := f.svc.Import(f.config)
	want := "work does not list its send-as addresses; add each with feral account send-as add <address>"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if got := f.recordedSendAs(t); len(got) != 0 {
		t.Errorf("recorded = %+v after a no-lister refusal, want nothing", got)
	}
}

func TestSendAsImport_ListErrorWrapped(t *testing.T) {
	f := sendAsFixtureFor(t, baseSendAsAccount())
	boom := errors.New("boom")
	f.stub.err = boom

	err := f.svc.Import(f.config)
	if !errors.Is(err, boom) || err == nil || !strings.Contains(err.Error(), "list the send-as addresses work allows: boom") {
		t.Fatalf("err = %v, want the listing failure wrapped with the account it allows", err)
	}
}

func TestSendAsImport_MboxRefusedBeforeClient(t *testing.T) {
	acc := cfg_acc.AccountConfig{Name: "work", Type: "mbox", Path: "/tmp/x.mbox", Username: "me@example.com"}
	f := sendAsFixtureFor(t, acc)
	built := false
	f.svc.ClientFor = func(_ *cfg_g.Config, _ string) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
		built = true
		account := f.acc
		return f.stub, &account, nil
	}

	err := f.svc.Import(f.config)
	want := "account work is an mbox file: it cannot send mail as another address"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if built {
		t.Error("a client was built for an mbox account import")
	}
}

// An address the server no longer lists is warned about and kept; the
// same address under a server wildcard is not warned about.
func TestSendAsImport_WarnsAboutUnlistedAndKeepsIt(t *testing.T) {
	acc := baseSendAsAccount()
	acc.SendAs = []cfg_acc.SendAsAddress{{Address: "old@example.com", Verified: "2026-01-01T00:00:00Z"}}
	f := sendAsFixtureFor(t, acc)
	f.stub.list = []string{"me@example.com", "alias@example.com"}

	if err := f.svc.Import(f.config); err != nil {
		t.Fatal(err)
	}
	want := "old@example.com is no longer listed by the server; remove it with feral account send-as rm old@example.com"
	if !strings.Contains(f.rep.text(), want) {
		t.Errorf("import report lacks the unlisted warning %q:\n%s", want, f.rep.text())
	}
	got := f.recordedSendAs(t)
	if len(got) != 2 || got[0].Address != "old@example.com" || got[1].Address != "alias@example.com" {
		t.Errorf("recorded = %+v, want the unlisted entry kept and the listed one added", got)
	}
}

func TestSendAsImport_WildcardCoveredEntryIsNotWarned(t *testing.T) {
	acc := baseSendAsAccount()
	acc.SendAs = []cfg_acc.SendAsAddress{{Address: "old@example.org", Verified: "2026-01-01T00:00:00Z"}}
	f := sendAsFixtureFor(t, acc)
	f.stub.list = []string{"me@example.com", "*@example.org"}

	if err := f.svc.Import(f.config); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.rep.text(), "is no longer listed by the server") {
		t.Errorf("a wildcard-covered address was warned about:\n%s", f.rep.text())
	}
	if !strings.Contains(f.rep.text(), "Nothing new: every address work allows is already known.") {
		t.Errorf("import report lacks the nothing-new line:\n%s", f.rep.text())
	}
	if got := f.recordedSendAs(t); len(got) != 1 || got[0].Address != "old@example.org" {
		t.Errorf("recorded = %+v, want only the wildcard-covered entry", got)
	}
}

// Listing is a read and the write records what the server reported, so a
// read-only account — decorator and all — still imports.
func TestSendAsImport_ReadOnlyAccountStillSaves(t *testing.T) {
	acc := baseSendAsAccount()
	acc.ReadOnly = true
	f := sendAsFixtureFor(t, acc)
	f.config.ReadOnly = true
	f.svc.ClientFor = func(_ *cfg_g.Config, _ string) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
		account := f.acc
		return mailclient.NewReadOnlyMailClient(f.stub, "work"), &account, nil
	}

	if err := f.svc.Import(f.config); err != nil {
		t.Fatal(err)
	}
	got := f.recordedSendAs(t)
	if len(got) != 1 || got[0].Address != "alias@example.com" || got[0].Verified != "" {
		t.Errorf("recorded = %+v, want the imported alias with verified empty", got)
	}
	if len(f.mock.SentRawEmails) != 0 {
		t.Errorf("read-only import sent %d message(s)", len(f.mock.SentRawEmails))
	}
}

// An imported entry (Verified empty) is checked by add without
// --recheck, and the check fills its Verified in.
func TestSendAsAdd_ImportedEntryRunsCheckWithoutRecheck(t *testing.T) {
	acc := baseSendAsAccount()
	acc.SendAs = []cfg_acc.SendAsAddress{{Address: "alias@example.com"}}
	f := sendAsFixtureFor(t, acc)
	f.arriveAt("Alias <alias@example.com>")

	if err := f.svc.Add(f.config, cli.SendAsAddOptions{Address: "alias@example.com", Wait: 30 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if len(f.mock.SentRawEmails) != 1 {
		t.Errorf("test sends = %d, want the one check send", len(f.mock.SentRawEmails))
	}
	got := f.recordedSendAs(t)
	if len(got) != 1 || got[0].Address != "alias@example.com" || got[0].Verified != "2026-12-10T12:00:00Z" {
		t.Errorf("recorded = %+v, want the imported entry now verified at the check time", got)
	}
}

func TestSendAsList_ImportedEntryListedByServer(t *testing.T) {
	acc := baseSendAsAccount()
	acc.SendAs = []cfg_acc.SendAsAddress{
		{Address: "alias@example.com"},
		{Address: "verified@example.com", Verified: "2026-01-01T00:00:00Z"},
	}
	f := sendAsFixtureFor(t, acc)

	if err := f.svc.List(f.config); err != nil {
		t.Fatal(err)
	}
	out := f.out.String()
	if !strings.Contains(out, "alias@example.com listed by server") {
		t.Errorf("list output lacks the listed-by-server imported entry:\n%s", out)
	}
	if !strings.Contains(out, "verified@example.com verified 2026-01-01T00:00:00Z") {
		t.Errorf("list output lacks the verified entry:\n%s", out)
	}
}
