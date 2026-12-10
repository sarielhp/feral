package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// renderMarkdownSummary wraps to wrapWidth, and the summary viewport clips
// any line wider than the pane with no horizontal scroll: a word longer
// than the width must be broken across lines, as email.WrapText breaks it,
// or its end is lost on screen.
func TestSummaryLongWordWrap(t *testing.T) {
	got := renderMarkdownSummary("word supercalifragilisticexpialidocious end", 12, nil)
	for _, line := range strings.Split(got, "\n") {
		if w := ansi.StringWidth(line); w > 12 {
			t.Errorf("summary line is %d cells at width 12: %q\nfull:\n%s", w, line, got)
		}
	}
	squashed := strings.Join(strings.Fields(ansi.Strip(got)), "")
	if !strings.Contains(squashed, "supercalifragilisticexpialidocious") {
		t.Errorf("summary lost part of the long word:\n%s", got)
	}
}
