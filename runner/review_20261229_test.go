package runner

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/mailops"
	"github.com/sarielhp/feral/outbox"
	"github.com/sarielhp/feral/report"
)

func TestReviewDec29Alias(t *testing.T) {
	book := contacts.NewBook()
	if _, _, err := contacts.SetAlias(book, "first@example.org", "Alex", "", "one"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := contacts.SetAlias(book, "second@example.org", "", "", "alex"); err != nil {
		t.Fatal(err)
	}
	got := resolveSingleRecipient(book, "alex")
	if len(got) != 1 || !strings.Contains(got[0], "second@example.org") {
		t.Fatalf("alias of second resolved to %v", got)
	}
}

func TestReviewDec29RemovedSender(t *testing.T) {
	root := t.TempDir()
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: root, ConfigDir: t.TempDir()}, Accounts: []cfg_acc.AccountConfig{{Name: "personal", Type: "gmail", Username: "p@example.org"}}}
	if _, err := outbox.Enqueue(outbox.Dir(root), "gmail", []string{"a@example.org"}, "test", []byte("To: a@example.org\r\n\r\ntest")); err != nil {
		t.Fatal(err)
	}
	mock := &mailclient.MockMailClient{}
	svc := OutboxService{SendClient: func(c *cfg_g.Config, name string, _ report.Reporter) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
		a, err := mailops.ResolveSendAccount(c, name)
		return mock, a, err
	}}
	results, err := svc.Flush(cfg)
	if len(mock.SentRawEmails) != 0 {
		t.Fatalf("missing gmail dispatched to mock: results=%+v, err=%v", results, err)
	}
}

func TestReviewDec29HeaderBoundary(t *testing.T) {
	raw := []byte("Subject: test\n\nbody\r\n\r\nrest")
	if headers := string(extractHeadersOnly(raw)); strings.Contains(headers, "body") {
		t.Fatalf("included the body: %q", headers)
	}
	if _, err := extractPipePayload(raw, cli.PipeOptions{BodyOnly: true, HeadersOnly: true}); err == nil {
		t.Fatal("conflicting pipe options were accepted")
	}
}

func TestReviewDec29AmbiguousAddress(t *testing.T) {
	book := contacts.NewBook()
	book.Contacts = []contacts.Contact{
		{Name: "Alex", Emails: []string{"one@example.org"}},
		{Name: "Alex", Emails: []string{"two@example.org"}},
	}
	recipients := resolveSingleRecipient(book, "alex")
	if checkRecipients(recipients) == nil || checkRecipients(nil, recipients) == nil || checkRecipients(nil, nil, recipients) == nil {
		t.Fatal("ambiguous recipient accepted")
	}
	book.Contacts[0].Aliases = []string{"alex"}
	got := resolveSingleRecipient(book, "alex")
	if len(got) != 1 || !strings.Contains(got[0], "one@example.org") {
		t.Fatalf("alias lost priority: %v", got)
	}
}

func TestReviewDec29ReusedAccountRequiresRetry(t *testing.T) {
	root := t.TempDir()
	acc := cfg_acc.AccountConfig{Name: "work", Type: "jmap", Username: "a@example.org"}
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: root, ConfigDir: t.TempDir()}, Accounts: []cfg_acc.AccountConfig{acc}}
	dir := outbox.Dir(root)
	item, err := outbox.EnqueueEntry(dir, outbox.Entry{Account: acc.Name, Sender: outbox.SenderFor(acc)}, []byte("Subject: example\r\n\r\nbody"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Accounts[0].Username = "b@example.org"
	mock := &mailclient.MockMailClient{}
	svc := OutboxService{Rep: report.Discard(), SendClient: func(*cfg_g.Config, string, report.Reporter) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
		return mock, &cfg.Accounts[0], nil
	}}
	results, err := svc.Flush(cfg)
	if err != nil || len(results) != 1 || !results[0].Held || len(mock.SentRawEmails) != 0 {
		t.Fatalf("reused account: %+v, %v", results, err)
	}
	if releaseErr := svc.Release(cfg, item.ID); releaseErr != nil {
		t.Fatal(releaseErr)
	}
	if _, renameErr := outbox.Relabel(dir, "work", "office"); renameErr != nil {
		t.Fatal(renameErr)
	}
	cfg.Accounts[0].Name = "office"
	results, err = svc.Flush(cfg)
	if err != nil || len(results) != 1 || !results[0].Success || len(mock.SentRawEmails) != 1 {
		t.Fatalf("explicit retry after rename: %+v, %v", results, err)
	}
}
