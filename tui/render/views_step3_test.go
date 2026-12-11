package render

import (
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/unicodetest"
)

// resolvedKinds are the column kinds of v after Resolve, for listing and
// tagged.
func resolvedKinds(v View, listing []email.Email, tagged func(email.ID) bool) []ColumnKind {
	kinds := make([]ColumnKind, 0)
	for _, c := range v.Resolve(listing, tagged).Columns {
		kinds = append(kinds, c.Kind)
	}
	return kinds
}

func kindsOf(v View) []ColumnKind {
	kinds := make([]ColumnKind, 0, len(v.Columns))
	for _, c := range v.Columns {
		kinds = append(kinds, c.Kind)
	}
	return kinds
}

// A hide-when-empty column drops when no message in the listing has
// anything to show in it, and stays when one does -- decided by the
// renderer itself, tagged marks included.
func TestResolveHidesEmptyColumns(t *testing.T) {
	plain := email.Email{ID: "m1", Subject: "one", FromRaw: "Alice <alice@example.com>", IsRead: true}
	unread := plain
	unread.ID, unread.IsRead = "m2", false
	attached := plain
	attached.ID, attached.HasAttachment = "m3", true
	collapsed := plain
	collapsed.ID, collapsed.ThreadHasReplies, collapsed.ThreadCollapsed = "m4", true, true
	collapsed.ThreadRepliesCount = 2

	compact, _ := BuiltinView("compact")
	cases := []struct {
		name    string
		listing []email.Email
		tagged  func(email.ID) bool
		want    []ColumnKind
	}{
		{"nothing to show", []email.Email{plain}, nil,
			[]ColumnKind{ColDate, ColSender, ColSubject}},
		{"one unread keeps flags", []email.Email{plain, unread}, nil,
			[]ColumnKind{ColFlags, ColDate, ColSender, ColSubject}},
		{"one tagged keeps flags", []email.Email{plain}, func(id email.ID) bool { return id == "m1" },
			[]ColumnKind{ColFlags, ColDate, ColSender, ColSubject}},
		{"one attachment keeps icons", []email.Email{plain, attached}, nil,
			[]ColumnKind{ColIcons, ColDate, ColSender, ColSubject}},
		{"one collapsed thread keeps thread", []email.Email{plain, collapsed}, nil,
			[]ColumnKind{ColThread, ColDate, ColSender, ColSubject}},
		{"everything keeps everything", []email.Email{unread, attached, collapsed}, nil,
			[]ColumnKind{ColThread, ColFlags, ColIcons, ColDate, ColSender, ColSubject}},
	}
	for _, c := range cases {
		if got := resolvedKinds(compact, c.listing, c.tagged); !equalKinds(got, c.want) {
			t.Errorf("%s: resolved kinds %v, want %v", c.name, got, c.want)
		}
	}
}

func equalKinds(a, b []ColumnKind) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The classic view is never resolved: every column stays, empty or not.
func TestResolveNeverTouchesClassic(t *testing.T) {
	plain := email.Email{ID: "m1", Subject: "one", FromRaw: "Alice <alice@example.com>", IsRead: true}
	got := ClassicView().Resolve([]email.Email{plain}, nil)
	if !equalKinds(kindsOf(got), kindsOf(ClassicView())) {
		t.Errorf("classic resolved to %v, want %v", kindsOf(got), kindsOf(ClassicView()))
	}
	if got.HeaderWidth(80) != ClassicView().HeaderWidth(80) {
		t.Errorf("classic header changed under Resolve")
	}
}

// The built-in views, in order, with the columns step 3 defines.
func TestBuiltinViews(t *testing.T) {
	views := BuiltinViews()
	names := make([]string, 0, len(views))
	for _, v := range views {
		names = append(names, v.Name)
	}
	if strings.Join(names, ",") != "classic,compact,senders" {
		t.Fatalf("built-in views %v, want classic,compact,senders", names)
	}
	if !equalKinds(kindsOf(views[0]), []ColumnKind{ColNumber, ColThread, ColFlags, ColIcons, ColDate, ColSender, ColSize, ColSubject}) {
		t.Errorf("classic kinds %v", kindsOf(views[0]))
	}
	compact := views[1]
	if !equalKinds(kindsOf(compact), []ColumnKind{ColThread, ColFlags, ColIcons, ColDate, ColSender, ColSubject}) {
		t.Errorf("compact kinds %v", kindsOf(compact))
	}
	if compact.Columns[3].EffectiveWidth() != 6 {
		t.Errorf("compact date width %d, want 6", compact.Columns[3].EffectiveWidth())
	}
	if compact.Columns[4].EffectiveWidth() != 14 || compact.Columns[4].Form != "short" {
		t.Errorf("compact sender = width %d form %q, want 14 short", compact.Columns[4].EffectiveWidth(), compact.Columns[4].Form)
	}
	senders := views[2]
	if !equalKinds(kindsOf(senders), []ColumnKind{ColFlags, ColIcons, ColDate, ColSender, ColSubject}) {
		t.Errorf("senders kinds %v", kindsOf(senders))
	}
	if senders.Columns[2].EffectiveWidth() != 8 {
		t.Errorf("senders date width %d, want 8", senders.Columns[2].EffectiveWidth())
	}
	if senders.Columns[3].EffectiveWidth() != 32 || senders.Columns[3].Form != "address" {
		t.Errorf("senders sender = width %d form %q, want 32 address", senders.Columns[3].EffectiveWidth(), senders.Columns[3].Form)
	}
	if _, ok := BuiltinView("nope"); ok {
		t.Error("BuiltinView(nope) found a view")
	}
}

