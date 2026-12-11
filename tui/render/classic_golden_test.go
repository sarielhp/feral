package render

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/unicodetest"
)

// classicGoldenCase is one message-and-style pair the classic view is pinned
// against. The golden rows in testdata/classic_rows.golden were generated
// once, before the column refactor, from the pre-refactor EmailRowStyled
// at each caller's subjWidth (width - IndexHeaderWidth(width)); the
// generator that wrote them was a one-off and is gone, so the comparison
// stays meaningful afterwards: a changed segment, colour or cell is a
// visible change.
type classicGoldenCase struct {
	name  string
	e     email.Email
	idx   int
	style RowStyle
}

// classicGoldenWidths are the widths the classic view is pinned at, from a
// pane too narrow for the header to a wide terminal.
var classicGoldenWidths = []int{20, 30, 40, 50, 60, 70, 80, 100, 120, 200}

// classicGoldenRow is one pinned row: its plain text and every styled
// segment, as one JSON line in the golden file.
type classicGoldenRow struct {
	Name      string    `json:"name"`
	Width     int       `json:"width"`
	Idx       int       `json:"idx"`
	Highlight bool      `json:"highlight"`
	Ghosted   bool      `json:"ghosted"`
	Tagged    bool      `json:"tagged"`
	Plain     string    `json:"plain"`
	Segments  []Segment `json:"segments"`
}

// classicGoldenCases is the fixture set: plain, unread, flagged, icons, a
// collapsed thread, long / Hebrew / CJK senders and subjects, a huge size,
// badges, and the ghosted, tagged and highlighted styles. Every address is
// on a reserved example domain or from unicodetest.
func classicGoldenCases() []classicGoldenCase {
	base := email.Email{
		ID: "m1", Subject: "Quarterly report planning", FromRaw: "Alice <alice@example.com>",
		FormattedDate: "11/19/26", Size: 34 * 1024, IsRead: true,
	}
	unread := base
	unread.IsRead = false
	unread.Subject = "Action needed today"
	flagged := base
	flagged.Flagged = true
	attachment := base
	attachment.HasAttachment = true
	attachment.IsRead = false
	attachment.IsReplied = true
	calendar := base
	calendar.HasICS = true
	collapsed := base
	collapsed.ThreadHasReplies = true
	collapsed.ThreadCollapsed = true
	collapsed.ThreadRepliesCount = 3
	collapsed.ThreadHiddenUnread = true
	collapsed.ThreadSenderSummary = "Alice, Bob and 2 others"
	collapsed.Subject = "Re: Quarterly report planning"
	longSender := base
	longSender.FromRaw = "Alexandra Konstantinopolous <alexandra.konstantinopolous@averylongdomain.example.org>"
	longSender.FormattedDate = "2026-11-19 12:34"
	longSender.Subject = "A very long subject line that keeps going and going and going"
	hebrewSender := base
	hebrewSender.FromRaw = unicodetest.People[9].Address()
	hebrewSender.Subject = "פגישה ב-10:30 about the report"
	cjkSubject := base
	cjkSubject.FromRaw = unicodetest.People[13].Address()
	cjkSubject.Subject = "会議の資料を確認してくださいこれは長い件名のテストです"
	hugeSize := base
	hugeSize.Size = 1234567890123
	spamBadge := base
	spamBadge.IsSpam = true
	listBadge := base
	listBadge.ListID = "dev.lists.example.org"
	listBadge.Subject = "release plan for next week"
	accountBadge := base
	accountBadge.Account = "Work"
	accountBadge.AccountBadge = "💼"
	threadDepth := base
	threadDepth.ThreadDepth = 3
	threadDepth.Subject = "Re: Re: Quarterly report planning"
	return []classicGoldenCase{
		{"plain", base, 1, RowStyle{}},
		{"unread", unread, 2, RowStyle{}},
		{"flagged", flagged, 3, RowStyle{}},
		{"attachment", attachment, 4, RowStyle{}},
		{"calendar-icon", calendar, 5, RowStyle{}},
		{"collapsed-thread", collapsed, 7, RowStyle{}},
		{"long-sender", longSender, 123, RowStyle{}},
		{"hebrew-sender", hebrewSender, 6, RowStyle{}},
		{"cjk-subject", cjkSubject, 8, RowStyle{}},
		{"huge-size", hugeSize, 1000, RowStyle{}},
		{"spam-badge", spamBadge, 9, RowStyle{}},
		{"list-badge", listBadge, 10, RowStyle{}},
		{"account-badge", accountBadge, 11, RowStyle{}},
		{"thread-depth", threadDepth, 12, RowStyle{}},
		{"ghosted", base, 13, RowStyle{Ghosted: true}},
		{"tagged", base, 14, RowStyle{Tagged: true}},
		{"highlighted", attachment, 15, RowStyle{Highlight: true}},
		{"highlighted-tagged", base, 16, RowStyle{Highlight: true, Tagged: true}},
	}
}

const classicGoldenPath = "testdata/classic_rows.golden"

// TestClassicRowMatchesGolden pins the classic view byte-for-byte: at
// every golden width, ClassicView().Row must reproduce the segments and
// plain text the pre-refactor EmailRowStyled produced.
func TestClassicRowMatchesGolden(t *testing.T) {
	cases := map[string]classicGoldenCase{}
	for _, c := range classicGoldenCases() {
		cases[c.name] = c
	}
	data, err := os.ReadFile(classicGoldenPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) != len(cases)*len(classicGoldenWidths) {
		t.Fatalf("golden has %d rows, want %d cases x %d widths",
			len(lines), len(cases), len(classicGoldenWidths))
	}
	view := ClassicView()
	for _, line := range lines {
		var rec classicGoldenRow
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatal(err)
		}
		c, ok := cases[rec.Name]
		if !ok {
			t.Fatalf("golden row for unknown case %q", rec.Name)
		}
		style := RowStyle{Highlight: rec.Highlight, Ghosted: rec.Ghosted, Tagged: rec.Tagged}
		got := view.Row(c.e, rec.Width, rec.Idx, style)
		if got.Plain() != rec.Plain {
			t.Errorf("%s width %d plain:\n got %q\nwant %q", rec.Name, rec.Width, got.Plain(), rec.Plain)
		}
		if !segmentsEqual(got.Segments, rec.Segments) {
			t.Errorf("%s width %d segments:\n got %+v\nwant %+v", rec.Name, rec.Width, got.Segments, rec.Segments)
		}
	}
}

// segmentsEqual reports whether two segment lists are identical, segment
// for segment: text, colours and strikethrough alike.
func segmentsEqual(a, b []Segment) bool {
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
