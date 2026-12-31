package runner

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// sendAsTrialFixture is two accounts over two mock clients, with a token
// sequence (tok0001, tok0002, ...) so each test message carries its own
// subject, and a sleep that records instead of sleeping.
type sendAsTrialFixture struct {
	svc            SendAsService
	config         *cfg_g.Config
	dir            string
	senderAcc      cfg_acc.AccountConfig
	receiverAcc    cfg_acc.AccountConfig
	senderMock     *mailclient.MockMailClient
	receiverMock   *mailclient.MockMailClient
	rep            *captureReporter
	out            *bytes.Buffer
	sleeps         []time.Duration
	clientForCalls int
	tokenSeq       int
}

// trialSenderAccount is the send-from fixture account with one verified
// send-as address and one imported (never test-sent) one.
func trialSenderAccount() cfg_acc.AccountConfig {
	acc := sendAsAccountFixture()
	acc.SendAs[0].Name = "Alias"
	acc.SendAs[1] = cfg_acc.SendAsAddress{Address: "second@example.com", Name: "Second"}
	return acc
}

func trialReceiverAccount() cfg_acc.AccountConfig {
	return cfg_acc.AccountConfig{
		Name: "testbox", Type: "jmap", Username: "testbox@example.com", UserName: "Test Box",
	}
}

func sendAsTrialFixtureFor(t *testing.T, sender, receiver cfg_acc.AccountConfig) *sendAsTrialFixture {
	t.Helper()
	dir := t.TempDir()
	fc := &cfg_g.FileConfig{Accounts: &[]cfg_acc.AccountConfig{sender, receiver}}
	path := dir + "/config.json"
	if err := cfg_g.SaveConfigFile(path, fc); err != nil {
		t.Fatal(err)
	}
	config := &cfg_g.Config{
		Paths:           cfg_g.Paths{ConfigDir: dir, CacheRoot: dir},
		Accounts:        []cfg_acc.AccountConfig{sender, receiver},
		SelectedAccount: cfg_g.AccountName(sender.Name),
	}
	newMock := func() *mailclient.MockMailClient {
		mockCfg := *config
		return &mailclient.MockMailClient{
			Cfg:           &mockCfg,
			Labels:        []string{"INBOX", "Inbox", "Sent", "Trash"},
			RawMessages:   map[email.ID][]byte{},
			SearchResults: map[string][]email.ID{},
		}
	}
	f := &sendAsTrialFixture{
		config: config, dir: dir, senderAcc: sender, receiverAcc: receiver,
		senderMock: newMock(), receiverMock: newMock(),
		rep: &captureReporter{}, out: &bytes.Buffer{},
	}
	f.svc = SendAsService{
		Rep:          f.rep,
		Out:          f.out,
		Now:          func() time.Time { return sendAsFixedTime },
		Token:        func() string { f.tokenSeq++; return fmt.Sprintf("tok%04d", f.tokenSeq) },
		PollInterval: time.Second,
		Sleep:        func(d time.Duration) { f.sleeps = append(f.sleeps, d) },
		ClientFor: func(_ *cfg_g.Config, account string) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
			f.clientForCalls++
			return f.clientForAccount(account)
		},
	}
	return f
}

func (f *sendAsTrialFixture) clientForAccount(account string) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
	if strings.EqualFold(account, f.senderAcc.Name) {
		acc := f.senderAcc
		return f.senderMock, &acc, nil
	}
	if strings.EqualFold(account, f.receiverAcc.Name) {
		acc := f.receiverAcc
		return f.receiverMock, &acc, nil
	}
	return nil, nil, fmt.Errorf("no mock client for account %q", account)
}

// trialFailSendClient fails the failOnCall-th send on a mock.
type trialFailSendClient struct {
	*mailclient.MockMailClient
	err        error
	calls      int
	failOnCall int
}

func (c *trialFailSendClient) SendEmail(raw []byte) error {
	c.calls++
	if c.calls == c.failOnCall {
		return c.err
	}
	return c.MockMailClient.SendEmail(raw)
}

func (f *sendAsTrialFixture) failSenderOnCall(call int, err error) *trialFailSendClient {
	wrapper := &trialFailSendClient{MockMailClient: f.senderMock, err: err, failOnCall: call}
	original := f.svc.ClientFor
	f.svc.ClientFor = func(config *cfg_g.Config, account string) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
		if strings.EqualFold(account, f.senderAcc.Name) {
			acc := f.senderAcc
			return wrapper, &acc, nil
		}
		return original(config, account)
	}
	return wrapper
}

