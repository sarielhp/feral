package fileformat

import (
	"testing"
)

// Formats are positive versions: absent (0) means 1, and every build writes
// >= 1. A negative format is a damaged version field that no build wrote,
// so Check/CheckAt must refuse it -- a damaged file stops the load --
// rather than wave it through as an old format. Today only
// format > readable is refused, so -1 loads as format 1; e.g.
// transfer.OpenJournal then treats it as a format-1 journal and rewrites
// every entry's source folder from the (absent) top-level one.
func TestNegativeFormat(t *testing.T) {
	if err := Check("state.json", -1); err == nil {
		t.Error("Check(-1) = nil, want refusal of a negative format")
	}
	if err := CheckAt("splice_journal.json", -5, 2); err == nil {
		t.Error("CheckAt(-5, 2) = nil, want refusal of a negative format")
	}
}
