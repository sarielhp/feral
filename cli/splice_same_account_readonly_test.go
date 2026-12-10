package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// A cross-account splice --move out of a read-only source refuses
// before uploading anything (transfer.RefuseReadOnlySource in
// moveCrossAccount). The same-account move must be honest the same way:
// the read-only decorator only simulates EnsureLabelExists and MoveEmail,
// both return nil, so reportMoved must not announce an "(atomic server
// move)" that never happened.
func TestSpliceMoveSameAccountReadOnlyReportsWouldMove(t *testing.T) {
	dir := t.TempDir()
	fixedDate := time.Date(2026, 9, 2, 10, 0, 0, 0, time.UTC)
	eml := "Message-ID: <msg-1@test.com>\nDate: Wed, 02 Sep 2026 10:00:00 +0000\nFrom: user@test.com\nSubject: Item 1\n\nContent"
	if err := msg.Store(cachedir.At(dir), email.ID("msg001"), []byte(eml), fixedDate); err != nil {
		t.Fatalf("msg.Store: %v", err)
	}

	acctCfg := &cfg_g.Config{ReadOnly: true, SelectedAccount: "acc1", AccountCache: cachedir.At(dir), Paths: cfg_g.Paths{CacheRoot: dir}}
	mock := &mailclient.MockMailClient{Cfg: acctCfg, Labels: []string{"received"}}
	// The production stack for a read-only account: Checking(ReadOnly(backend)).
	client := mailclient.NewCheckingMailClient(mailclient.NewReadOnlyMailClient(mock, "acc1"), "acc1", &cache.NoOpCacheStore{})

	var out, errBuf bytes.Buffer
	// No global --read-only/--dry-run on the session: only the account refuses.
	session := &Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir}}, Out: &out, Err: &errBuf}
	plan := &splicePlan{
		session: session, src: client, dest: client,
		source: label.FromServer("received"), destBase: "received", yearSuffix: true,
	}

	touched, err := plan.moveSameAccount([]email.ID{"msg001"})
	_ = touched
	if strings.Contains(out.String(), "(atomic server move)") {
		t.Errorf("same-account splice --move on a read-only account reported an atomic server move that was only simulated (err=%v):\n%s", err, out.String())
	}
	if err == nil && !strings.Contains(strings.ToLower(out.String()), "would") {
		t.Errorf("same-account splice --move on a read-only account neither refused nor reported what it would do (err=%v):\n%s%s", err, out.String(), errBuf.String())
	}
	if len(mock.MovedEmails) != 0 {
		t.Fatalf("setup: backend MoveEmail was reached %d time(s); want the decorator to simulate it", len(mock.MovedEmails))
	}
}
