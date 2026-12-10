package email

import (
	"testing"

	"github.com/sarielhp/feral/unicodetest"
)

// TestSanitizeLineAndText pins both sanitizers in one table: where they
// differ -- a line break is a space in one and kept or dropped in the
// other, a C1 control is a space in one and stripped in the other -- the
// row carries both expectations.
func TestSanitizeLineAndText(t *testing.T) {
	sanitizers := []struct {
		name string
		fn   func(string) string
	}{{"SanitizeLine", SanitizeLine}, {"SanitizeText", SanitizeText}}
	for _, tc := range []struct{ name, in, line, text string }{
		{"plain text", "quarterly memo", "quarterly memo", "quarterly memo"},
		{"escapes stripped whole", "a\x1b[31mRED\x1b[0m\x1b]52;c;evil\x07b", "aREDb", "aREDb"},
		{"tab CR LF", "a\tb\rc\nd", "a b c d", "a\tbc\nd"},
		{"C1 controls", "a\u009b31mb\u0085c", "a 31mb c", "a31mbc"},
		{"other C0 controls stripped", "a\x07b\x00c\x7fd", "abcd", "abcd"},
		{"explicit bidi controls removed", "a\u202eb\u202cc\u2066d\u2069e", "abcde", "abcde"},
		{"every explicit bidi control removed", "\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069x", "x", "x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, s := range sanitizers {
				want := []string{tc.line, tc.text}[i]
				if got := s.fn(tc.in); got != want {
					t.Errorf("%s(%q) = %q, want %q", s.name, tc.in, got, want)
				}
			}
		})
	}
	// Every invented name survives both: right-to-left scripts, combining
	// marks and joined emoji are text, not controls.
	for _, p := range unicodetest.People {
		for _, s := range sanitizers {
			if got := s.fn(p.Name); got != p.Name {
				t.Errorf("%s(%q) = %q: a name loses text (%s)", s.name, p.Name, got, p.Stress)
			}
		}
	}
}
