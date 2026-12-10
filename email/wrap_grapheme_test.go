package email

import (
	"strings"
	"testing"
)

// A long word is broken across lines at grapheme boundaries, never inside a
// grapheme cluster: a ZWJ emoji (woman technologist, U+1F469 U+200D U+1F4BB)
// is one character of two cells, so wrapping ten of them at ten columns must
// give two lines of five whole emoji. Measuring rune by rune counts the
// joiner and its neighbours separately and cuts the third emoji in half.
func TestWrapGrapheme(t *testing.T) {
	cluster := "👩‍💻"
	word := strings.Repeat(cluster, 10)
	got := WrapText(word, 10)
	want := strings.Repeat(cluster, 5) + "\n" + strings.Repeat(cluster, 5)
	if got != want {
		t.Errorf("WrapText(10 ZWJ emoji, 10) = %q\nwant %q (five whole graphemes per line)", got, want)
	}
}
