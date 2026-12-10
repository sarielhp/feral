package tui

import "testing"

// attFinderCols documents that its columns plus their four separators and
// the two-space row prefix never exceed the width. At width 100 the
// columns sum to 101 cells, so the column header is truncated (its Date
// label ends in an ellipsis) and full rows overflow their pane instead of
// fitting it.
func TestAttFinderCols_FitWidths60To200(t *testing.T) {
	for w := 60; w <= 200; w++ {
		nameW, typeW, sizeW, senderW, dateW := attFinderCols(w)
		total := nameW + typeW + sizeW + senderW + dateW + 4 + 2
		if total > w {
			t.Errorf("attFinderCols(%d) columns+separators+prefix = %d cells, want at most %d", w, total, w)
		}
	}
}
