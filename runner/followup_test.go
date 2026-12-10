package runner

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/followup"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

var followupNow = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

func followupFixture(t *testing.T) (*cfg_g.Config, *mailclient.MockMailClient, string) {
	t.Helper()
	root := t.TempDir()
	account := cachedir.ForAccount(root, "work")
	config := &cfg_g.Config{
		SelectedAccount: "work",
		AccountCache:    account,
		Accounts: []cfg_acc.AccountConfig{{
			Name: "work", Type: "gmail", Username: "me@example.com",
		}},
	}
	config.CacheRoot = root
	store := func(id email.ID, raw string) {
		if err := msg.Store(account, id, []byte(raw), followupNow); err != nil {
			t.Fatal(err)
		}
		if err := folderindex.Add(account, "Sent", id); err != nil {
			t.Fatal(err)
		}
	}
	store("mine-1", "Message-ID: <mine-1@example.com>\r\nDate: Fri, 20 Nov 2026 08:00:00 +0000\r\n"+
		"From: Me <me@example.com>\r\nTo: other@example.com\r\nSubject: Question\r\n\r\nbody\r\n")
	store("theirs-1", "Message-ID: <theirs-1@example.com>\r\nDate: Fri, 20 Nov 2026 08:00:00 +0000\r\n"+
		"From: Other <other@example.com>\r\nTo: me@example.com\r\nSubject: Hello\r\n\r\nbody\r\n")
	client := &mailclient.MockMailClient{Cfg: config, Labels: []string{"INBOX", "Sent"}}
	return config, client, root
}

// A reminder records on mail the user sent -- its Message-ID, subject
// and sent date taken from the cached message -- and refuses mail from
// anyone else, and an account that refuses changes.
func TestFollowupServiceRecord(t *testing.T) {
	config, client, root := followupFixture(t)
	svc := FollowupService{Now: func() time.Time { return followupNow }}
	due := followupNow.Add(72 * time.Hour)

	entry, err := svc.Record(config, client, string(email.ComputeShortID("mine-1")), due)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Account != "work" || entry.ID != "mine-1" || entry.MessageID != "<mine-1@example.com>" ||
		entry.Subject != "Question" || !entry.Sent.Equal(followupNow.Add(-time.Hour)) ||
		!entry.Due.Equal(due) || !entry.Created.Equal(followupNow) {
		t.Errorf("entry = %+v", entry)
	}
	listed, err := svc.List(config)
	if err != nil || len(listed) != 1 {
		t.Fatalf("List = %+v, %v", listed, err)
	}

	if _, err := svc.Record(config, client, "theirs-1", due); err == nil ||
		!strings.Contains(err.Error(), "only applies to sent mail") {
		t.Errorf("recording on received mail: err = %v; want a sent-mail refusal", err)
	}
	if got := loadFollowups(t, root); len(got) != 1 {
		t.Errorf("record = %+v; want only the sent one", got)
	}

	roCfg := *config
	roCfg.ReadOnly = true
	client.Cfg = &roCfg
	if _, err := svc.Record(config, client, "mine-1", due); err == nil ||
		!strings.Contains(err.Error(), "read-only") {
		t.Errorf("recording on a read-only account: err = %v; want a read-only refusal", err)
	}
}

func loadFollowups(t *testing.T, root string) []followup.Entry {
	t.Helper()
	f, err := followup.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return f.Entries
}

func TestFollowupServiceForget(t *testing.T) {
	config, client, root := followupFixture(t)
	svc := FollowupService{Now: func() time.Time { return followupNow }}
	due := followupNow.Add(time.Hour)
	if _, err := svc.Record(config, client, "mine-1", due); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Forget(config, []string{"nosuch"}); err == nil ||
		!strings.Contains(err.Error(), "no follow-up reminder") {
		t.Errorf("forgetting an unknown ref: err = %v", err)
	}
	forgotten, err := svc.Forget(config, []string{string(email.ComputeShortID("mine-1"))})
	if err != nil || len(forgotten) != 1 {
		t.Fatalf("Forget = %+v, %v", forgotten, err)
	}
	if got := loadFollowups(t, root); len(got) != 0 {
		t.Errorf("record = %+v; want empty", got)
	}
}

// The watcher's checker surfaces through the service's factory seam: an
// unanswered due reminder comes back newly surfaced exactly once.
func TestFollowupServiceChecker(t *testing.T) {
	config, client, root := followupFixture(t)
	svc := FollowupService{Rep: report.Discard(),
		Now: func() time.Time { return followupNow },
		ClientFor: func(cfg_acc.AccountConfig, *cfg_g.Config) (followup.CheckClient, error) {
			return client, nil
		}}
	if _, err := svc.Record(config, client, "mine-1", followupNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	checker := svc.checker(config, "")
	ctx := context.Background()
	surfaced, err := checker.Due(ctx, followupNow.Add(2*time.Hour))
	if err != nil || len(surfaced) != 1 {
		t.Fatalf("Due = %+v, %v", surfaced, err)
	}
	surfaced, err = checker.Due(ctx, followupNow.Add(3*time.Hour))
	if err != nil || len(surfaced) != 0 {
		t.Fatalf("second Due = %+v, %v; want none surfaced again", surfaced, err)
	}
	if got := loadFollowups(t, root); len(got) != 1 || !got[0].Surfaced {
		t.Errorf("record = %+v; want the entry kept, flagged", got)
	}
}