// seedTrialReceived puts the received copy of a trial message on mock:
// in the inbox, with the Received header delivery adds.
func seedTrialReceived(mock *mailclient.MockMailClient, token, fromHeader, to string) {
	id := email.ID("recv-" + token)
	raw := "From: " + fromHeader + "\r\nTo: " + to + "\r\nSubject: feral send-as test " + token + "\r\n" +
		"Received: from mail.example by mx.example for <" + to + ">\r\n\r\ntest\r\n"
	mock.RawMessages[id] = []byte(raw)
	mock.SearchResults[""] = append(mock.SearchResults[""], id)
	mock.InboxIDs = append(mock.InboxIDs, id)
}

// seedTrialSent puts the sender's own copy on mock: no Received header,
// never in the inbox.
func seedTrialSent(mock *mailclient.MockMailClient, token, fromHeader, to string) {
	id := email.ID("sent-" + token)
	raw := "From: " + fromHeader + "\r\nTo: " + to + "\r\nSubject: feral send-as test " + token + "\r\n\r\ntest\r\n"
	mock.RawMessages[id] = []byte(raw)
	mock.SearchResults[""] = append(mock.SearchResults[""], id)
}

func (f *sendAsTrialFixture) seedBoth(token, fromHeader string) {
	seedTrialReceived(f.receiverMock, token, fromHeader, f.receiverAcc.GetSendAddress())
	seedTrialSent(f.senderMock, token, fromHeader, f.receiverAcc.GetSendAddress())
}

func (f *sendAsTrialFixture) recordedSendAs(t *testing.T, accountName string) []cfg_acc.SendAsAddress {
	t.Helper()
	fc, err := cfg_g.LoadConfigFile(f.dir + "/config.json")
	if err != nil {
		t.Fatal(err)
	}
	acc, err := cfg_g.Lookup(*fc.Accounts, accountName)
	if err != nil {
		t.Fatal(err)
	}
	return acc.SendAs
}

func (f *sendAsTrialFixture) freezeConfigMtime(t *testing.T) time.Time {
	t.Helper()
	return freezeConfigMtimeIn(t, f.dir)
}

func (f *sendAsTrialFixture) assertConfigUntouched(t *testing.T, before []byte, when time.Time) {
	t.Helper()
	assertConfigUntouchedIn(t, f.dir, before, when)
}

func trialTrashedIDs(mock *mailclient.MockMailClient) []string {
	var out []string
	for _, moved := range mock.MovedEmails {
		if !strings.Contains(strings.ToLower(moved.DestLabel), "trash") {
			continue
		}
		for _, id := range moved.MessageIDs {
			out = append(out, string(id))
		}
	}
	return out
}

func trialWant(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("output lacks %q:\n%s", want, text)
	}
}

func trialSentAs(t *testing.T, f *sendAsTrialFixture, want ...string) {
	t.Helper()
	joined := ""
	for _, raw := range f.senderMock.SentRawEmails {
		joined += string(raw) + "\n---\n"
	}
	for _, w := range want {
		trialWant(t, joined, w)
	}
}

