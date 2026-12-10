package ui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/terminal"
)

// The system-folder listing is a column: "[Total:" must start in the
// same cell column on every row (TestFormatLabelListing_AlignsCountsInAnyScript
// holds this for short names). terminal.Pad only pads, so a name wider
// than the 25-cell column is printed whole and pushes its counts out
// of line; a listing column is terminal.Fit -- cut or padded to the
// column width in cells.
func TestSystemFolderFit(t *testing.T) {
	items := []label.Item{
		{Name: "INBOX", FullName: "INBOX", IsSystem: true, MessagesTotal: 1},
		{Name: strings.Repeat("日", 15), FullName: strings.Repeat("日", 15), IsSystem: true, MessagesTotal: 2},
		{Name: "A very long system folder name here", FullName: "A very long system folder name here", IsSystem: true, MessagesTotal: 3},
	}

	var buf bytes.Buffer
	FormatLabelListing(&buf, "gmail", items, false)

	cols := map[int]bool{}
	rows := 0
	for _, line := range strings.Split(buf.String(), "\n") {
		if i := strings.Index(line, "[Total:"); i >= 0 {
			cols[terminal.Cells(line[:i])] = true
			rows++
		}
	}
	if rows != len(items) {
		t.Fatalf("system listing shows %d rows, want %d:\n%s", rows, len(items), buf.String())
	}
	if len(cols) != 1 {
		t.Errorf("[Total: starts at cell columns %v; want one column for every row:\n%s", cols, buf.String())
	}
}
