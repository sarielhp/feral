package email

import (
	"strings"
	"testing"
	"time"
)

// TestFindOriginalMessageEnd_IgnoresInlineGreaterThan is a correctness
// regression: findOriginalMessageEnd treated any line starting with ">" as
// the start of a quoted reply, even when the sender's own original message
// legitimately contains such a line -- a shell command shown in a how-to
// email, a markdown blockquote, or a comparison written at the start of a
// wrapped line. A single "> git log --oneline" line in the middle of the
// body caused SplitMessageAndQuotes to cut the original body short there,
// so everything the sender wrote afterward was hidden as if it were a
// quoted/signature tail.
//
// A genuine client-inserted quote always continues, possibly after blank
// lines, all the way to the end of the message; an inline ">" reference does
// not. That distinction is what the fix checks.
func TestFindOriginalMessageEnd_IgnoresInlineGreaterThan(t *testing.T) {
	body := "Please run this command:\n> git log --oneline\n\nLet me know if it works."
	idx := findOriginalMessageEnd(body)
	lines := strings.Split(body, "\n")
	if idx != len(lines) {
		t.Errorf("expected no quote boundary (whole body is original), got line %d: %q", idx, lines[idx])
	}

	orig, quotes := SplitMessageAndQuotes(body)
	if orig != body {
		t.Errorf("expected the entire body to be treated as original, got orig=%q quotes=%q", orig, quotes)
	}
	if quotes != "" {
		t.Errorf("expected no quoted tail, got %q", quotes)
	}
}

// quoteSplitExpectation is the expected outcome of splitting a body at its
// quoted-reply boundary.
type quoteSplitExpectation struct {
	boundary    int
	origMarker  string
	quoteMarker string
}

// assertQuoteSplit checks that findOriginalMessageEnd and SplitMessageAndQuotes
// agree on where body's quoted reply begins, and that each half still carries
// its marker text.
func assertQuoteSplit(t *testing.T, body string, want quoteSplitExpectation) {
	t.Helper()
	if idx := findOriginalMessageEnd(body); idx != want.boundary {
		t.Errorf("findOriginalMessageEnd(%q) = %d, want %d", body, idx, want.boundary)
	}

	orig, quotes := SplitMessageAndQuotes(body)
	if !strings.Contains(orig, want.origMarker) {
		t.Errorf("original body missing %q, got %q", want.origMarker, orig)
	}
	if !strings.Contains(quotes, want.quoteMarker) {
		t.Errorf("quoted tail missing %q, got %q", want.quoteMarker, quotes)
	}
}

// TestFindOriginalMessageEnd_StillSplitsRealQuoteBlock guards against an
// overcorrection: a genuine quoted reply, where every remaining non-blank
// line is quote-prefixed through to the end of the message, must still be
// recognized and split off.
func TestFindOriginalMessageEnd_StillSplitsRealQuoteBlock(t *testing.T) {
	body := "Sounds good, thanks!\n\n> On Mon, Jan 1, 2024 Alice wrote:\n> Are you free to meet?"
	assertQuoteSplit(t, body, quoteSplitExpectation{
		boundary:    2,
		origMarker:  "Sounds good, thanks!",
		quoteMarker: "Are you free to meet?",
	})
}

func TestReflowParagraphs_KeepsReferenceLines(t *testing.T) {
	for _, in := range []string{
		"References:\n\n[1] https://a.example/x\n[2] https://b.example/y\n[10] https://c.example/z",
		"References:\n\n[1]: https://a.example/x \"Sign in\"\n[2]: https://b.example/y\n[10]: https://c.example/z \"Help\"",
	} {
		if got := ReflowParagraphs(in); got != in {
			t.Errorf("reference lines were joined:\n%s", got)
		}
	}
}

// TestReflowParagraphs_QuotedLinesKeepTheirBreaks: inside a quote, a lone ">"
// separates paragraphs and a bullet or attribution starts its own line, as
// they do unquoted. Judged with the marks still on, the screen review found
// "> Shall we?" run into the attribution under it.
func TestReflowParagraphs_QuotedLinesKeepTheirBreaks(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"a lone marker separates paragraphs", "> Shall we?\n>\n> On Sun, Bob wrote:", "> Shall we?\n>\n> On Sun, Bob wrote:"},
		{"an attribution starts its own line", "> Shall we?\n> On Sun, Bob wrote:", "> Shall we?\n> On Sun, Bob wrote:"},
		{"quoted bullets stay apart", "> Points:\n> - one\n> - two", "> Points:\n> - one\n> - two"},
		{"a wrapped quoted paragraph still joins", "> wrapped\n> paragraph\n>\n> next one", "> wrapped paragraph\n>\n> next one"},
		{"deeper quotes join at their depth", ">> deep\n>> still deep", ">> deep still deep"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ReflowParagraphs(tc.in)
			if got != tc.want {
				t.Errorf("ReflowParagraphs(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if strings.Count(got, "\n") > strings.Count(tc.in, "\n") {
				t.Errorf("reflow added lines: %q", got)
			}
		})
	}
}

// TestWrapText_LongBodyIsLinear: rejoining a paragraph rebuilt and
// re-examined it whole for every line, and cutting a long word measured the
// whole rest of it for every piece, so a 160 KB body of short lines took
// 35 s to show, and 160 KB of accented letters seconds more. Bodies four
// times that size now wrap well inside the deadline (the old code would take
// many minutes), and the text survives.
func TestWrapText_LongBodyIsLinear(t *testing.T) {
	bodies := map[string]string{
		"short lines":  strings.Repeat("a\n", 300_000),
		"quoted lines": strings.Repeat("> > > a\n", 80_000),
		"combining":    strings.Repeat("é", 200_000),
		"wide":         strings.Repeat("日", 200_000),
		"no space":     strings.Repeat("x", 600_000),
	}
	for name, body := range bodies {
		start := time.Now()
		got := WrapText(body, 20)
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: wrapping took %v", name, d)
		}
		squash := func(s string) string {
			return strings.Join(strings.Fields(strings.ReplaceAll(s, ">", "")), "")
		}
		if squash(got) != squash(body) {
			t.Errorf("%s: wrapping lost or changed text", name)
		}
	}
}
