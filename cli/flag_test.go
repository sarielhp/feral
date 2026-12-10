package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// flagSession is a session over one writable account, "work", whose
// cache holds two messages, with the production client stack
// (Checking over the mock backend) behind it.
func flagSession(t *testing.T) (*Session, *bytes.Buffer, *mailclient.MockMailClient, cachedir.Account) {
	t.Helper()
	dir := t.TempDir()
	config := &cfg_g.Config{
		Paths:    cfg_g.Paths{ConfigDir: dir, CacheRoot: dir},
		Accounts: []cfg_acc.AccountConfig{{Name: "work", Type: "jmap"}},
	}
	config.SelectedAccount = "work"
	acct := config.AccountCacheFor(config.Accounts[0])
	raw := []byte("From: a@example.com\r\nSubject: hi\r\n\r\nbody\r\n")
	for _, id := range []email.ID{"flagmsg1", "flagmsg2"} {
		if err := msg.Store(acct, id, raw, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := folderindex.ReplaceAll(acct, "INBOX", []email.ID{"flagmsg1", "flagmsg2"}); err != nil {
		t.Fatal(err)
	}
	mockCfg := *config
	mockCfg.AccountCache = acct
	mock := &mailclient.MockMailClient{Cfg: &mockCfg, InboxFolderVal: "INBOX"}
	var out bytes.Buffer
	session := &Session{Config: config, Out: &out}
	session.Deps = Deps{Clients: stubClients{
		ForSelectedFn: func(*cfg_g.Config) (mailclient.MailClient, error) {
			return mailclient.NewCheckingMailClient(mock, "work", &cache.NoOpCacheStore{}), nil
		},
	}}
	return session, &out, mock, acct
}

func cachedFlagged(t *testing.T, acct cachedir.Account, id email.ID) bool {
	t.Helper()
	info, err := msg.GetInfo(acct, id)
	if err != nil {
		return false
	}
	return info.Flagged
}

func TestMsgFlagUnflagByIDs(t *testing.T) {
	session, out, mock, acct := flagSession(t)

	if err := setFlaggedByIDs(session, []string{"flagmsg1", "flagmsg2"}, true); err != nil {
		t.Fatalf("msg flag: %v", err)
	}
	if len(mock.FlaggedIDs) != 2 {
		t.Errorf("flagged backend ids = %v, want both", mock.FlaggedIDs)
	}
	if !strings.Contains(out.String(), "Flagged 2 message(s)") {
		t.Errorf("output = %q, want the count flagged", out.String())
	}
	if !cachedFlagged(t, acct, "flagmsg1") || !cachedFlagged(t, acct, "flagmsg2") {
		t.Error("the cache did not record the accepted flags")
	}

	out.Reset()
	if err := setFlaggedByIDs(session, []string{"flagmsg1"}, false); err != nil {
		t.Fatalf("msg unflag: %v", err)
	}
	if len(mock.UnflaggedIDs) != 1 || mock.UnflaggedIDs[0] != "flagmsg1" {
		t.Errorf("unflagged backend ids = %v, want [flagmsg1]", mock.UnflaggedIDs)
	}
	if cachedFlagged(t, acct, "flagmsg1") {
		t.Error("the cache still records flagmsg1 flagged")
	}
}

// A partial refusal flags the rest, says so for both halves, and an
// unknown ID flags nothing at all: every reference resolves first.
func TestMsgFlagPartialAndUnknownID(t *testing.T) {
	session, out, mock, acct := flagSession(t)
	mock.FailOnMessage = map[email.ID]error{"flagmsg2": errors.New("refused")}

	err := setFlaggedByIDs(session, []string{"flagmsg1", "flagmsg2"}, true)
	if err == nil || !strings.Contains(err.Error(), "not flagged") {
		t.Fatalf("partial flag = %v, want a not-flagged refusal", err)
	}
	if !strings.Contains(out.String(), "Flagged 1 message(s)") {
		t.Errorf("output = %q, want the one accepted count", out.String())
	}
	if !cachedFlagged(t, acct, "flagmsg1") || cachedFlagged(t, acct, "flagmsg2") {
		t.Error("cache recorded the refused flag or lost the accepted one")
	}

	calls := mock.SetFlaggedCalls
	if err := setFlaggedByIDs(session, []string{"flagmsg1", "nosuchid"}, true); err == nil {
		t.Fatal("an unknown ID returned nil")
	}
	if mock.SetFlaggedCalls != calls {
		t.Errorf("an unknown ID still reached the server (%d calls)", mock.SetFlaggedCalls-calls)
	}
}

func TestMsgFlagRefusedReadOnlyAndDryRun(t *testing.T) {
	session, _, mock, _ := flagSession(t)
	session.Config.ReadOnly = true
	if err := setFlaggedByIDs(session, []string{"flagmsg1"}, true); err == nil || !strings.Contains(err.Error(), "--read-only") {
		t.Fatalf("flag under --read-only = %v, want a refusal", err)
	}
	session.Config.ReadOnly, session.Config.DryRun = false, true
	if err := setFlaggedByIDs(session, []string{"flagmsg1"}, false); err == nil || !strings.Contains(err.Error(), "--dry-run") {
		t.Fatalf("unflag under --dry-run = %v, want a refusal", err)
	}
	if mock.SetFlaggedCalls != 0 {
		t.Errorf("a refused flag reached the server %d time(s)", mock.SetFlaggedCalls)
	}
}

// A read-only account refuses through mailclient.Refuses before any
// ID is resolved, naming the account.
func TestMsgFlagRefusedReadOnlyAccount(t *testing.T) {
	session, _, mock, acct := flagSession(t)
	mock.Cfg.AccountCache = acct
	session.Deps = Deps{Clients: stubClients{
		ForSelectedFn: func(*cfg_g.Config) (mailclient.MailClient, error) {
			return mailclient.NewCheckingMailClient(
				mailclient.NewReadOnlyMailClient(mock, "work"), "work", &cache.NoOpCacheStore{}), nil
		},
	}}
	err := setFlaggedByIDs(session, []string{"flagmsg1"}, true)
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("flag on a read-only account = %v, want a refusal", err)
	}
	if mock.SetFlaggedCalls != 0 {
		t.Errorf("a read-only account's backend was asked %d time(s)", mock.SetFlaggedCalls)
	}
}
