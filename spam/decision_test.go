package spam

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
	"github.com/sarielhp/feral/train"
)

// recordingBogofilter is a fake bogofilter that answers -v with one fixed
// verdict line, exits with trainingExit for every training flag, and logs
// every flag it was called with.
type recordingBogofilter struct {
	log string
}

func installVerdictBogofilter(t *testing.T, verdict string, trainingExit int) *recordingBogofilter {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := "#!/bin/sh\nwhile read -r _; do :; done\n" +
		"printf '%s\\n' \"$1\" >> '" + log + "'\n" +
		"case \"$1\" in\n" +
		"-v) printf '%s\\n' '" + verdict + "' ;;\n" +
		"-s|-n|-S|-Sn) exit " + strconv.Itoa(trainingExit) + " ;;\n" +
		"esac\nexit 0\n"
	bogofiltertest.Install(t, script)
	return &recordingBogofilter{log: log}
}

func (b *recordingBogofilter) Count(t *testing.T, flag string) int {
	t.Helper()
	data, err := os.ReadFile(b.log)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if line == flag {
			n++
		}
	}
	return n
}

// CheckSpamScore reads bogofilter's own verdict token: only "Spam" is spam;
// "Unsure" (0.52) and "Ham" are not.
func TestCheckSpamScoreVerdictToken(t *testing.T) {
	cases := []struct {
		name   string
		output string
		isSpam bool
	}{
		{"unsure at 0.52", "X-Bogosity: Unsure, tests=bogofilter, spamicity=0.520000", false},
		{"ham at 0.01", "X-Bogosity: Ham, tests=bogofilter, spamicity=0.010000", false},
		{"ham at 0.99", "X-Bogosity: Ham, tests=bogofilter, spamicity=0.990000", false},
		{"spam at 0.99", "X-Bogosity: Spam, tests=bogofilter, spamicity=0.990000", true},
		{"spam at 0.10", "X-Bogosity: Spam, tests=bogofilter, spamicity=0.100000", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installVerdictBogofilter(t, tc.output, 0)
			_, isSpam, err := CheckSpamScore([]byte("Subject: x\r\n\r\ny"))
			if err != nil {
				t.Fatalf("CheckSpamScore: %v", err)
			}
			if isSpam != tc.isSpam {
				t.Errorf("isSpam = %v, want %v", isSpam, tc.isSpam)
			}
		})
	}
}

