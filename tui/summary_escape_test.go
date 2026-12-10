package tui

import (
	"strings"
	"testing"
)

// The summary pane renders LLM output about a sender's message. An LLM
// reading is sender-controlled text -- calendar.BuildEvent strips controls
// from exactly such a reading for that reason -- so the markdown renderer
// must not pass escape sequences in the summary through to the terminal
// next to the SGR sequences it adds itself.
func TestSummaryEscape(t *testing.T) {
	got := renderMarkdownSummary("Report \x1b[2J\x1b]0;PWNED\x07 done", 60, nil)
	if strings.Contains(got, "\x1b[2J") || strings.Contains(got, "\x1b]") || strings.ContainsRune(got, '\a') {
		t.Errorf("summary carries sender escapes: %q", got)
	}
	if !strings.Contains(got, "Report") || !strings.Contains(got, "done") {
		t.Errorf("summary lost the readable text: %q", got)
	}
	head := renderMarkdownSummary("# Head \x1b[2Jmore", 60, nil)
	if strings.Contains(head, "\x1b[2J") {
		t.Errorf("summary heading carries sender escapes: %q", head)
	}
}
