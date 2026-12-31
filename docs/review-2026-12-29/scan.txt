package scan

import (
	"io"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

func TestReviewDec29BlacklistMove(t *testing.T) {
	cfg := &cfg_g.Config{AccountCache: cachedir.At(t.TempDir())}
	cfg.SpamLearn = "Learn"
	m := &mailclient.MockMailClient{Cfg: cfg, Labels: []string{"Receipts", "Spam", "Learn"}, DownloadedIDs: map[string][]email.ID{"Receipts": {"m"}}}
	if err := msg.Store(cfg.AccountCache, "m", []byte("From: test@example.org\nSubject: test\n\nbody"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := msg.SetEvidence(cfg.AccountCache, "m", msg.Evidence{Checks: msg.CheckBlacklist, Stamp: Stamp(cfg)}); err != nil {
		t.Fatal(err)
	}
	n, _, err := Perform(io.Discard, Options{MoveSpam: true}, report.Discard(), m, cfg, "Receipts")
	if err != nil {
		t.Fatal(err)
	}
	if n > 1 || m.ReportSpamCalls+len(m.MovedEmails) > 1 {
		t.Fatalf("one message, reported moved %d, report spam calls %d, moves %v", n, m.ReportSpamCalls, m.MovedEmails)
	}
}
