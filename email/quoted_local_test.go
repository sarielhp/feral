package email

import (
	"net/mail"
	"strings"
	"testing"
)

// A quoted local part ("a,b"@example.com) is one valid address. Go's parser
// returns its Address unquoted (a,b@example.com); DisplayAddressList then
// writes it bare, where the comma reads as the list separator, so the
// displayed form no longer parses as one recipient and a message composed
// to it is addressed to a split, bogus pair.
func TestQuotedLocalPart(t *testing.T) {
	cases := []struct{ hdr, wantName, wantAddr string }{
		{`Bob <"a,b"@example.com>`, "Bob", "a,b@example.com"},
		{`"a,b"@example.com`, "", "a,b@example.com"},
		{`Bob <"a@b"@example.com>`, "Bob", "a@b@example.com"},
	}
	for _, c := range cases {
		display := DisplayAddressList(c.hdr)
		addrs, err := ParseAddresses(display)
		if err != nil {
			t.Errorf("DisplayAddressList(%q) = %q, reparsing: %v", c.hdr, display, err)
			continue
		}
		if len(addrs) != 1 || addrs[0].Name != c.wantName || addrs[0].Address != c.wantAddr {
			t.Errorf("DisplayAddressList(%q) = %q, reparses as %v, want one recipient %q <%s>", c.hdr, display, addrs, c.wantName, c.wantAddr)
		}
	}

	// The same split reaches the wire when the displayed form is sent.
	display := DisplayAddressList(`Bob <"a,b"@example.com>`)
	c := &ComposeMessage{From: "Me <me@example.com>", To: display, Subject: "x", Body: "b"}
	built, err := c.Build()
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(strings.NewReader(string(built.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	addrs, err := ParseAddresses(msg.Header.Get("To"))
	if err != nil || len(addrs) != 1 || addrs[0].Address != "a,b@example.com" {
		t.Errorf("sent To header = %q, reparses as %v, %v; want the one address a,b@example.com", msg.Header.Get("To"), addrs, err)
	}
}
