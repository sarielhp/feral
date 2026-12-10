package render

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
)

func TestRenderEmailRow_ColumnOrder(t *testing.T) {
	theme := NewDefaultTheme()
	e := email.Email{
		ID:            "msg100",
		Subject:       "Invoice Report",
		FromRaw:       "Alice <alice@example.com>",
		FormattedDate: "12:00",
		IsRead:        false,
		HasAttachment: true,
	}

	row := EmailRow(e, 80, 20, 1, theme, false, false)
	rowPlain := row.Plain()

	// Order must be counter, sep, nBadge, sep, date, sep, sender, sep, count, sep, subj
	// Counter is "   1", nBadge has "N" and "📎"
	counterIdx := strings.Index(rowPlain, "   1")
	badgeIdx := strings.Index(rowPlain, "N")
	attIdx := strings.Index(rowPlain, "📎")
	dateIdx := strings.Index(rowPlain, "12:00")
	senderIdx := strings.Index(rowPlain, "Alice")
	subjIdx := strings.Index(rowPlain, "Invoice Report")

	if counterIdx == -1 || badgeIdx == -1 || attIdx == -1 || dateIdx == -1 || senderIdx == -1 || subjIdx == -1 {
		t.Fatalf("missing expected column content in rendered row: %q", rowPlain)
	}

	if !(counterIdx < badgeIdx && badgeIdx < dateIdx && dateIdx < senderIdx && senderIdx < subjIdx) {
		t.Errorf("column order mismatch: counter=%d, badge=%d, date=%d, sender=%d, subj=%d. Row: %q",
			counterIdx, badgeIdx, dateIdx, senderIdx, subjIdx, rowPlain)
	}
}

func TestRenderEmailRowTagged(t *testing.T) {
	theme := NewDefaultTheme()
	e := email.Email{
		ID:            "msg100",
		Subject:       "Invoice Report",
		FromRaw:       "Alice <alice@example.com>",
		FormattedDate: "12:00",
		IsRead:        true,
	}

	rowUntagged := EmailRowTagged(e, 80, 20, 1, theme, false, false, false)
	rowTagged := EmailRowTagged(e, 80, 20, 1, theme, false, false, true)

	if strings.Contains(rowUntagged.Plain(), "*") {
		t.Errorf("untagged row should not contain '*', got %q", rowUntagged.Plain())
	}
	if !strings.Contains(rowTagged.Plain(), "*") {
		t.Errorf("tagged row must contain '*' in badge, got %q", rowTagged.Plain())
	}
}

func TestRenderEmailRow_AccountBadge(t *testing.T) {
	theme := NewDefaultTheme()
	e := email.Email{
		ID:            "msg200",
		Account:       "Work",
		Subject:       "Quarterly Review",
		FromRaw:       "Boss <boss@example.com>",
		FormattedDate: "13:00",
		IsRead:        true,
	}

	// No badge configured: the account's initial.
	row := EmailRow(e, 80, 40, 1, theme, false, false)
	if !strings.Contains(row.Plain(), "W  Quarterly Review") {
		t.Errorf("expected 'W  Quarterly Review' in row, got %q", row.Plain())
	}

	// A configured badge replaces it, and an emoji's double width does not
	// shift the row: it is exactly as wide as the one with a letter.
	e.AccountBadge = "💼"
	emojiRow := EmailRow(e, 80, 40, 1, theme, false, false)
	if !strings.Contains(emojiRow.Plain(), "💼 Quarterly Review") {
		t.Errorf("expected the configured badge in row, got %q", emojiRow.Plain())
	}
	if emojiRow.Width() != row.Width() {
		t.Errorf("emoji badge changed the row width: %d, want %d", emojiRow.Width(), row.Width())
	}
}

