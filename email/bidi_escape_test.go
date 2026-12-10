package email

import (
	"testing"
	"unicode/utf8"
)

// BidiDisplay reorders a line for the terminal as a permutation of its
// input: nothing lost or invented, whatever the mix of escapes. An escape
// followed by a multibyte character must keep that character whole; eating
// ESC plus a single byte splits the rune and emits invalid UTF-8.
func TestBidiEscape(t *testing.T) {
	in := "שלום \x1béabc"
	got := BidiDisplay(in)
	if !utf8.ValidString(got) {
		t.Errorf("BidiDisplay(%q) = %q: not valid UTF-8", in, got)
	}
	if !utf8.ValidString(got) || !sameRunes(in, got) {
		t.Errorf("BidiDisplay(%q) = %q: not a permutation of its input", in, got)
	}
	if got == in {
		t.Errorf("BidiDisplay(%q) unchanged: the Hebrew run was not reordered", in)
	}
}

func sameRunes(a, b string) bool {
	counts := map[rune]int{}
	for _, r := range a {
		counts[r]++
	}
	for _, r := range b {
		counts[r]--
		if counts[r] < 0 {
			return false
		}
	}
	return true
}
