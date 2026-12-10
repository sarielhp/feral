package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"github.com/sarielhp/feral/calendar"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"
	"github.com/sarielhp/feral/unicodetest"

	tea "github.com/charmbracelet/bubbletea"
)

// fixEHebrew is the invented Hebrew correspondent: right-to-left,
// vowel marks and a maqaf, on a reserved .example address.
var fixEHebrew = unicodetest.People[9]

// fixEFirstWord is the visual (reordered) form of name's first word:
// a Hebrew run drawn by the terminal in the order it receives it.
func fixEFirstWord(name string) string {
	return email.BidiDisplay(strings.Fields(name)[0])
}

// fixELineWith returns the first line of out holding sub.
func fixELineWith(t *testing.T, out, sub string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, sub) {
			return line
		}
	}
	t.Fatalf("no line holds %q:\n%s", sub, out)
	return ""
}

// fixEAssertCleanCells fails when line still holds a control a sender
// put in a subject: a line break, tab, CR or an explicit bidi control.
func fixEAssertCleanCells(t *testing.T, what, line string) {
	t.Helper()
	for _, bad := range []string{"\t", "\r", "\u202a", "\u202e", "\u2066"} {
		if strings.Contains(line, bad) {
			t.Errorf("%s still holds control %q: %q", what, bad, line)
		}
	}
}

// Item 5 (subjcontrols): a subject keeps LF/CR/TAB and bidi controls
// after parsing, and the list's subject cell drew them verbatim, so
// one row split across lines. The cell sanitizes the line, cuts and
// reorders for display.
func TestSubjectCellSanitizesControls(t *testing.T) {
	subject := fixEHebrew.Name + "\nsecond\tline\r\nthird\u202e tail"
	e := email.Email{ID: "m1", Subject: subject, FromRaw: "A <a@example.com>", FormattedDate: "12:00"}
	row := render.EmailRowStyled(e, 120, 60, 1, render.RowStyle{}).Plain()
	if strings.Contains(row, "\n") || strings.Contains(row, "\r") || strings.Contains(row, "\t") {
		t.Errorf("row holds a subject line break or tab:\n%q", row)
	}
	fixEAssertCleanCells(t, "subject cell", row)
	if !strings.Contains(row, fixEFirstWord(fixEHebrew.Name)) {
		t.Errorf("row lost the Hebrew subject's first word in visual order %q:\n%q", fixEFirstWord(fixEHebrew.Name), row)
	}
}

// Item 6 (splitdivider): the split-view divider drew the raw subject,
// so a newline in it split the divider and an unreordered Hebrew
// subject read mirrored. Sanitize, cut in reading order, reorder.
func TestSplitDividerSanitizesSubject(t *testing.T) {
	m := newTuiModel(nil, "", nil)
	m.splitPreview = true
	m.width, m.height = 80, 24
	m.emails = []email.Email{
		{ID: "1", Subject: fixEHebrew.Name + "\nbroken\t\u202e tail", FromEmail: "a@example.com", EmailDate: time.Now()},
		{ID: "2", Subject: "Second Message", FromEmail: "b@example.com", EmailDate: time.Now()},
	}
	m.eIdx = 0
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	line := fixELineWith(t, stripANSI(m.View()), "[Preview:")
	fixEAssertCleanCells(t, "split divider", line)
	if !strings.Contains(line, fixEFirstWord(fixEHebrew.Name)) {
		t.Errorf("divider lost the subject's first word in visual order:\n%q", line)
	}
	if strings.Count(line, "─") < 10 {
		t.Errorf("divider was split before it could be drawn across:\n%q", line)
	}
}

// Item 7 (attlisttitle): the attachment list's title cut the subject
// with terminal.Truncate only, so controls and an unreordered Hebrew
// subject reached the terminal.
func TestAttachmentListTitleSanitizesSubject(t *testing.T) {
	m := twoMessageList(t)
	m.emails[0].Subject = fixEHebrew.Name + "\nbroken\t\u202e tail"
	m.rawEmails[0].Subject = m.emails[0].Subject
	m.attachments = []email.Attachment{{Filename: "notes.txt", ContentType: "text/plain", Data: []byte("x")}}

	out := m.renderAttachmentListMenu()
	line := fixELineWith(t, stripANSI(out), "ATTACHMENTS")
	fixEAssertCleanCells(t, "attachment title", line)
	if !strings.Contains(line, fixEFirstWord(fixEHebrew.Name)) {
		t.Errorf("title lost the subject's first word in visual order:\n%q", line)
	}
}

// Item 8 (summarysubject): the thread summary's header drew the raw
// subject while the body is SanitizeText'd, so a newline broke the
// header. Sanitize, cut to width, reorder.
func TestSummaryHeaderSanitizesSubject(t *testing.T) {
	m := twoMessageList(t)
	m.summarySubject = fixEHebrew.Name + "\nbroken\t\u202e tail"
	m.summaryContent = "A short summary."
	m.summaryFrom = "A <a@example.com>"

	out := renderSummaryOverlay(m)
	line := fixELineWith(t, stripANSI(out), "Subject:")
	fixEAssertCleanCells(t, "summary header", line)
	if !strings.Contains(line, fixEFirstWord(fixEHebrew.Name)) {
		t.Errorf("summary header lost the subject's first word in visual order:\n%q", line)
	}
}

