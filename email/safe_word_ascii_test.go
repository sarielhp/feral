package email

import "testing"

// An encoded word whose decoded text is ASCII but holds a comma: mailers
// that encode every name (not only non-ASCII ones) write
// "=?UTF-8?Q?Doe,_Alice?=". addressSafeWords is meant to rewrite such a
// word in B encoding so the comma stays inside the name, but
// mime.BEncoding.Encode returns ASCII text as written, so the rewrite
// leaves the literal comma and the parser splits the recipient.
func TestSafeWordASCII(t *testing.T) {
	cases := []struct {
		hdr       string
		wantName  string
		wantAddr  string
		wantCount int
	}{
		{"=?UTF-8?Q?Doe,_Alice?= <a@example.com>, Bob <b@example.com>", "Doe, Alice", "a@example.com", 2},
		{"=?ISO-8859-2?Q?Doe,_Alice?= <a@example.com>", "Doe, Alice", "a@example.com", 1},
		{"=?UTF-8?Q?Alice;Bob?= <a@example.com>", "Alice;Bob", "a@example.com", 1},
	}
	for _, c := range cases {
		addrs, err := ParseAddresses(c.hdr)
		if err != nil {
			t.Errorf("ParseAddresses(%q): %v", c.hdr, err)
			continue
		}
		if len(addrs) != c.wantCount {
			t.Errorf("ParseAddresses(%q) = %d addresses (%v), want %d", c.hdr, len(addrs), addrs, c.wantCount)
			continue
		}
		if addrs[0].Name != c.wantName || addrs[0].Address != c.wantAddr {
			t.Errorf("ParseAddresses(%q)[0] = %q <%s>, want %q <%s>", c.hdr, addrs[0].Name, addrs[0].Address, c.wantName, c.wantAddr)
		}
	}
}
