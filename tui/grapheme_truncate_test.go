package tui

import (
	"testing"

	"github.com/sarielhp/feral/tui/render"
)

// ColoredString truncation must never cut inside a grapheme: a flag is two
// regional-indicator runes but one character, and a decomposed letter carries
// its combining mark. terminal.Truncate (runewidth) already keeps graphemes
// whole; the render package's rune-at-a-time loops leave a lone regional
// indicator (half a flag) and an orphaned combining mark.
func TestGraphemeTruncate(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"right, flag pair fits, next flag does not", render.Plain("🇺🇸🇨🇦").TruncateRight(3).Plain(), "🇺🇸"},
		{"right, one flag wider than the room", render.Plain("🇺🇸").TruncateRight(1).Plain(), ""},
		{"left, flag pair fits, first flag dropped whole", render.Plain("🇺🇸🇨🇦").TruncateLeft(3).Plain(), "🇨🇦"},
		{"left, decomposed letter dropped whole", render.Plain("e\u0301x").TruncateLeft(1).Plain(), "x"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s: got %q (%U), want %q", tc.name, tc.got, []rune(tc.got), tc.want)
		}
	}
}
