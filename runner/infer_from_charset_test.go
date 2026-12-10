package runner

import (
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// A raw message's From header is text that arrived, so it is parsed
// through email.ParseAddress, which decodes RFC 2047 names in any
// charset. inferAccountFromFromHeader used net/mail's ParseAddress,
// which refuses a name encoded in (for example) ISO-8859-2; the parse
// error was swallowed into "" and send --raw silently fell back to the
// default sending account instead of the account the From address
// names.
func TestInferAccountFromFromHeaderNonUTF8Charset(t *testing.T) {
	cfg := &cfg_g.Config{
		Accounts: []cfg_acc.AccountConfig{
			{Name: "work", Username: "worker@work.example", Type: "jmap"},
			{Name: "personal", Username: "me@personal.example", Type: "jmap"},
		},
	}
	// "Ł" (U+0141) Q-encoded in ISO-8859-2 is =A3: a charset net/mail
	// refuses and email.ParseAddress decodes.
	from := "=?ISO-8859-2?Q?=A3?= <me@personal.example>"

	if got := inferAccountFromFromHeader(cfg, from); got != "personal" {
		t.Fatalf("inferAccountFromFromHeader(%q) = %q, want %q (the account the From address names)", from, got, "personal")
	}
}
