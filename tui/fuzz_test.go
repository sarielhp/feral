package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// FuzzWrapHeaderValue: a wrapped header fits its room and loses no text.
func FuzzWrapHeaderValue(f *testing.F) {
	f.Add("Ann <a@example.com>, Bob <b@example.com>, 日本語 <c@example.com>", uint8(10))
	f.Add(strings.Repeat("x", 300), uint8(0))
	f.Fuzz(func(t *testing.T, value string, r uint8) {
		if !utf8.ValidString(value) {
			return
		}
		room := 20 + int(r)%180
		pieces := wrapHeaderValue(value, room)
		if r%2 == 1 {
			pieces = wrapWords(value, room)
		}
		for _, p := range pieces {
			if w := runewidth.StringWidth(p); w > room {
				t.Fatalf("piece %q is %d cells, over %d", p, w, room)
			}
		}
		squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
		if got, want := squash(strings.Join(pieces, "")), squash(value); got != want {
			t.Fatalf("wrapping %q at %d lost text: %q", value, room, pieces)
		}
	})
}
