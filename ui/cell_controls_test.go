package ui

import (
	"io"
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
)

// A one-line listing cell must never carry a control character to the
// terminal. padOrTruncate neutralised \n and \t but left \r (the one C0
// control a parsed sender subject/name can still hold, via an RFC 2047
// =0D) and every other control untouched. CSI/OSC cases are not asserted
// here: those sequences are already stripped when a subject or name is
// parsed, so requiring padOrTruncate alone to strip them would claim a
// defect it does not have -- SanitizeLine strips them there anyway, as
// defence in depth, but the reachable defect is the surviving controls.
func TestCellControls(t *testing.T) {
	cases := []struct{ in, visible string }{
		{"a\rb", "b"},
		{"a\x07b", "b"},
		{"a\x08b", "b"},
		{"a\x0bb", "b"},
		{"a\x0cb", "b"},
		{"a\x00b", "b"},
		{"a\x7fb", "b"},
		{"a\u0085b", "b"},
	}
	for _, tc := range cases {
		got := padOrTruncate(tc.in, 12)
		for _, r := range got {
			if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
				t.Errorf("padOrTruncate(%q, 12) = %q carries control %U to the terminal", tc.in, got, r)
				break
			}
		}
		if !strings.Contains(got, tc.visible) {
			t.Errorf("padOrTruncate(%q, 12) = %q lost the visible text %q", tc.in, got, tc.visible)
		}
		if cells := terminal.Cells(got); cells != 12 {
			t.Errorf("padOrTruncate(%q, 12) = %q is %d cells, want exactly 12", tc.in, got, cells)
		}
	}

	// Reachable from a stranger's mail: an RFC 2047 subject holding =0D
	// parses to a subject containing \r, and the row must not emit it.
	em := email.ParseReader(strings.NewReader(
		"From: Ann <ann@example.com>\r\nSubject: =?UTF-8?Q?a=0DFAKE?=\r\n\r\nbody\r\n"), "probe", "")
	if em == nil {
		t.Fatal("probe message did not parse")
	}
	row := renderSummaryRow(io.Discard, *em, nil, summaryColumnsFor(120, false), true, false)
	if strings.ContainsRune(row, '\r') {
		t.Errorf("summary row for a parsed =0D subject carries \\r to the terminal: %q", row)
	}
}