// Item 9 (screenerrtl): screener rows sanitized and fitted the sender
// and subject but never reordered them, so Hebrew read mirrored in
// the ;n screen. The cells are BidiCells: cut, reorder, pad.
func TestScreenerRowReordersRTL(t *testing.T) {
	m := twoMessageList(t)
	g := screenerGroup{
		name:          fixEHebrew.Name,
		addr:          fixEHebrew.Email,
		ids:           []email.ID{"s1"},
		newestSubject: fixEHebrew.Name + " — plan",
	}
	row := stripANSI(screenerRow(g, false, 30, 5, 30, m))
	fixEAssertCleanCells(t, "screener row", row)
	if !strings.Contains(row, fixEFirstWord(fixEHebrew.Name)) {
		t.Errorf("screener row lost the sender's first word in visual order:\n%q", row)
	}
	if logical := strings.Fields(fixEHebrew.Name)[0]; strings.Contains(row, logical) && fixEFirstWord(fixEHebrew.Name) != logical {
		t.Errorf("screener row kept the sender in logical order:\n%q", row)
	}
	if got := terminal.Cells(row); got > 2+30+1+5+1+30 {
		t.Errorf("screener row is %d cells wide, want at most the fitted columns (%d):\n%q", got, 2+30+1+5+1+30, row)
	}
}

// Item 10 (icsfields/icsdesc): the invitation modal's fields reached
// the terminal escape-stripped only -- bidi controls, tabs and an
// unreordered Hebrew summary survive the parser -- and its
// description was only wrapped. The fields are sanitized lines cut
// and reordered; the description is sanitized text, wrapped, each
// line reordered.
func TestICSFieldsAndDescriptionSanitized(t *testing.T) {
	ev := &calendar.ICSEvent{
		Summary:   fixEHebrew.Name + "\nbroken\t\u202e tail",
		Location:  fixEHebrew.Name + "\troom",
		Organizer: fixEHebrew.Address(),
		Attendees: []string{fixEHebrew.Address() + "\u202e"},
	}
	plain := lipgloss.NewStyle()
	joined := strings.Join(renderICSEventFields(ev, plain, plain, lipgloss.Color("")), "\n")
	fixEAssertCleanCells(t, "ICS fields", joined)
	if strings.Contains(joined, "\nbroken") {
		t.Errorf("ICS fields kept the summary's line break as its own line:\n%q", joined)
	}
	if !strings.Contains(joined, fixEFirstWord(fixEHebrew.Name)) {
		t.Errorf("ICS fields lost the summary's first word in visual order:\n%q", joined)
	}
}

// A crafted invitation whose fields and description carry a Hebrew
// name, a tab and an explicit bidi override, as a sender writes them.
func fixEICSAttachment() email.Attachment {
	data := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//x//x//EN\r\nBEGIN:VEVENT\r\n" +
		"UID:u1@example.com\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260102T100000Z\r\nDTEND:20260102T110000Z\r\n" +
		"SUMMARY:" + fixEHebrew.Name + "\t\u202e tail\r\n" +
		"LOCATION:" + fixEHebrew.Name + "\r\n" +
		"ORGANIZER;CN=" + fixEHebrew.Name + ":mailto:" + fixEHebrew.Email + "\r\n" +
		"ATTENDEE;CN=" + fixEHebrew.Name + ":mailto:" + fixEHebrew.Email + "\r\n" +
		"DESCRIPTION:" + fixEHebrew.Name + "\\nsecond line\t\u202e end\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"
	return email.Attachment{Filename: "invite.ics", ContentType: "text/calendar", Data: []byte(data)}
}

// Item 10 (icsdesc), both description surfaces: the graphic preview
// wrapped description lines only, and the ICS modal's viewport did
// the same, so bidi controls reached the terminal and Hebrew was
// never reordered. Sanitize the text, wrap, reorder each line.
func TestICSDescriptionSanitized(t *testing.T) {
	m := twoMessageList(t)
	m.width, m.height = 100, 30
	att := fixEICSAttachment()

	preview := stripANSI(renderICSAttachmentPreview(m, att, 80))
	fixEAssertCleanCells(t, "ICS graphic preview", preview)
	if !strings.Contains(preview, fixEFirstWord(fixEHebrew.Name)) {
		t.Errorf("ICS graphic preview lost the description's first word in visual order:\n%s", preview)
	}

	m.openICSViewer(att)
	desc := m.icsVp.View()
	fixEAssertCleanCells(t, "ICS modal description", desc)
	if !strings.Contains(desc, fixEFirstWord(fixEHebrew.Name)) {
		t.Errorf("ICS modal description lost its first word in visual order:\n%s", desc)
	}
}