func TestSendAsTrial_AllArriveIntactRecordsAndTrashes(t *testing.T) {
	f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
	f.seedBoth("tok0001", "Worker <me@example.com>")
	f.seedBoth("tok0002", "Alias <alias@example.com>")
	f.seedBoth("tok0003", "Second <second@example.com>")

	err := f.svc.Test(f.config, cli.SendAsTestOptions{To: "testbox", Wait: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.senderMock.SentRawEmails) != 3 {
		t.Fatalf("test sends = %d, want 3", len(f.senderMock.SentRawEmails))
	}
	trialSentAs(t, f,
		"From: Worker <me@example.com>", "To: testbox@example.com", "Subject: feral send-as test tok0001",
		"From: Alias <alias@example.com>", "Subject: feral send-as test tok0002",
		"From: Second <second@example.com>", "Subject: feral send-as test tok0003")
	out := f.out.String()
	for _, want := range []string{
		"  ok        me@example.com",
		"  ok        alias@example.com",
		"  ok        second@example.com",
		"3 of 3 arrived with From intact.",
		"Recorded the verified date for: alias@example.com, second@example.com",
	} {
		trialWant(t, out, want)
	}
	got := f.recordedSendAs(t, "work")
	if len(got) != 2 {
		t.Fatalf("recorded = %+v, want the two send-as entries (primary not added)", got)
	}
	for _, entry := range got {
		if entry.Verified != "2026-12-10T12:00:00Z" {
			t.Errorf("recorded %+v, want verified at the trial time", entry)
		}
	}
	if trashed := trialTrashedIDs(f.receiverMock); len(trashed) != 3 {
		t.Errorf("receiver trashed = %v, want its three copies", trashed)
	}
	if trashed := trialTrashedIDs(f.senderMock); len(trashed) != 3 {
		t.Errorf("sender trashed = %v, want its three Sent copies", trashed)
	}
	if len(f.receiverMock.MovedEmails) == 0 || len(f.senderMock.MovedEmails) == 0 {
		t.Error("expected MoveEmail calls on both accounts")
	}
}

func TestSendAsTrial_RewrittenFromReportedAndNotRecorded(t *testing.T) {
	f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
	f.seedBoth("tok0001", "Worker <me@example.com>")
	f.seedBoth("tok0002", "Worker <me@example.com>") // alias rewritten to the primary
	f.seedBoth("tok0003", "Second <second@example.com>")

	err := f.svc.Test(f.config, cli.SendAsTestOptions{To: "testbox", Wait: time.Minute})
	if err == nil || !strings.Contains(err.Error(), "send-as test: 1 of 3 address(es) failed") {
		t.Fatalf("err = %v, want a 1-of-3 failure", err)
	}
	out := f.out.String()
	trialWant(t, out, "  rewritten alias@example.com -> arrived as me@example.com")
	trialWant(t, out, "2 of 3 arrived with From intact.")
	got := f.recordedSendAs(t, "work")
	if len(got) != 2 || got[0].Verified != "2026-01-01T00:00:00Z" {
		t.Errorf("recorded = %+v, want alias unrecorded (old date kept)", got)
	}
	if got[1].Verified != "2026-12-10T12:00:00Z" {
		t.Errorf("recorded = %+v, want second verified at the trial time", got)
	}
}

func TestSendAsTrial_MissingAfterWaitWithFakeSleep(t *testing.T) {
	f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
	seedTrialReceived(f.receiverMock, "tok0001", "Worker <me@example.com>", "testbox@example.com")
	seedTrialReceived(f.receiverMock, "tok0003", "Second <second@example.com>", "testbox@example.com")
	seedTrialSent(f.senderMock, "tok0001", "Worker <me@example.com>", "testbox@example.com")
	seedTrialSent(f.senderMock, "tok0002", "Alias <alias@example.com>", "testbox@example.com")
	seedTrialSent(f.senderMock, "tok0003", "Second <second@example.com>", "testbox@example.com")

	err := f.svc.Test(f.config, cli.SendAsTestOptions{To: "testbox", Wait: 2500 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "1 of 3 address(es) failed") {
		t.Fatalf("err = %v, want a 1-of-3 failure", err)
	}
	trialWant(t, f.out.String(), "  missing   alias@example.com (not in testbox's inbox after 2.5s; check its spam folder)")
	trialWant(t, f.out.String(), "2 of 3 arrived with From intact.")
	if want := []time.Duration{time.Second, time.Second, time.Second / 2}; !slices.Equal(f.sleeps, want) {
		t.Errorf("sleeps = %v, want %v: polls a second apart that end with the 2.5s wait", f.sleeps, want)
	}
	got := f.recordedSendAs(t, "work")
	if len(got) != 2 || got[0].Verified != "2026-01-01T00:00:00Z" || got[1].Verified != "2026-12-10T12:00:00Z" {
		t.Errorf("recorded = %+v, want only second verified at the trial time", got)
	}
}

func TestSendAsTrial_SendErrorMarksOneAddressAndContinues(t *testing.T) {
	f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
	f.failSenderOnCall(2, errors.New("smtp boom"))
	f.seedBoth("tok0001", "Worker <me@example.com>")
	f.seedBoth("tok0003", "Second <second@example.com>")

	err := f.svc.Test(f.config, cli.SendAsTestOptions{To: "testbox", Wait: time.Minute})
	if err == nil || !strings.Contains(err.Error(), "1 of 3 address(es) failed") {
		t.Fatalf("err = %v, want a 1-of-3 failure", err)
	}
	out := f.out.String()
	trialWant(t, out, "  not sent  alias@example.com: smtp boom")
	trialWant(t, out, "  ok        me@example.com")
	trialWant(t, out, "  ok        second@example.com")
	if len(f.senderMock.SentRawEmails) != 2 {
		t.Errorf("sends recorded = %d, want the two that were not refused", len(f.senderMock.SentRawEmails))
	}
	got := f.recordedSendAs(t, "work")
	if len(got) != 2 || got[0].Verified != "2026-01-01T00:00:00Z" {
		t.Errorf("recorded = %+v, want alias not recorded", got)
	}
}

func TestSendAsTrial_SendOutcomeUnknownStillPollsAndArrives(t *testing.T) {
	f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
	f.failSenderOnCall(1, fmt.Errorf("answered 500: %w", mailclient.ErrSendOutcomeUnknown))
	f.seedBoth("tok0001", "Worker <me@example.com>")

	err := f.svc.Test(f.config, cli.SendAsTestOptions{
		To: "testbox", Addresses: []string{"me@example.com"}, Wait: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	trialWant(t, f.out.String(), "  ok        me@example.com")
	trialWant(t, f.out.String(), "1 of 1 arrived with From intact.")
	if trashed := trialTrashedIDs(f.senderMock); len(trashed) != 1 || trashed[0] != "sent-tok0001" {
		t.Errorf("sender trashed = %v, want the possibly-sent copy cleaned up", trashed)
	}
}

func TestSendAsTrial_KeepLeavesCopies(t *testing.T) {
	f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
	f.seedBoth("tok0001", "Alias <alias@example.com>")

	err := f.svc.Test(f.config, cli.SendAsTestOptions{
		To: "testbox", Addresses: []string{"alias@example.com"}, Wait: time.Minute, Keep: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	trialWant(t, f.out.String(), "  ok        alias@example.com")
	if len(f.receiverMock.MovedEmails) != 0 {
		t.Errorf("receiver moves = %v, want none under --keep", f.receiverMock.MovedEmails)
	}
	if len(f.senderMock.MovedEmails) != 0 {
		t.Errorf("sender moves = %v, want none under --keep", f.senderMock.MovedEmails)
	}
}

func TestSendAsTrial_DryRunListsAndSendsNothing(t *testing.T) {
	f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
	before, err := os.ReadFile(f.dir + "/config.json")
	if err != nil {
		t.Fatal(err)
	}
	when := f.freezeConfigMtime(t)
	f.config.DryRun = true

	if err := f.svc.Test(f.config, cli.SendAsTestOptions{To: "testbox", Wait: time.Minute}); err != nil {
		t.Fatal(err)
	}
	out := f.out.String()
	for _, addr := range []string{"me@example.com", "alias@example.com", "second@example.com"} {
		trialWant(t, out, "Would send a test message from "+addr+" to testbox@example.com (testbox)")
	}
	if f.clientForCalls != 0 {
		t.Errorf("clients built = %d under --dry-run, want none", f.clientForCalls)
	}
	if len(f.senderMock.SentRawEmails) != 0 {
		t.Errorf("dry run sent %d message(s)", len(f.senderMock.SentRawEmails))
	}
	f.assertConfigUntouched(t, before, when)
}

func TestSendAsTrial_ReadOnlyRefusedBeforeSend(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(f *sendAsTrialFixture)
		want   string
	}{
		{"config read-only", func(f *sendAsTrialFixture) { f.config.ReadOnly = true }, "--read-only"},
		{"refusing client", func(f *sendAsTrialFixture) { f.senderMock.Cfg.ReadOnly = true }, "refuses changes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
			tc.mutate(f)
			err := f.svc.Test(f.config, cli.SendAsTestOptions{
				To: "testbox", Addresses: []string{"alias@example.com"}, Wait: time.Second,
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if len(f.senderMock.SentRawEmails) != 0 {
				t.Errorf("a refused trial sent %d message(s)", len(f.senderMock.SentRawEmails))
			}
		})
	}
}

func TestSendAsTrial_RefusalsBeforeAnySend(t *testing.T) {
	cases := []struct {
		name string
		opts cli.SendAsTestOptions
		want string
	}{
		{"missing to", cli.SendAsTestOptions{To: "", Wait: time.Second},
			"--to <account> is required: the account the test messages are sent to"},
		{"unknown to", cli.SendAsTestOptions{To: "nosuch", Wait: time.Second}, `account "nosuch" not found`},
		{"not a from address", cli.SendAsTestOptions{
			To: "testbox", Addresses: []string{"bogus@example.com"}, Wait: time.Second,
		}, "bogus@example.com is not a From address of work; see feral account send-as list"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
			err := f.svc.Test(f.config, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if len(f.senderMock.SentRawEmails) != 0 {
				t.Errorf("a refused trial sent %d message(s)", len(f.senderMock.SentRawEmails))
			}
			if f.clientForCalls != 0 {
				t.Errorf("clients built = %d for a refusal, want none", f.clientForCalls)
			}
		})
	}
}

func TestSendAsTrial_MboxSenderRefused(t *testing.T) {
	sender := trialSenderAccount()
	sender.Type = "mbox"
	sender.Path = "/tmp/work.mbox"
	f := sendAsTrialFixtureFor(t, sender, trialReceiverAccount())

	err := f.svc.Test(f.config, cli.SendAsTestOptions{To: "testbox", Wait: time.Second})
	if err == nil || !strings.Contains(err.Error(), "mbox") {
		t.Fatalf("err = %v, want an mbox refusal", err)
	}
	if f.clientForCalls != 0 || len(f.senderMock.SentRawEmails) != 0 {
		t.Error("an mbox sender built a client or sent mail")
	}
}

func TestSendAsTrial_SameAccountArrivesAndTrashesOnce(t *testing.T) {
	f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
	seedTrialReceived(f.senderMock, "tok0001", "Alias <alias@example.com>", "me@example.com")
	seedTrialSent(f.senderMock, "tok0001", "Alias <alias@example.com>", "me@example.com")

	err := f.svc.Test(f.config, cli.SendAsTestOptions{
		To: "work", Addresses: []string{"alias@example.com"}, Wait: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	trialWant(t, f.out.String(), "  ok        alias@example.com")
	if f.clientForCalls != 1 {
		t.Errorf("clients built = %d, want the sender client reused as the receiver", f.clientForCalls)
	}
	trashed := trialTrashedIDs(f.senderMock)
	if len(trashed) != 2 {
		t.Errorf("trashed = %v, want both copies trashed exactly once", trashed)
	}
	got := f.recordedSendAs(t, "work")
	if len(got) != 2 || got[0].Verified != "2026-12-10T12:00:00Z" {
		t.Errorf("recorded = %+v, want alias verified at the trial time", got)
	}
}

func TestSendAsTrial_SameAccountSentCopyAloneDoesNotArrive(t *testing.T) {
	f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
	seedTrialSent(f.senderMock, "tok0001", "Alias <alias@example.com>", "me@example.com")

	err := f.svc.Test(f.config, cli.SendAsTestOptions{
		To: "work", Addresses: []string{"alias@example.com"}, Wait: 2 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "1 of 1 address(es) failed") {
		t.Fatalf("err = %v, want a 1-of-1 failure", err)
	}
	trialWant(t, f.out.String(), "  missing   alias@example.com (not in work's inbox after 2s; check its spam folder)")
	trashed := trialTrashedIDs(f.senderMock)
	if len(trashed) != 1 || trashed[0] != "sent-tok0001" {
		t.Errorf("trashed = %v, want the Sent copy trashed once", trashed)
	}
	got := f.recordedSendAs(t, "work")
	if len(got) != 2 || got[0].Verified != "2026-01-01T00:00:00Z" {
		t.Errorf("recorded = %+v, want alias not recorded", got)
	}
}

func TestSendAsTrial_ExplicitAddressesLimitWhatIsSent(t *testing.T) {
	f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
	f.seedBoth("tok0001", "Second <second@example.com>")

	err := f.svc.Test(f.config, cli.SendAsTestOptions{
		To: "testbox", Addresses: []string{"SECOND@example.com"}, Wait: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.senderMock.SentRawEmails) != 1 {
		t.Fatalf("test sends = %d, want only the named address", len(f.senderMock.SentRawEmails))
	}
	trialSentAs(t, f, "From: Second <second@example.com>")
	trialWant(t, f.out.String(), "  ok        second@example.com")
	trialWant(t, f.out.String(), "1 of 1 arrived with From intact.")
	got := f.recordedSendAs(t, "work")
	if len(got) != 2 || got[0].Verified != "2026-01-01T00:00:00Z" || got[1].Verified != "2026-12-10T12:00:00Z" {
		t.Errorf("recorded = %+v, want only second verified at the trial time", got)
	}
}

func TestSendAsTrial_ReceiverRefusesCleanupWarnsAndSkips(t *testing.T) {
	f := sendAsTrialFixtureFor(t, trialSenderAccount(), trialReceiverAccount())
	f.seedBoth("tok0001", "Alias <alias@example.com>")
	f.receiverMock.Cfg.ReadOnly = true

	err := f.svc.Test(f.config, cli.SendAsTestOptions{
		To: "testbox", Addresses: []string{"alias@example.com"}, Wait: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	trialWant(t, f.out.String(), "  ok        alias@example.com")
	if len(f.receiverMock.MovedEmails) != 0 {
		t.Errorf("receiver moves = %v, want none from a refusing receiver", f.receiverMock.MovedEmails)
	}
	trialWant(t, f.rep.text(), "testbox refuses changes")
	if trashed := trialTrashedIDs(f.senderMock); len(trashed) != 1 {
		t.Errorf("sender trashed = %v, want its Sent copy still trashed", trashed)
	}
}
