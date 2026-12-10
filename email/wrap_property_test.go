package email

import (
	"math/rand/v2"
	"strings"
	"testing"
)

var wrapWordsPool = []string{
	"the", "quick", "brown", "fox", "Join:", "https://meet.example.com/j/1234567890?pwd=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789",
	"שלום", "עולם", "日本語のテキスト", "emoji😀here", strings.Repeat("x", 70), "a", "--", "end.",
}

// TestWrapText_LosesNothingAndFits: wrapped unquoted text holds every
// non-space character of the input, in order, and no line is wider than
// the pane. A word wider than the pane used to be cut when another word
// came before it on the line.
func TestWrapText_LosesNothingAndFits(t *testing.T) {
	for seed := range uint64(300) {
		rng := rand.New(rand.NewPCG(seed, 3))
		var lines []string
		for range 1 + rng.IntN(4) {
			var words []string
			for range rng.IntN(14) {
				words = append(words, wrapWordsPool[rng.IntN(len(wrapWordsPool))])
			}
			lines = append(lines, strings.Join(words, " "))
		}
		text := strings.Join(lines, "\n\n")
		width := 10 + rng.IntN(70)
		out := WrapText(text, width)
		if squeeze(out) != squeeze(text) {
			t.Fatalf("seed %d, width %d: text changed\n in %q\nout %q", seed, width, text, out)
		}
		for _, line := range strings.Split(out, "\n") {
			if w := VisibleStringWidth(line); w > width {
				t.Fatalf("seed %d: line %q is %d wide, pane %d", seed, line, w, width)
			}
		}
	}
}

// TestWrapText_KeepsAMeetingLink: an invitation's description is drawn with
// WrapText; a link after "Join:" lost everything past the pane's width.
func TestWrapText_KeepsAMeetingLink(t *testing.T) {
	link := "https://meet.example.com/j/1234567890?pwd=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"
	out := WrapText("Join: "+link, 40)
	if got := strings.Join(strings.Fields(strings.TrimPrefix(out, "Join:")), ""); got != link {
		t.Errorf("WrapText kept %q of the link\n%s", got, out)
	}
}

// squeeze is s without whitespace: what wrapping must not change.
func squeeze(s string) string { return strings.Join(strings.Fields(s), "") }
