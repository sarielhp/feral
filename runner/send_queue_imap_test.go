package runner

import (
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/outbox"
	"github.com/sarielhp/feral/report"
)

// send --queue (and --at, which queues the same way) is refused for an
// account that refuses changes: an account's own read_only counts as
// --read-only on every path, and so does an IMAP account, which is
// read-only by construction (AGENTS.md: "gate with
// mailclient.Refuses(client), never session.Config.ReadOnly alone";
// cfg_acc.RefusesChanges is "the one definition of that rule"). The
// TUI's send-later refuses the IMAP case; the CLI queue path must too,
// instead of spooling a message no flush can ever send.
func TestSendQueueRefusedForIMAPAccount(t *testing.T) {
	dir := t.TempDir()
	cfg := &cfg_g.Config{
		Paths:           cfg_g.Paths{ConfigDir: dir, CacheRoot: dir},
		Accounts:        []cfg_acc.AccountConfig{{Name: "work", Username: "user@work.example", Type: "imap"}},
		SelectedAccount: "work",
	}
	opts := cli.SendOptions{
		To:      []string{"target@example.com"},
		Subject: "Later",
		Body:    "Stored for later",
		Account: "work",
		Queue:   true,
	}

	err := (SendService{Rep: report.Discard()}).Send(cfg, opts)
	entries, _ := outbox.List(outbox.Dir(dir))
	if err == nil || len(entries) != 0 {
		t.Errorf("send --queue on an imap account: err = %v, %d queued; want a refusal and none queued", err, len(entries))
	}
}
