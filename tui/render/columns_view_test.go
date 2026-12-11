package render

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
)

// ClassicView is today's columns in today's order at today's widths.
func TestClassicViewColumns(t *testing.T) {
	view := ClassicView()
	if view.Name != "classic" {
		t.Errorf("classic view name = %q, want %q", view.Name, classicViewName)
	}
	want := []ColumnKind{ColNumber, ColThread, ColFlags, ColIcons, ColDate, ColSender, ColSize, ColSubject}
	if len(view.Columns) != len(want) {
		t.Fatalf("classic has %d columns, want %d: %v", len(view.Columns), len(want), view.Columns)
	}
	for i, kind := range want {
		if view.Columns[i].Kind != kind {
			t.Errorf("column %d = %q, want %q", i, view.Columns[i].Kind, kind)
		}
		if view.Columns[i].Width != 0 {
			t.Errorf("column %d (%q) width = %d, want the default (0)", i, kind, view.Columns[i].Width)
		}
	}
}

// The classic header is the old IndexHeaderWidth at every width: the size
// column alone drops, below 74 cells, and no further column ever does --
// the classic view is byte-for-byte at every width, narrow ones included.
func TestClassicHeaderWidthMatchesLegacy(t *testing.T) {
	for w := 1; w <= 250; w++ {
		legacy := indexHeaderWidth
		if !sizeFits(w) {
			legacy = indexHeaderWidth - sizeColumnWidth - 2
		}
		if got := ClassicView().HeaderWidth(w); got != legacy {
			t.Errorf("width %d: classic header %d, want legacy %d", w, got, legacy)
		}
		if got := IndexHeaderWidth(w); got != legacy {
			t.Errorf("width %d: IndexHeaderWidth %d, want legacy %d", w, got, legacy)
		}
	}
	for w, want := range map[int]int{1: 50, 65: 50, 73: 50, 74: 58, 250: 58} {
		if got := ClassicView().HeaderWidth(w); got != want {
			t.Errorf("width %d: classic header %d, want %d", w, got, want)
		}
	}
}

// EffectiveWidth defaults a zero width, clamps to the kind's range, and
// ignores Width for the fixed kinds. The subject is the rest: no fixed
// width, always 0.
func TestEffectiveWidthClamps(t *testing.T) {
	cases := []struct {
		kind        ColumnKind
		width, want int
	}{
		{ColNumber, 0, 4}, {ColNumber, 2, 3}, {ColNumber, 3, 3}, {ColNumber, 6, 6}, {ColNumber, 99, 6},
		{ColThread, 0, 2}, {ColThread, -1, 1}, {ColThread, 1, 1}, {ColThread, 3, 3}, {ColThread, 99, 3},
		{ColDate, 0, 8}, {ColDate, 1, 5}, {ColDate, 10, 10}, {ColDate, 99, 10},
		{ColSender, 0, 20}, {ColSender, 1, 8}, {ColSender, 40, 40}, {ColSender, 99, 40},
		{ColFlags, 0, 4}, {ColFlags, 1, 4}, {ColFlags, 99, 4},
		{ColIcons, 0, 4}, {ColIcons, 1, 4}, {ColIcons, 99, 4},
		{ColSize, 0, 6}, {ColSize, 1, 6}, {ColSize, 99, 6},
		{ColSubject, 0, 0}, {ColSubject, 20, 0},
		{ColumnKind("bogus"), 5, 0},
	}
	for _, c := range cases {
		if got := (Column{Kind: c.kind, Width: c.width}).EffectiveWidth(); got != c.want {
			t.Errorf("%s width %d: effective %d, want %d", c.kind, c.width, got, c.want)
		}
	}
}

// A custom view (date 5, sender 12, no number or size) never draws wider
// than its total width, and its subject starts exactly at its header.
func TestCustomViewRowFitsAndSubjectStartsAtHeader(t *testing.T) {
	view := View{
		Name: "triage",
		Columns: []Column{
			{Kind: ColThread}, {Kind: ColFlags}, {Kind: ColIcons},
			{Kind: ColDate, Width: 5}, {Kind: ColSender, Width: 12}, {Kind: ColSubject},
		},
	}
	e := email.Email{
		ID: "m1", Subject: "SUBJMARKER a long subject that will not fit in a narrow pane",
		FromRaw: "Alice <alice@example.com>", FormattedDate: "11/19/26", Size: 34 * 1024,
		HasAttachment: true, ThreadHasReplies: true, ThreadCollapsed: true, ThreadRepliesCount: 2,
	}
	for _, w := range []int{20, 30, 40, 50, 60, 80, 120, 200} {
		for _, st := range []RowStyle{{}, {Highlight: true}} {
			row := view.Row(e, w, 3, st)
			if got := terminal.Cells(row.Plain()); got > w {
				t.Errorf("width %d %+v: row is %d cells: %q", w, st, got, row.Plain())
			}
			if w >= view.HeaderWidth(w)+len("SUBJMARKER") {
				if got, want := runeWidthBefore(row.Plain(), "SUBJMARKER"), view.HeaderWidth(w); got != want {
					t.Errorf("width %d: subject at cell %d, want header %d: %q", w, got, want, row.Plain())
				}
			}
		}
	}
}

// The generalised narrow-pane rule drops size first, then number, then
// thread, each only while the subject is still under its 16-cell minimum.
// The classic view at the same widths drops only size (pinned above):
// below 66 cells a general view and the classic view part company.
func TestHeaderWidthNarrowDropOrder(t *testing.T) {
	view := View{
		Name: "custom",
		Columns: []Column{
			{Kind: ColNumber}, {Kind: ColThread}, {Kind: ColFlags}, {Kind: ColIcons},
			{Kind: ColDate}, {Kind: ColSender}, {Kind: ColSize}, {Kind: ColSubject},
		},
	}
	cases := []struct{ width, want int }{
		{74, 58}, // nothing drops: the subject gets exactly 16
		{73, 50}, // size drops (58 -> 50)
		{66, 50}, // size drops, the subject gets exactly 16
		{65, 45}, // number drops too (50 -> 45)
		{61, 45}, // number dropped, the subject gets exactly 16
		{60, 42}, // thread drops too (45 -> 42)
		{42, 42}, // everything droppable dropped, still short
	}
	for _, c := range cases {
		if got := view.HeaderWidth(c.width); got != c.want {
			t.Errorf("width %d: header %d, want %d", c.width, got, c.want)
		}
	}
	if got := ClassicView().HeaderWidth(60); got != 50 {
		t.Errorf("classic width 60: header %d, want 50 (only size drops)", got)
	}

	e := email.Email{
		ID: "m1", Subject: "SUBJMARKER subject", FromRaw: "Alice <alice@example.com>",
		FormattedDate: "11/19/26", Size: 34 * 1024,
	}
	plain := view.Row(e, 60, 1, RowStyle{}).Plain()
	if strings.Contains(plain, "(34K)") {
		t.Errorf("width 60 custom row still shows the size column: %q", plain)
	}
	if got, want := runeWidthBefore(plain, "SUBJMARKER"), view.HeaderWidth(60); got != want {
		t.Errorf("width 60 custom row: subject at cell %d, want header %d: %q", got, want, plain)
	}
}