// Accounts are told apart by colour: each position in the configuration gets
// its own, and the palette repeats rather than running out.
func TestAccountColorDistinguishesAccounts(t *testing.T) {
	badgeFg := func(idx int) ColorID {
		e := email.Email{Account: "Work", AccountIndex: idx, Subject: "s"}
		for _, seg := range renderSubject(e, 40, false).Segments {
			if strings.TrimSpace(seg.Text) == "W" {
				return seg.Fg
			}
		}
		t.Fatalf("no badge segment for account %d", idx)
		return ColorDefault
	}
	seen := map[ColorID]bool{}
	for idx := range accountColors {
		fg := badgeFg(idx)
		if seen[fg] {
			t.Errorf("account %d reuses colour %d", idx, fg)
		}
		seen[fg] = true
		if NewDefaultTheme().Get(fg) == NewDefaultTheme().Get(ColorFg) && fg != ColorFg {
			t.Errorf("account colour %d has no theme entry", fg)
		}
	}
	if badgeFg(accountColors) != badgeFg(0) {
		t.Errorf("the palette should wrap after %d accounts", accountColors)
	}
}

// A row from a Sent folder shows the recipient, marked, in the sender column; a
// received row shows the sender.
func TestRenderSenderShowsRecipientForAuthoredMail(t *testing.T) {
	sent := email.Email{FromRaw: "Me <me@example.com>", ToRaw: "Bob <bob@example.com>", IsAuthored: true}
	got := renderSender(sent, false).Plain()
	if !strings.Contains(got, email.RecipientMarker+"Bob") {
		t.Errorf("authored sender column = %q; want the marked recipient", got)
	}
	if strings.Contains(got, "me@example.com") {
		t.Errorf("authored sender column = %q; still shows the sender", got)
	}

	received := email.Email{FromRaw: "Alice <alice@example.com>", ToRaw: "Me <me@example.com>"}
	if got := renderSender(received, false).Plain(); !strings.Contains(got, "Alice") {
		t.Errorf("received sender column = %q; want the sender", got)
	}
}

// A message from a list carries the list's tag ahead of its subject, inside
// the subject column, so the columns before it keep their place and a row
// still fits its width. A subject that already names the list is not tagged
// twice.
func TestRenderEmailRowListBadge(t *testing.T) {
	theme := NewDefaultTheme()
	plain := email.Email{ID: "m1", Subject: "release plan", FromRaw: "Alice <alice@example.com>", FormattedDate: "12:00"}
	listed := plain
	listed.ListID = "dev.lists.example.org"

	plainRow := EmailRow(plain, 80, 30, 1, theme, false, false).Plain()
	listedRow := EmailRow(listed, 80, 30, 1, theme, false, false).Plain()
	if !strings.Contains(listedRow, "[dev] release plan") {
		t.Errorf("list row = %q, want the [dev] tag before the subject", listedRow)
	}
	if strings.Contains(plainRow, "[dev]") {
		t.Errorf("a message from no list was tagged: %q", plainRow)
	}
	if strings.Index(listedRow, "[dev]") != strings.Index(plainRow, "release plan") {
		t.Errorf("the tag moved the subject column: %q vs %q", listedRow, plainRow)
	}
	for _, width := range []int{80, 60} {
		row := EmailRow(listed, width, 30, 1, theme, true, false)
		if got := row.Width(); got > width {
			t.Errorf("width %d: row is %d cells wide", width, got)
		}
	}

	tagged := listed
	tagged.Subject = "[DEV] release plan"
	if row := EmailRow(tagged, 80, 30, 1, theme, false, false).Plain(); strings.Count(strings.ToLower(row), "[dev]") != 1 {
		t.Errorf("a subject carrying the tag was tagged again: %q", row)
	}
}

