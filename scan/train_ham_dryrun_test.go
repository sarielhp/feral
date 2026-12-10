package scan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/bogofiltertest"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/report"
)

// --dry-run promises no writes at all: the explicit ham-learning commands
// report instead of acting under it. The whitelist path in judge trains
// bogofilter ham (bogofilter -n, writing the wordlist database -- not a
// re-derivable cache fact) through TrainHamLocally, which discards its
// config and gates on nothing. The mail-client decorator cannot see this
// exec at all, so a dry-run scan of a whitelisted sender still learns.
func TestTrainHamDryRunDoesNotLearn(t *testing.T) {
	// A recording fake bogofilter. printf, not echo, so the "-n" flag is
	// written literally instead of being read as echo's own -n option.
	logPath := filepath.Join(t.TempDir(), "calls")
	bogofiltertest.Install(t, "#!/bin/sh\nwhile read -r _; do :; done\n"+
		"printf '%s\\n' \"$1\" >> '"+logPath+"'\n"+
		"exit 0\n")

	account := cachedir.At(filepath.Join(t.TempDir(), "acct"))
	raw := []byte("Date: Mon, 2 Jan 2026 15:04:05 -0700\nFrom: friend@example.com\nSubject: Hello\n\nbody")
	if err := msg.Store(account, "m1", raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	config := &cfg_g.Config{
		SelectedAccount: "acct",
		AccountCache:    account,
		ReadOnly:        true,
		DryRun:          true,
	}
	config.Whitelist = []string{"friend@example.com"}

	spamIDs, _, _, err := Emails(report.Discard(), []email.ID{"m1"}, config, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(spamIDs) != 0 {
		t.Fatalf("whitelisted message classified as spam: %v", spamIDs)
	}
	data, err := os.ReadFile(logPath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, call := range strings.Fields(string(data)) {
		if call == "-n" {
			t.Errorf("bogofilter ham training ran under --dry-run (calls: %q); want no training", string(data))
		}
	}
}