// Sender forms in rows: short and address draw what the form says, cut to
// the sender column -- never wider than it, however wide the name or
// address is.
func TestSenderFormsInRows(t *testing.T) {
	bare := email.Email{
		ID: "m1", Subject: "SUBJMARKER", FromRaw: "jane.doe@example.com",
		FormattedDate: "11/19/26", IsRead: true,
	}
	named := bare
	named.FromRaw = unicodetest.Zuzic.Address()
	rtl := bare
	rtl.FromRaw = unicodetest.People[9].Address() // a right-to-left name, too wide for the column
	compact, _ := BuiltinView("compact")
	senders, _ := BuiltinView("senders")

	plain := compact.Row(bare, 80, 1, RowStyle{}).Plain()
	if !strings.Contains(plain, "jane.doe@…") {
		t.Errorf("compact short sender missing in %q", plain)
	}
	if strings.Contains(plain, "example.com") {
		t.Errorf("compact short sender shows the domain: %q", plain)
	}
	if got := compact.Row(named, 80, 1, RowStyle{}).Plain(); !strings.Contains(got, unicodetest.Zuzic.Name) {
		t.Errorf("compact short sender lost the name: %q", got)
	}

	addrRow := senders.Row(bare, 120, 1, RowStyle{}).Plain()
	if !strings.Contains(addrRow, "jane.doe@example.com") {
		t.Errorf("senders address form missing in %q", addrRow)
	}
	if got := senders.Row(named, 120, 1, RowStyle{}).Plain(); strings.Contains(got, unicodetest.Zuzic.Name) {
		t.Errorf("senders address form shows the name: %q", got)
	}

	for _, width := range []int{8, 14, 20, 32} {
		for _, e := range []email.Email{bare, named, rtl} {
			for _, form := range []string{"short", "address"} {
				cell := renderSenderForm(e, false, width, form)
				if cell.Width() > width {
					t.Errorf("sender form %s at width %d is %d cells: %q", form, width, cell.Width(), cell.Plain())
				}
			}
		}
	}
}

// The short date, on a fixed clock: today shows the time, this year the
// month and day, older the year -- only below 8 cells, and a message with
// no time falls back to cutting FormattedDate as it always was.
func TestShortDate(t *testing.T) {
	fixed := time.Date(2026, 11, 19, 15, 4, 0, 0, time.UTC)
	restore := nowFunc
	nowFunc = func() time.Time { return fixed }
	t.Cleanup(func() { nowFunc = restore })

	cases := []struct {
		name  string
		e     email.Email
		width int
		want  string
	}{
		{"today at 6", email.Email{EmailDate: time.Date(2026, 11, 19, 9, 5, 0, 0, time.UTC), FormattedDate: "11/19/26"}, 6, "09:05 "},
		{"this year at 6", email.Email{EmailDate: time.Date(2026, 3, 2, 9, 5, 0, 0, time.UTC), FormattedDate: " 3/ 2/26"}, 6, "Mar 2 "},
		{"older at 6", email.Email{EmailDate: time.Date(2024, 3, 2, 9, 5, 0, 0, time.UTC), FormattedDate: " 3/ 2/24"}, 6, "2024  "},
		{"today at 5 keeps the whole time", email.Email{EmailDate: time.Date(2026, 11, 19, 9, 5, 0, 0, time.UTC)}, 5, "09:05"},
		{"width 8 is unchanged", email.Email{EmailDate: time.Date(2026, 11, 19, 9, 5, 0, 0, time.UTC), FormattedDate: "11/19/26"}, 8, "11/19/26"},
		{"no time falls back to FormattedDate", email.Email{FormattedDate: "11/19/26"}, 6, "/19/26"},
	}
	for _, c := range cases {
		if got := renderDateCell(c.e, false, c.width).Plain(); got != c.want {
			t.Errorf("%s: date cell %q, want %q", c.name, got, c.want)
		}
	}
}

// compact and senders rows fit every total width, and where the subject
// marker fits it starts exactly at the view's header.
func TestBuiltinRowsFitAndSubjectStartsAtHeader(t *testing.T) {
	e := email.Email{
		ID: "m1", Subject: "SUBJMARKER a long subject that will not fit in a narrow pane",
		FromRaw: "jane.doe@averylongdomain.example.com", FormattedDate: "11/19/26",
		EmailDate: time.Date(2026, 11, 19, 9, 5, 0, 0, time.UTC), Size: 34 * 1024,
		HasAttachment: true, IsRead: true,
	}
	for _, view := range BuiltinViews()[1:] {
		for _, w := range []int{40, 60, 80, 120} {
			for _, st := range []RowStyle{{}, {Highlight: true}} {
				row := view.Row(e, w, 3, st)
				if got := row.Width(); got > w {
					t.Errorf("%s width %d %+v: row is %d cells: %q", view.Name, w, st, got, row.Plain())
				}
				if w >= view.HeaderWidth(w)+len("SUBJMARKER") {
					if got, want := runeWidthBefore(row.Plain(), "SUBJMARKER"), view.HeaderWidth(w); got != want {
						t.Errorf("%s width %d: subject at cell %d, want header %d: %q", view.Name, w, got, want, row.Plain())
					}
				}
			}
		}
	}
}