func TestEndOfMsgGreenNarrowWidths(t *testing.T) {
	theme := NewDefaultTheme()
	for _, w := range []int{-5, 0, 1, 5, 19, 20, 40} {
		out := EndOfMsgGreen(w, theme)
		if w <= 0 && out != "" {
			t.Errorf("width=%d: got %q, want empty", w, out)
		}
		if w > 0 && out == "" {
			t.Errorf("width=%d: got empty output", w)
		}
		if w >= 2 && !strings.Contains(out, "<") {
			t.Errorf("width=%d: unexpected output %q", w, out)
		}
	}
}

func TestColoredStringRenderAndTruncate(t *testing.T) {
	theme := NewDefaultTheme()
	cs := ColoredString{Segments: []Segment{
		{Text: "hello 世界", Fg: ColorSubject, Bg: ColorBg},
		{Text: " tail", Fg: ColorDefault, Bg: ColorDefault, Strike: true},
	}}
	rendered := cs.Render(theme)
	if !strings.Contains(rendered, "hello 世界") || !strings.Contains(rendered, "\x1b[9m tail\x1b[29m") {
		t.Fatalf("unexpected Render output: %q", rendered)
	}
	left := Plain("abcdef").TruncateLeft(3)
	if left.Plain() != "def" {
		t.Errorf("TruncateLeft(3) = %q, want def", left.Plain())
	}
	right := Plain("abcdef").TruncateRight(3)
	if right.Plain() != "abc" {
		t.Errorf("TruncateRight(3) = %q, want abc", right.Plain())
	}
	to := ColoredString{Segments: []Segment{{Text: "abc"}, {Text: "def"}}}.TruncateTo(4)
	if to.Plain() != "abcd" {
		t.Errorf("TruncateTo(4) = %q, want abcd", to.Plain())
	}
}

// A subject cut to its column always ends with an ellipsis and never
// with a space before it, whatever the cut lands on.
func TestRenderSubject_TruncatedEndsWithEllipsisNoTrailingSpace(t *testing.T) {
	e := email.Email{Subject: "alpha beta gamma delta epsilon"}
	got := renderSubject(e, 12, false).Plain()
	if !strings.HasSuffix(got, "…") {
		t.Errorf("truncated subject %q does not end with …", got)
	}
	if strings.HasSuffix(strings.TrimSuffix(got, "…"), " ") {
		t.Errorf("truncated subject %q has a trailing space before its ellipsis", got)
	}
}

// A cut through a digit run in a right-to-left subject backs off to
// before the run instead of showing a mangled fragment of the time.
func TestRenderSubject_RightToLeftCutDoesNotSplitDigitRun(t *testing.T) {
	e := email.Email{Subject: "פגישה ב-10:30 about the Q3 report (גרסה 2)"}
	got := renderSubject(e, 11, false).Plain()
	if strings.Contains(got, "10") {
		t.Errorf("row %q shows a fragment of the split 10:30", got)
	}
	if !strings.Contains(got, email.BidiDisplay("פגישה")) {
		t.Errorf("row %q lost the subject's first word", got)
	}
	if !strings.Contains(got, "…") {
		t.Errorf("row %q does not mark the cut with …", got)
	}
}

// TestRenderSubject_RightToLeftKeepsItsFirstWords: a Hebrew subject too long
// for its column keeps the words it starts with -- drawn at the right, where
// a right-to-left reader begins -- and loses its end. Reordered first and cut
// after, the row showed the end of the sentence and dropped its start.
func TestRenderSubject_RightToLeftKeepsItsFirstWords(t *testing.T) {
	e := email.Email{Subject: "פגישה ב-10:30 about the Q3 report (גרסה 2)"}
	var b strings.Builder
	for _, seg := range renderSubject(e, 16, false).Segments {
		b.WriteString(seg.Text)
	}
	got := b.String()
	if !strings.Contains(got, email.BidiDisplay("פגישה")) {
		t.Errorf("row %q lost the subject's first word", got)
	}
	if strings.Contains(got, email.BidiDisplay("גרסה")) {
		t.Errorf("row %q kept the subject's last word over its first", got)
	}
}
