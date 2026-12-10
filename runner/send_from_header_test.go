package runner

import (
	"bytes"
	"net/mail"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/report"
)

// The From header feral builds from the account's sender name must parse
// as the account's own address. A name holding a comma ("Doe, Jane", as a
// person writes it in user_name) written bare splits the header into two
// mailboxes at the comma, so the message goes out with a From no parser
// reads as the sender's address. accountFromHeader (and replyHeadless's
// copy of it) must quote the name -- email.FormatAddress, as recipient
// formatting already does -- so the built From parses back to exactly
// the account's send address.
func TestSendFromHeaderWithCommaInNameParses(t *testing.T) {
	var buf bytes.Buffer
	svc := SendService{Rep: report.Discard(), Out: &buf}
	cfg := &cfg_g.Config{
		Paths:    cfg_g.Paths{CacheRoot: t.TempDir()},
		Accounts: []cfg_acc.AccountConfig{{Name: "work", Username: "jane@example.com", UserName: "Doe, Jane", Type: "jmap"}},
	}
	opts := cli.SendOptions{
		To:      []string{"recipient@example.com"},
		Subject: "Hello",
		Body:    "body",
		DryRun:  true,
	}
	if err := svc.Send(cfg, opts); err != nil {
		t.Fatalf("dry-run Send: %v", err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("built message does not parse: %v\n%s", err, buf.String())
	}
	from := msg.Header.Get("From")
	addr, err := mail.ParseAddress(from)
	if err != nil {
		t.Fatalf("built From %q does not parse as one address: %v", from, err)
	}
	if addr.Address != "jane@example.com" {
		t.Errorf("built From %q parses to %q, want the account's send address jane@example.com", from, addr.Address)
	}
	if !strings.Contains(from, "Doe, Jane") {
		t.Errorf("built From %q lost the sender name", from)
	}
}