// Item 10 (icsfields), the detail card: its fields were wrapped and
// reordered but never sanitized, so a tab or newline in a summary
// split the card's line. The card sanitizes each value.
func TestICSDetailCardSanitizesFields(t *testing.T) {
	m := newDetailModel(t, 80, 24, "INBOX", nil)
	ev := &calendar.ICSEvent{
		Summary:     fixEHebrew.Name + "\nbroken\t\u202e tail",
		Location:    "Room " + fixEHebrew.Name,
		Organizer:   fixEHebrew.Address(),
		StartParsed: time.Date(2026, 8, 28, 10, 0, 0, 0, time.UTC),
		EndParsed:   time.Date(2026, 8, 28, 11, 0, 0, 0, time.UTC),
		Attendees:   []string{fixEHebrew.Address()},
	}

	card := stripANSI(renderDetailICSEventCard(m, ev, 80))
	fixEAssertCleanCells(t, "ICS detail card", card)
	// The unsanitized newline and tab survive into BidiDisplay, which
	// then reverses the words after the break letter by letter
	// ("broken" drawn as "nekorb"): each word must survive whole.
	for _, word := range []string{"broken", "tail"} {
		if !strings.Contains(card, word) {
			t.Errorf("ICS card mangled the summary's %q (its newline was not sanitized before reordering):\n%s", word, card)
		}
	}
	if !strings.Contains(card, fixEFirstWord(fixEHebrew.Name)) {
		t.Errorf("ICS card lost the summary's first word in visual order:\n%s", card)
	}
}

// Item 11 (composepad): compose header labels were padded with %-9s
// after styling, which counts the styling escapes as runes, so under
// any colour profile the padding vanished and values misaligned.
// The plain label is fitted first, then styled.
func TestComposeHeaderLabelsPaddedByCells(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prev)

	m, _, _ := setupTestComposeModel(t, false)
	m.mode = modeCompose
	m.compose = &composeState{
		AccountIndex: 0,
		AccountName:  "Personal",
		From:         "user@personal.com",
		To:           "to@example.com",
		Cc:           "cc@example.com",
		Bcc:          "bcc@example.com",
		Subject:      "A subject",
		Body:         "Body",
	}

	want := []struct{ line, value string }{
		{"From:", "user@personal.com"},
		{"To:", "to@example.com"},
		{"Cc:", "cc@example.com"},
		{"Bcc:", "bcc@example.com"},
		{"Subject:", "A subject"},
	}
	lines := renderComposeHeaderFields(m)
	if len(lines) < len(want) {
		t.Fatalf("header fields = %d lines, want at least %d", len(lines), len(want))
	}
	for i, w := range want {
		line := stripANSI(lines[i])
		col := strings.Index(line, w.value)
		if col != 11 {
			t.Errorf("%s value starts at byte %d of %q, want 11 (1 space + 9-cell label + 1 space)", w.line, col, line)
		}
	}
}

// An RTL display name in an address header is drawn name then
// address, like an LTR one: reordering the whole "Name <address>"
// line as one RTL paragraph put the address first.
func TestHeaderRows_RTLNameBeforeAddress(t *testing.T) {
	m := newTuiModel(nil, "INBOX", nil)
	rows := []headerRow{
		{"From", fixEHebrew.Address()},
		{"To", fixEHebrew.Address()},
		{"Cc", fixEHebrew.Address()},
	}
	var b strings.Builder
	m.renderHeaderRows(&b, rows, 100)
	out := stripANSI(b.String())
	want := email.BidiDisplay(fixEHebrew.Name) + " <" + fixEHebrew.Email + ">"
	for _, label := range []string{"From:", "To:", "Cc:"} {
		line := fixELineWith(t, out, label)
		if !strings.Contains(line, want) {
			t.Errorf("%s line = %q, want the name in visual order before its address %q", label, line, want)
		}
	}
}

// Item 12 (helpconfirmrtl): the help confirm line sanitized and cut
// the subject but never reordered it, so a Hebrew subject showed
// mirrored -- as removeConfirmBox reorders after its cut.
func TestHelpConfirmReordersSubject(t *testing.T) {
	m := twoMessageList(t)
	m.width = 60
	m.emails[0].Subject = fixEHebrew.Name + " and a great deal more subject text follows here"
	m.rawEmails[0].Subject = m.emails[0].Subject
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	typeText(m, "snooze")
	press(m, "enter")
	if m.helpConfirm == nil {
		t.Fatal("Enter in help search did not open the confirm")
	}
	line := m.helpNotice
	fixEAssertCleanCells(t, "help confirm", line)
	if !strings.Contains(line, fixEFirstWord(fixEHebrew.Name)) {
		t.Errorf("help confirm lost the subject's first word in visual order:\n%q", line)
	}
	if logical := strings.Fields(fixEHebrew.Name)[0]; strings.Contains(line, logical) && fixEFirstWord(fixEHebrew.Name) != logical {
		t.Errorf("help confirm kept the subject in logical order:\n%q", line)
	}
}