// A classifier that keeps calling a message Unsure or Ham no longer loops:
// the mark registers it once with -s and records the spam override anyway.
func TestMarkSpamRegistersOnceWhenClassifierDisagrees(t *testing.T) {
	for _, verdict := range []string{
		"X-Bogosity: Unsure, tests=bogofilter, spamicity=0.520000",
		"X-Bogosity: Ham, tests=bogofilter, spamicity=0.010000",
	} {
		t.Run(verdict, func(t *testing.T) {
			filter := installVerdictBogofilter(t, verdict, 0)
			acct := cachedir.At(filepath.Join(t.TempDir(), "acct"))
			id := email.ID("m1")
			raw := []byte("From: s@example.com\r\nSubject: offer\r\n\r\nbuy\r\n")
			if err := msg.Store(acct, id, raw, time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := folderindex.ReplaceAll(acct, "Spam", []email.ID{id}); err != nil {
				t.Fatal(err)
			}
			cfg := &cfg_g.Config{AccountCache: acct, Policy: cfg_g.Policy{SpamFolder: "Spam"}}
			cfg.ConfigDir = t.TempDir()
			client := &mailclient.MockMailClient{Cfg: cfg}

			trained, err := MarkByIDTrained(report.Discard(), client, cfg, string(id))
			if err != nil {
				t.Fatalf("MarkByIDTrained: %v", err)
			}
			if trained.Registered != 1 {
				t.Errorf("Registered = %d, want 1", trained.Registered)
			}
			if got := filter.Count(t, "-s"); got != 1 {
				t.Errorf("-s runs = %d, want exactly 1", got)
			}
			if got := filter.Count(t, "-v"); got != 0 {
				t.Errorf("classification runs = %d, want none", got)
			}
			info, err := msg.GetInfo(acct, id)
			if err != nil {
				t.Fatal(err)
			}
			if info.Override != msg.OverrideSpam {
				t.Errorf("override = %v, want spam", info.Override)
			}
		})
	}
}

// A training failure is a warning, never an error that stops the spam
// override or the move.
func TestMarkSpamSurvivesTrainingFailure(t *testing.T) {
	filter := installVerdictBogofilter(t, "X-Bogosity: Unsure, tests=bogofilter, spamicity=0.520000", 1)
	acct := cachedir.At(filepath.Join(t.TempDir(), "acct"))
	id := email.ID("m1")
	raw := []byte("From: s@example.com\r\nSubject: offer\r\n\r\nbuy\r\n")
	if err := msg.Store(acct, id, raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{AccountCache: acct, Policy: cfg_g.Policy{SpamFolder: "Spam"}}
	cfg.ConfigDir = t.TempDir()
	client := &mailclient.MockMailClient{Cfg: cfg}

	if _, err := ClassifyAsSpam(report.Discard(), client, cfg, string(id)); err != nil {
		t.Fatalf("ClassifyAsSpam returned error on training failure: %v", err)
	}
	if got := filter.Count(t, "-s"); got != 1 {
		t.Errorf("-s runs = %d, want exactly 1", got)
	}
	info, err := msg.GetInfo(acct, id)
	if err != nil {
		t.Fatal(err)
	}
	if info.Override != msg.OverrideSpam {
		t.Errorf("override = %v, want spam after training failure", info.Override)
	}
}

// A classifier that keeps calling a message Spam no longer loops: unspamming
// trains once (-Sn when the message is recorded spam-trained, else -n) and
// always sets the ham override and moves it back.
func TestUnspamAlwaysMovesWhenClassifierKeepsSayingSpam(t *testing.T) {
	cases := []struct {
		name     string
		recorded string
		wantFlag string
		other    string
	}{
		{"message ledger records spam training", "message", "-Sn", "-n"},
		{"account ledger records spam training", "uid", "-Sn", "-n"},
		{"not recorded as spam-trained", "none", "-n", "-Sn"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			filter := installVerdictBogofilter(t, "X-Bogosity: Spam, tests=bogofilter, spamicity=0.990000", 0)
			acct := cachedir.At(filepath.Join(t.TempDir(), "acct"))
			id := email.ID("m1")
			raw := []byte("From: s@example.com\r\nSubject: offer\r\n\r\nbuy\r\n")
			if err := msg.Store(acct, id, raw, time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := folderindex.ReplaceAll(acct, "Spam", []email.ID{id}); err != nil {
				t.Fatal(err)
			}
			cfg := &cfg_g.Config{AccountCache: acct, Policy: cfg_g.Policy{SpamFolder: "Spam"}}
			cfg.ConfigDir = t.TempDir()
			switch tc.recorded {
			case "message":
				if _, err := train.OpenOrEmpty(train.MessageIDPath(cfg.ConfigDir)).Add(string(id)); err != nil {
					t.Fatal(err)
				}
			case "uid":
				if _, err := train.OpenOrEmpty(train.SpamUIDPath(acct)).Add(string(id)); err != nil {
					t.Fatal(err)
				}
			}
			client := &mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"}

			if err := UnspamByID(report.Discard(), client, cfg, string(id)); err != nil {
				t.Fatalf("UnspamByID: %v", err)
			}
			if got := filter.Count(t, tc.wantFlag); got != 1 {
				t.Errorf("%s runs = %d, want exactly 1", tc.wantFlag, got)
			}
			if got := filter.Count(t, tc.other); got != 0 {
				t.Errorf("%s runs = %d, want 0", tc.other, got)
			}
			if got := filter.Count(t, "-v"); got != 0 {
				t.Errorf("classification runs = %d, want none", got)
			}
			info, err := msg.GetInfo(acct, id)
			if err != nil {
				t.Fatal(err)
			}
			if info.Override != msg.OverrideHam {
				t.Errorf("override = %v, want ham", info.Override)
			}
			if !slices.Contains(client.MovedToInbox, id) {
				t.Errorf("message was not moved to inbox: %v", client.MovedToInbox)
			}
			for name, path := range map[string]string{
				"message": train.MessageIDPath(cfg.ConfigDir),
				"uid":     train.SpamUIDPath(acct),
			} {
				if train.OpenOrEmpty(path).Has(string(id)) {
					t.Errorf("%s ledger still records %s as spam-trained", name, id)
				}
			}
		})
	}
}

// Training failure does not stop the unspam move or the override either.
func TestUnspamMovesWhenTrainingFails(t *testing.T) {
	filter := installVerdictBogofilter(t, "X-Bogosity: Spam, tests=bogofilter, spamicity=0.990000", 1)
	acct := cachedir.At(filepath.Join(t.TempDir(), "acct"))
	id := email.ID("m1")
	raw := []byte("From: s@example.com\r\nSubject: offer\r\n\r\nbuy\r\n")
	if err := msg.Store(acct, id, raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acct, "Spam", []email.ID{id}); err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{AccountCache: acct, Policy: cfg_g.Policy{SpamFolder: "Spam"}}
	cfg.ConfigDir = t.TempDir()
	client := &mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"}

	if err := UnspamByID(report.Discard(), client, cfg, string(id)); err != nil {
		t.Fatalf("UnspamByID returned error on training failure: %v", err)
	}
	if got := filter.Count(t, "-n"); got != 1 {
		t.Errorf("-n runs = %d, want exactly 1", got)
	}
	info, err := msg.GetInfo(acct, id)
	if err != nil {
		t.Fatal(err)
	}
	if info.Override != msg.OverrideHam {
		t.Errorf("override = %v, want ham after training failure", info.Override)
	}
	if !slices.Contains(client.MovedToInbox, id) {
		t.Errorf("message was not moved to inbox: %v", client.MovedToInbox)
	}
}
