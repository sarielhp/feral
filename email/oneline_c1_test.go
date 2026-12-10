package email

import (
	"testing"
	"unicode"
)

// OneLine is s with every control character a space, so a header value
// stays one line. C1 controls (U+0080-U+009F) are control characters too:
// U+009B is a CSI introducer on a UTF-8 terminal and U+0085 is a line
// boundary, so neither may pass through into drawn header text.
func TestOneLineC1(t *testing.T) {
	got := OneLine("a\u009b31mb\u0085c")
	if r := indexControl(got); r >= 0 {
		t.Errorf("OneLine kept control %U in %q", r, got)
	}
	if got != "a 31mb c" {
		t.Errorf("OneLine = %q, want %q (each control a space)", got, "a 31mb c")
	}
}

func indexControl(s string) rune {
	for _, r := range s {
		if unicode.IsControl(r) {
			return r
		}
	}
	return -1
}
