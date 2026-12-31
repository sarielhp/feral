package scan

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sarielhp/feral/bogofiltertest"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/report"
)

// A filter that knows only spam calls whatever shares a word with it spam:
// marking a first message flagged the rest of the inbox. Until it has seen good
// mail too it has no say, the other checks keep theirs, and what an earlier
// scan said of a message is taken back.
func TestFilterThatKnowsOnlySpamHasNoSay(t *testing.T) {
	bogofiltertest.Install(t, "#!/bin/sh\nwhile read -r _; do :; done\necho 'X-Bogosity: Spam, tests=bogofilter, spamicity=0.990000'\n")
	db := t.TempDir()
	t.Setenv("BOGOFILTER_DIR", db)
	counts := func(line string, age time.Duration) {
		t.Helper()
		script := "#!/bin/sh\necho '                      spam   good'\necho '" + line + "'\n"
		if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "bogoutil"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		words := filepath.Join(db, "wordlist.db")
		if err := os.WriteFile(words, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		when := time.Now().Add(-age)
		if err := os.Chtimes(words, when, when); err != nil {
			t.Fatal(err)
		}
	}
	acct := cachedir.At(t.TempDir())
	cfg := &cfg_g.Config{AccountCache: acct, Policy: cfg_g.Policy{AllowedLanguages: []string{"english", "hebrew"}}}
	for id, subject := range map[email.ID]string{"m1": "Hello", "ad": "פרסומת"} {
		if err := msg.Store(acct, id, []byte("From: a@example.com\r\nSubject: "+subject+"\r\n\r\nHi.\r\n"), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	var oneSidedStamp uint32
	for _, step := range []struct {
		counts string
		m1     bool
	}{{".MSG_COUNT 5 7", true}, {".MSG_COUNT 1 0", false}, {".MSG_COUNT 0 0", false}, {".MSG_COUNT 1 1", true}} {
		counts(step.counts, time.Duration(len(step.counts))*time.Minute+time.Duration(step.counts[11]+step.counts[13])*time.Hour)
		// More of the same kind of mail changes no verdict, so it re-scans nothing.
		if stamp := Stamp(cfg); !step.m1 {
			if oneSidedStamp != 0 && stamp != oneSidedStamp {
				t.Errorf("%s: the stamp changed while the filter had no say", step.counts)
			}
			oneSidedStamp = stamp
		}
		if _, _, _, err := Emails(report.Discard(), []email.ID{"m1", "ad"}, cfg, ""); err != nil {
			t.Fatalf("%s: %v", step.counts, err)
		}
		for id, want := range map[email.ID]bool{"m1": step.m1, "ad": true} {
			if info, err := msg.GetInfo(acct, id); err != nil || info.IsSpam() != want {
				t.Errorf("%s: %s is spam = %v (%v), want %v; evidence %+v", step.counts, id, info.IsSpam(), err, want, info.Evidence)
			}
		}
	}
}
