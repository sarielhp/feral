package runner

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/outbox"
	"github.com/sarielhp/feral/report"
)

// A name no contact answers to is refused before anything is sent or queued:
// queued, it failed only when it was due.
func TestRecipientThatIsNoAddressIsRefused(t *testing.T) {
	good := []string{"a@example.com", "\"Žužić, Đurđica\" <z@example.com>", "Bo <bo+tag@example.com>"}
	if err := checkRecipients(good, nil, good); err != nil {
		t.Errorf("addresses refused: %v", err)
	}
	for _, bad := range []string{"not-an-address", "bob smith", "a@", "<>"} {
		dir := t.TempDir()
		cfg := recipientConfig(dir)
		cfg.SelectedAccount = "work"
		opts := cli.SendOptions{To: good[:1], Bcc: []string{bad}, Subject: "x", Body: "y", Queue: true}
		if err := (SendService{Rep: report.Discard()}).Send(cfg, opts); !errors.Is(err, app.ErrUsage) {
			t.Errorf("%q: err = %v, want a refusal", bad, err)
		}
		if entries, _ := outbox.List(outbox.Dir(dir)); len(entries) != 0 {
			t.Errorf("%q: queued all the same", bad)
		}
	}
}

func recipientConfig(dir string) *cfg_g.Config {
	return &cfg_g.Config{
		Paths:    cfg_g.Paths{ConfigDir: dir, CacheRoot: dir},
		Accounts: []cfg_acc.AccountConfig{{Name: "work", Username: "me@work.example", Type: "jmap"}},
	}
}

// A reply refuses such a name when it was typed, not when the message being
// answered names a group of no one to reply to.
func TestReplyChecksOnlyTheRecipientsTyped(t *testing.T) {
	raw := "From: Alice <alice@example.com>\r\nTo: me@work.example\r\nCc: Carol <carol@example.com>\r\nReply-To: undisclosed-recipients:;\r\n" +
		"Subject: plan\r\nMessage-ID: <p@example.com>\r\nDate: Sun, 20 Sep 2026 11:00:00 +0000\r\n\r\nThe plan.\r\n"
	for typed, refused := range map[string]bool{"": false, "dan@example.com": false, "dan": true} {
		dir := t.TempDir()
		setupTestCachedMessage(t, dir, "work", "g1", []byte(raw))
		opts := cli.ReplyOptions{MessageID: "g1", Group: true, Headless: true, DryRun: true, Body: "Agreed."}
		if typed != "" {
			opts.Cc = []string{typed}
		}
		var out bytes.Buffer
		err := SendService{Rep: report.Discard(), Out: &out}.Reply(recipientConfig(dir), opts)
		if errors.Is(err, app.ErrUsage) != refused || (err != nil) != refused {
			t.Errorf("--cc %q: err = %v, want refused %v", typed, err, refused)
		}
		if !refused && !strings.Contains(out.String(), "carol@example.com") {
			t.Errorf("--cc %q: the reply lost the original's Cc:\n%s", typed, out.String())
		}
	}
}
