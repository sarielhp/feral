package runner

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/report"
)

func sendAsAccountFixture() cfg_acc.AccountConfig {
	return cfg_acc.AccountConfig{
		Name: "work", Username: "me@example.com", UserName: "Worker", Type: "jmap",
		SendAs: []cfg_acc.SendAsAddress{
			{Address: "alias@example.com", Name: "Alias Name", Verified: "2026-01-01T00:00:00Z"},
			{Address: "other@example.com", Verified: "2026-01-01T00:00:00Z"},
		},
	}
}

// An unverified --from is refused before anything is built or sent, with
// the address and the account named and how to add it.
func TestSendService_RefusesUnverifiedFrom(t *testing.T) {
	var buf bytes.Buffer
	svc := SendService{Rep: report.Discard(), Out: &buf}
	cfg := &cfg_g.Config{
		Paths:    cfg_g.Paths{CacheRoot: t.TempDir()},
		Accounts: []cfg_acc.AccountConfig{sendAsAccountFixture()},
	}
	err := svc.Send(cfg, cli.SendOptions{
		To: []string{"recipient@example.com"}, Subject: "Hello", Body: "body",
		DryRun: true, From: "nobody@example.com",
	})
	want := "nobody@example.com is not a send-as address of work; add it with feral account send-as import or send-as add"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if buf.Len() != 0 {
		t.Errorf("a refused send produced %q", buf.String())
	}
}

// A verified --from sends as that address, under its recorded name when
// it has one and the account's sender name when it does not.
func TestSendService_FromVerifiedSendAs(t *testing.T) {
	for _, tc := range []struct{ from, want string }{
		{"alias@example.com", "From: Alias Name <alias@example.com>"},
		{"ALIAS@Example.com", "From: Alias Name <alias@example.com>"},
		{"other@example.com", "From: Worker <other@example.com>"},
		{"me@example.com", "From: Worker <me@example.com>"},
	} {
		var buf bytes.Buffer
		svc := SendService{Rep: report.Discard(), Out: &buf}
		cfg := &cfg_g.Config{
			Paths:    cfg_g.Paths{CacheRoot: t.TempDir()},
			Accounts: []cfg_acc.AccountConfig{sendAsAccountFixture()},
		}
		err := svc.Send(cfg, cli.SendOptions{
			To: []string{"recipient@example.com"}, Subject: "Hello", Body: "body",
			DryRun: true, From: tc.from,
		})
		if err != nil {
			t.Fatalf("--from %s: %v", tc.from, err)
		}
		if !strings.Contains(buf.String(), tc.want) {
			t.Errorf("--from %s: built message lacks %q:\n%s", tc.from, tc.want, buf.String())
		}
	}
}

// A reply answers from the send-as address the original was sent to --
// in To, Cc or Delivered-To, first match in that order -- and an
// explicit --from wins over it.
func TestReplyService_SendAsFromChoice(t *testing.T) {
	cases := []struct {
		name    string
		headers string
		from    string // explicit --from; "" none
		want    string
	}{
		{
			"To names the alias",
			"To: Alias <alias@example.com>, Worker <me@example.com>\r\n",
			"",
			"From: Alias Name <alias@example.com>",
		},
		{
			"Cc names the alias",
			"To: Worker <me@example.com>\r\nCc: alias@example.com\r\n",
			"",
			"From: Alias Name <alias@example.com>",
		},
		{
			"Delivered-To names the alias",
			"To: Worker <me@example.com>\r\nDelivered-To: alias@example.com\r\n",
			"",
			"From: Alias Name <alias@example.com>",
		},
		{
			"To beats Cc",
			"To: other@example.com\r\nCc: alias@example.com\r\n",
			"",
			"From: Worker <other@example.com>",
		},
		{
			"none names a send-as",
			"To: Worker <me@example.com>\r\n",
			"",
			"From: Worker <me@example.com>",
		},
		{
			"explicit --from wins",
			"Cc: alias@example.com\r\n",
			"me@example.com",
			"From: Worker <me@example.com>",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tempDir := t.TempDir()
			rawMsg := "From: Boss <boss@company.example>\r\n" + tc.headers +
				"Subject: Quarterly\r\nMessage-ID: <rev9@company.example>\r\n\r\nPlease reply.\r\n"
			setupTestCachedMessage(t, tempDir, "work", "msg001", []byte(rawMsg))
			cfg := &cfg_g.Config{
				Paths:    cfg_g.Paths{ConfigDir: tempDir, CacheRoot: tempDir},
				Accounts: []cfg_acc.AccountConfig{sendAsAccountFixture()},
			}
			var buf bytes.Buffer
			svc := SendService{Rep: report.Discard(), Out: &buf}
			err := svc.Reply(cfg, cli.ReplyOptions{
				MessageID: "msg001", Headless: true, DryRun: true, Body: "Thanks.", From: tc.from,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(buf.String(), tc.want) {
				t.Errorf("built reply lacks %q:\n%s", tc.want, buf.String())
			}
		})
	}
}

// An unverified --from on a reply is refused before the editor or a send.
func TestReplyService_RefusesUnverifiedFrom(t *testing.T) {
	tempDir := t.TempDir()
	rawMsg := "From: Boss <boss@company.example>\r\nTo: alias@example.com\r\nSubject: Hi\r\nMessage-ID: <r1@company.example>\r\n\r\nHi.\r\n"
	setupTestCachedMessage(t, tempDir, "work", "msg001", []byte(rawMsg))
	cfg := &cfg_g.Config{
		Paths:    cfg_g.Paths{ConfigDir: tempDir, CacheRoot: tempDir},
		Accounts: []cfg_acc.AccountConfig{sendAsAccountFixture()},
	}
	var buf bytes.Buffer
	svc := SendService{Rep: report.Discard(), Out: &buf}
	err := svc.Reply(cfg, cli.ReplyOptions{
		MessageID: "msg001", Headless: true, DryRun: true, Body: "Thanks.", From: "nobody@example.com",
	})
	if err == nil || !strings.Contains(err.Error(), "nobody@example.com is not a send-as address of work") {
		t.Fatalf("err = %v, want the unverified --from refusal", err)
	}
	if buf.Len() != 0 {
		t.Errorf("a refused reply produced %q", buf.String())
	}
}
