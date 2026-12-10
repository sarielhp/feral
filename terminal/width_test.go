package terminal

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/unicodetest"
)

// awkward is text that a byte or rune count mis-measures: every invented
// name of unicodetest (precomposed and decomposed diacritics, right-to-left
// scripts with marks, conjuncts, wide and astral CJK, a joined emoji), a
// skin-tone modifier, plain ASCII and nothing.
func awkward() []string {
	out := []string{"日本語のとても長いファイル名", "👍🏽 at work", "plain ascii text", ""}
	for _, p := range unicodetest.People {
		out = append(out, p.Name)
	}
	return out
}

func TestWidthHelpersNeverOverflowOrSplitACharacter(t *testing.T) {
	for _, s := range awkward() {
		for w := 0; w <= Cells(s)+2; w++ {
			if got := Truncate(s, w); Cells(got) > w || !strings.HasPrefix(s, strings.TrimSuffix(got, Ellipsis)) {
				t.Errorf("Truncate(%q, %d) = %q (%d cells)", s, w, got, Cells(got))
			}
			if got := TruncateLeft(s, w); Cells(got) > w || !strings.HasSuffix(s, strings.TrimPrefix(got, Ellipsis)) {
				t.Errorf("TruncateLeft(%q, %d) = %q (%d cells)", s, w, got, Cells(got))
			}
			if got := Fit(s, w); Cells(got) != w {
				t.Errorf("Fit(%q, %d) = %q (%d cells), want exactly %d", s, w, got, Cells(got), w)
			}
			head, rest := Cut(s, w)
			if head+rest != s || (w > 0 && Cells(head) > w && Cells(head) > 2) {
				t.Errorf("Cut(%q, %d) = %q + %q", s, w, head, rest)
			}
			if s != "" && head == "" {
				t.Errorf("Cut(%q, %d) did not advance", s, w)
			}
		}
	}
}

// A cut keeps a base letter with its combining mark: "Ž" is one
// character, and a cut between the two would show a bare Z and a stray caron.
func TestTruncateKeepsACombiningMarkWithItsLetter(t *testing.T) {
	got := Truncate("Žužić", 2)
	if got != "Ž"+Ellipsis {
		t.Fatalf("Truncate = %q, want Ž (decomposed) and the ellipsis", got)
	}
}

func TestCutWrapsWideTextByCells(t *testing.T) {
	var lines []string
	for rest := "日本語のファイル"; rest != ""; {
		var head string
		head, rest = Cut(rest, 5)
		lines = append(lines, head)
	}
	want := []string{"日本", "語の", "ファ", "イル"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("lines = %q, want %q", lines, want)
	}
}

func TestCutLeftDropsWholeCharacters(t *testing.T) {
	cases := []struct {
		s    string
		w    int
		want string
	}{
		{"abcdef", 3, "def"},
		{"🇺🇸🇨🇦", 3, "🇨🇦"},
		{"🇺🇸", 1, ""},
		{"e\u0301x", 1, "x"},
	}
	for _, tc := range cases {
		dropped, rest := CutLeft(tc.s, tc.w)
		if rest != tc.want || dropped+rest != tc.s {
			t.Errorf("CutLeft(%q, %d) = %q + %q, want rest %q", tc.s, tc.w, dropped, rest, tc.want)
		}
	}
}
