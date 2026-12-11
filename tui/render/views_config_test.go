package render

import (
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
)

// The width ranges are declared twice on purpose: cfg_g validates
// list_views without importing tui/render, and this package draws without
// knowing cfg_g's validation. This test is the coupling between the two
// tables -- change a kind's default, range or fixedness in either place
// and it fails here until the other follows.
func TestListViewColumnRangesInCfgAgreeWithRenderColumnSpecs(t *testing.T) {
	renderKinds := make([]string, 0, len(columnSpecs))
	for kind := range columnSpecs {
		renderKinds = append(renderKinds, string(kind))
	}
	slices.Sort(renderKinds)
	if got := cfg_g.ListViewColumnKinds(); !slices.Equal(got, renderKinds) {
		t.Fatalf("cfg_g kinds %v, render kinds %v: the two tables have parted company", got, renderKinds)
	}
	for kind, spec := range columnSpecs {
		rng, ok := cfg_g.ListViewColumnRangeFor(string(kind))
		if !ok {
			t.Fatalf("cfg_g has no range for %s", kind)
		}
		if rng.Def != spec.def || rng.Min != spec.min || rng.Max != spec.max || rng.Fixed != spec.fixed {
			t.Errorf("%s: cfg_g range %+v, render spec %+v (def/min/max/fixed must agree)", kind, rng, spec)
		}
	}
}

// A sender wider than its column is cut with an ellipsis in a non-classic
// view, as a subject is, and fits the column. The classic view's cut is
// unchanged -- no ellipsis (its golden rows pin it byte for byte).
func TestSenderCutShowsEllipsisOnlyOutsideClassic(t *testing.T) {
	e := email.Email{
		ID: "m1", Subject: "report",
		FromRaw: "Alexandra Konstantinopolous <alexandra@example.com>", IsRead: true,
	}
	cell := renderSenderWithEllipsis(e, false, 14, "name")
	if got := cell.Width(); got > 14 {
		t.Errorf("ellipsis sender cell is %d cells at width 14: %q", got, cell.Plain())
	}
	if got := strings.TrimSpace(cell.Plain()); !strings.HasSuffix(got, "…") || !strings.Contains(got, "Alexandra Kon") {
		t.Errorf("ellipsis sender cell %q, want the name's start ending in …", got)
	}

	classicCell := renderSenderForm(e, false, 14, "name")
	if got := strings.TrimSpace(classicCell.Plain()); strings.Contains(got, "…") {
		t.Errorf("classic sender cell %q gained an ellipsis; classic must stay byte-identical", got)
	}
	if got := strings.TrimSpace(classicCell.Plain()); got != "Alexandra Kons" {
		t.Errorf("classic sender cell %q, want the plain 14-cell cut", got)
	}

	compact, _ := BuiltinView("compact")
	if plain := compact.Row(e, 80, 1, RowStyle{}).Plain(); !strings.Contains(plain, "Alexandra Kon…") {
		t.Errorf("compact row lacks the ellipsised sender:\n%q", plain)
	}
	if plain := ClassicView().Row(e, 120, 1, RowStyle{}).Plain(); strings.Contains(plain, "…") {
		t.Errorf("classic row gained an ellipsis:\n%q", plain)
	}
}

// A right-to-left sender cut with an ellipsis keeps the cut in reading
// order: the name's first words survive (in display order) and its last
// word is the part cut away, the ellipsis put at the logical end before
// reordering, as renderSubject does.
func TestSenderEllipsisCutsRtlInReadingOrder(t *testing.T) {
	logical := "אבגדה וזחטי כלמנס עפצקר שתאבג"
	e := email.Email{ID: "m1", Subject: "plan", FromRaw: logical + " <a@example.com>"}
	cell := renderSenderWithEllipsis(e, false, 14, "name")
	if got := cell.Width(); got > 14 {
		t.Errorf("right-to-left sender cell is %d cells at width 14: %q", got, cell.Plain())
	}
	if !strings.Contains(cell.Plain(), "…") {
		t.Errorf("right-to-left sender cell has no ellipsis: %q", cell.Plain())
	}
	if first := email.BidiDisplay("אבגדה"); !strings.Contains(cell.Plain(), first) {
		t.Errorf("sender column lost the name's first word (visual %q):\n%q", first, cell.Plain())
	}
	if last := email.BidiDisplay("שתאבג"); strings.Contains(cell.Plain(), last) {
		t.Errorf("sender column kept the name's last word (visual %q) over its first:\n%q", last, cell.Plain())
	}
}

// ViewFromConfig builds the drawn view: an unknown kind is skipped by
// layout, an out-of-range width is clamped by EffectiveWidth, and a
// missing subject is appended at the end -- the row then fits its width
// and shows the subject.
func TestViewFromConfigDrawsSafely(t *testing.T) {
	view := ViewFromConfig(cfg_g.ListView{
		Name: "triage",
		Columns: []cfg_g.ListViewColumn{
			{Kind: "bogus"},
			{Kind: "sender", Width: 99, Form: "wide"},
		},
	})
	if got := view.Columns[len(view.Columns)-1].Kind; got != ColSubject {
		t.Fatalf("last column %q, want subject appended", got)
	}
	sender := view.Columns[1]
	if got := sender.EffectiveWidth(); got != 40 {
		t.Errorf("sender width 99 clamped to %d, want its maximum 40", got)
	}
	e := email.Email{
		ID: "m1", Subject: "SUBJMARKER here",
		FromRaw: "Alexandra Konstantinopolous Featherstonehaugh-Willoughby <alexandra@example.com>", IsRead: true,
	}
	row := view.Row(e, 80, 1, RowStyle{})
	if got := row.Width(); got > 80 {
		t.Errorf("row is %d cells at total width 80: %q", got, row.Plain())
	}
	if !strings.Contains(row.Plain(), "SUBJMARKER") {
		t.Errorf("row lost its subject:\n%q", row.Plain())
	}
	if !strings.Contains(row.Plain(), "…") {
		t.Errorf("row's cut sender has no ellipsis (unknown form draws as name):\n%q", row.Plain())
	}
}
