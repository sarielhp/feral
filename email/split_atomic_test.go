package email

import (
	"reflect"
	"strings"
	"testing"
)

// SplitAddressList must not split at a comma that is inside an RFC 2047
// encoded word or inside an RFC 5322 comment: neither comma separates
// recipients. Splitting there breaks one recipient into broken fragments
// (and moves LastAddressStart into the middle of the comment).
func TestSplitAddressListAtomic(t *testing.T) {
	cases := []struct {
		list string
		want []string
	}{
		{
			"=?UTF-8?Q?Doe,_Alice?= <a@example.com>, Bob <b@example.com>",
			[]string{"=?UTF-8?Q?Doe,_Alice?= <a@example.com>", "Bob <b@example.com>"},
		},
		{
			"Alice <a@example.com> (Doe, Alice), Bob <b@example.com>",
			[]string{"Alice <a@example.com> (Doe, Alice)", "Bob <b@example.com>"},
		},
		{
			"a@example.com (Alice, Bob), b@example.com",
			[]string{"a@example.com (Alice, Bob)", "b@example.com"},
		},
	}
	for _, c := range cases {
		if got := SplitAddressList(c.list); !reflect.DeepEqual(got, c.want) {
			t.Errorf("SplitAddressList(%q) = %q, want %q", c.list, got, c.want)
		}
	}

	list := "Alice <a@example.com> (Doe, Alice), Bob <b@example.com>"
	if got := strings.TrimSpace(list[LastAddressStart(list):]); got != "Bob <b@example.com>" {
		t.Errorf("LastAddressStart tail of %q = %q, want the Bob entry", list, got)
	}
}
