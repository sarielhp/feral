package spam

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/bogofiltertest"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

// reviewBogofilterLog is a fixed-verdict bogofilter's record of the flags it was called with.
type reviewBogofilterLog string

func (h reviewBogofilterLog) Count(t *testing.T, flag string) int {
	t.Helper()
	data, err := os.ReadFile(string(h))
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range strings.Split(string(data), "\n") {
		if line == flag {
			n++
		}
	}
	return n
}

// reviewBogofilter answers every classification with verdict and logs flags.
func reviewBogofilter(t *testing.T, verdict string) reviewBogofilterLog {
	t.Helper()
	log := filepath.Join(t.TempDir(), "calls")
	bogofiltertest.Install(t, "#!/bin/sh\nwhile read -r _; do :; done\necho \"$1\" >> '"+log+"'\n"+
		"echo 'X-Bogosity: "+verdict+"'\nexit 0\n")
	return reviewBogofilterLog(log)
}

func reviewSpamClient(t *testing.T, folder string, id email.ID) *mailclient.MockMailClient {
	t.Helper()
	root := t.TempDir()
	account := cachedir.ForAccount(root, "acc")
	cfg := &cfg_g.Config{SelectedAccount: "acc"}
	cfg.CacheRoot = root
	cfg.ConfigDir = t.TempDir()
	cfg.SpamFolder = "Spam"
	cfg.AccountCache = account
	raw := []byte("From: Sender <sender@example.com>\r\nSubject: Hello\r\n\r\nbody words here\r\n")
	if err := msg.Store(account, id, raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.Add(account, folder, id); err != nil {
		t.Fatal(err)
	}
	return &mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"}
}

func TestUIReview2_UnsureIsNotSpam(t *testing.T) {
	reviewBogofilter(t, "Unsure, tests=bogofilter, spamicity=0.520000")
	_, isSpam, err := CheckSpamScore([]byte("Subject: x\r\n\r\ny\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if isSpam {
		t.Error("Unsure 0.52 counted as spam")
	}
}

func TestUIReview2_UnspamMovesWhenClassifierStillSaysSpam(t *testing.T) {
	l := reviewBogofilter(t, "Spam, tests=bogofilter, spamicity=0.999000")
	c := reviewSpamClient(t, "Spam", "m1")
	if err := UnspamByID(report.Discard(), c, c.Cfg, "m1"); err != nil {
		t.Fatalf("UnspamByID: %v", err)
	}
	if len(c.MovedToInbox) != 1 {
		t.Errorf("moved to inbox %v, want m1", c.MovedToInbox)
	}
	if n := l.Count(t, "-n") + l.Count(t, "-Sn"); n > 1 {
		t.Errorf("ham trainings = %d, want at most 1", n)
	}
	if info, _ := msg.GetInfo(c.Cfg.AccountCache, "m1"); info.Override != msg.OverrideHam {
		t.Errorf("override = %v, want ham", info.Override)
	}
}

func TestUIReview2_MarkSpamWhenClassifierStillSaysHam(t *testing.T) {
	l := reviewBogofilter(t, "Unsure, tests=bogofilter, spamicity=0.520000")
	c := reviewSpamClient(t, "INBOX", "m2")
	tr, err := MarkByIDTrained(report.Discard(), c, c.Cfg, "m2")
	if err != nil {
		t.Fatalf("MarkByIDTrained: %v", err)
	}
	if tr.Registered != 1 || l.Count(t, "-s") != 1 {
		t.Errorf("registered %d (bogofilter saw %d -s), want exactly 1", tr.Registered, l.Count(t, "-s"))
	}
}
