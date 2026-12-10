package email

import (
	"strings"
	"testing"
)

// A sender can encode CR/LF into a display name. DisplayAddressList is the
// form shown and pre-filled on one line, so it must carry no line break:
// a CRLF in the name draws a second, fake header line and does not parse
// again as one recipient.
func TestDisplayControls(t *testing.T) {
	for _, hdr := range []string{
		"=?UTF-8?Q?Evil=0D=0ABcc:_evil@example.com?= <a@example.com>",
		"=?UTF-8?Q?Evil=0ALine?= <a@example.com>",
	} {
		got := DisplayAddressList(hdr)
		if strings.ContainsAny(got, "\r\n") {
			t.Errorf("DisplayAddressList(%q) = %q, contains a line break", hdr, got)
		}
		addrs, err := ParseAddresses(got)
		if err != nil || len(addrs) != 1 || addrs[0].Address != "a@example.com" {
			t.Errorf("DisplayAddressList(%q) = %q, reparses as %v, %v; want one recipient at a@example.com", hdr, got, addrs, err)
		}
	}
}

// FormatSender is the sender name a listing shows in a one-line column. A
// display name RFC2047-encoded with CR or LF (%0D/%0A in the encoded word)
// is sender-controlled text: breaking the row with it (or returning the
// cursor with CR) must not reach the column. The displayed name and address
// carry no line break.
func TestSenderNameBreak(t *testing.T) {
	for _, hdr := range []string{
		"=?UTF-8?Q?Evil=0DName?= <e@example.com>",
		"=?UTF-8?Q?Evil=0AName?= <e@example.com>",
	} {
		got := FormatSender(hdr)
		if strings.ContainsAny(got, "\r\n") {
			t.Errorf("FormatSender(%q) = %q: a line break survived into the sender column", hdr, got)
		}
		if !strings.Contains(strings.ToLower(got), "evil") {
			t.Errorf("FormatSender(%q) = %q: the name was lost", hdr, got)
		}
		verbose := FormatSenderVerbose(hdr)
		if strings.ContainsAny(verbose, "\r\n") {
			t.Errorf("FormatSenderVerbose(%q) = %q: a line break survived", hdr, verbose)
		}
	}
}
