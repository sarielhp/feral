package tui

import (
	"fmt"
	"mime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mattn/go-runewidth"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/unicodetest"
)

// openHeaderMessage opens raw in a message view w cells wide and returns the
// model.
func openHeaderMessage(t *testing.T, w int, raw string) *tuiModel {
	t.Helper()
	m := newDetailModel(t, w, 60, "INBOX", nil)
	m.client.(*mailclient.MockMailClient).RawMessages = map[email.ID][]byte{"hdr": []byte(raw)}
	m.handleDetailLoaded(m.loadDetailCmd("hdr")().(detailMsg))
	return m
}

func screenText(m *tuiModel) string {
	return email.StripEscapeSequences(m.View())
}

// TestHeaderLevels_IStepsThroughThem: i shows every address, then every
// header, then the brief view again; every recipient of a long To line is on
// the screen at the every-address and all-headers levels, wrapped rather
// than cut at the pane's edge. At brief the To line collapses to one line
// of names and a count, so no address past the count is there to find.
func TestHeaderLevels_IStepsThroughThem(t *testing.T) {
	var to []string
	for i := range 15 {
		to = append(to, fmt.Sprintf("Person %02d <person%02d@example.com>", i, i))
	}
	raw := "From: Ann <ann@example.com>\r\nSender: list-bounces@example.org\r\nReply-To: team@example.org\r\n" +
		"To: " + strings.Join(to, ", ") + "\r\nCc: Carol Cole <carol@example.com>\r\nSubject: Plans\r\n" +
		"Date: Tue, 24 Nov 2026 09:00:00 +0000\r\nX-Mailer: Probe 1.0\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 80, raw)

	steps := []struct {
		name          string
		want, without []string
	}{
		{"brief", []string{"Carol Cole", "Subject: Plans", "Headers: brief (i)", "+9 more"}, []string{"carol@example.com", "team@example.org", "X-Mailer", "person00@example.com", "person14@example.com", "<i: expand>"}},
		{"every address", []string{"carol@example.com", "Reply-To: team@example.org", "Sender: list-bounces@example.org", "Headers: every address"}, []string{"X-Mailer"}},
		{"all headers", []string{"X-Mailer: Probe 1.0", "Headers: all headers", "carol@example.com"}, nil},
		{"brief again", []string{"Carol Cole", "Headers: brief (i)", "+9 more"}, []string{"carol@example.com", "X-Mailer", "person00@example.com", "<i: expand>"}},
	}
	for i, step := range steps {
		if i > 0 {
			m.Update(fsmKey("i"))
		}
		screen := screenText(m)
		if step.name != "brief" && step.name != "brief again" {
			for j := range 15 {
				if addr := fmt.Sprintf("person%02d@example.com", j); !strings.Contains(screen, addr) {
					t.Errorf("%s: %s is not on the screen:\n%s", step.name, addr, screen)
				}
			}
		}
		for _, w := range step.want {
			if !strings.Contains(screen, w) {
				t.Errorf("%s: the screen lacks %q:\n%s", step.name, w, screen)
			}
		}
		for _, w := range step.without {
			if strings.Contains(screen, w) {
				t.Errorf("%s: the screen shows %q:\n%s", step.name, w, screen)
			}
		}
	}
}

// TestHeaderLevels_EncodedNewlineCannotForgeAHeader: a Subject that decodes to
// a line break and a From line stays inside the Subject row at every level.
func TestHeaderLevels_EncodedNewlineCannotForgeAHeader(t *testing.T) {
	forged := mime.QEncoding.Encode("utf-8", "Invoice\nFrom: boss@example.com")
	m := openHeaderMessage(t, 80, "From: Mallory <mallory@example.net>\r\nSubject: "+forged+"\r\n\r\nbody\r\n")
	for level := range headerLevelCount {
		m.headerLevel = level
		m.detailVpDirty = true
		for line := range strings.SplitSeq(screenText(m), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "From: boss@example.com") {
				t.Errorf("%s: the encoded Subject drew a header line of its own: %q", level, line)
			}
		}
	}
}

// TestHeaderRows_ListRow: a message with a List-Id shows a List row at the
// brief and every-address levels — phrase, then the identifier in brackets —
// after Subject and Date; at all-headers the List-Id stands once, as written,
// and not again as List. Controls in the phrase never reach the screen.
func TestHeaderRows_ListRow(t *testing.T) {
	raw := "From: Ann <ann@example.com>\r\nTo: Bob <bob@example.com>\r\nSubject: Plans\r\n" +
		"Date: Tue, 24 Nov 2026 09:00:00 +0000\r\nList-Id: Developers <DEV.LISTS.EXAMPLE.ORG>\r\n\r\nbody\r\n"
	fields := email.HeaderFields([]byte(raw))

	countLabel := func(rows []headerRow, label string) (int, string) {
		n, value := 0, ""
		for _, r := range rows {
			if r.label == label {
				n++
				value = r.value
			}
		}
		return n, value
	}
	for _, level := range []headerLevel{headersBrief, headersPeople} {
		rows := headerRows(fields, level)
		n, value := countLabel(rows, "List")
		if n != 1 || value != "Developers <dev.lists.example.org>" {
			t.Errorf("%s: List rows = %d value %q, want one %q", level, n, value, "Developers <dev.lists.example.org>")
		}
		idxSubject, idxDate, idxList := -1, -1, -1
		for i, r := range rows {
			switch r.label {
			case "Subject":
				idxSubject = i
			case "Date":
				idxDate = i
			case "List":
				idxList = i
			}
		}
		if !(idxSubject >= 0 && idxDate > idxSubject && idxList > idxDate) {
			t.Errorf("%s: row order Subject=%d Date=%d List=%d, want List after Subject/Date", level, idxSubject, idxDate, idxList)
		}
	}
	rows := headerRows(fields, headersAll)
	if n, _ := countLabel(rows, "List"); n != 0 {
		t.Errorf("all-headers List rows = %d, want none (List-Id is already there)", n)
	}
	if n, value := countLabel(rows, "List-Id"); n != 1 || value != "Developers <DEV.LISTS.EXAMPLE.ORG>" {
		t.Errorf("all-headers List-Id rows = %d value %q, want the header as written, once", n, value)
	}

	// A bare identifier gains its brackets; a hostile phrase loses its
	// controls.
	bare := headerRows([]email.HeaderField{{Name: "List-Id", Raw: "dev.lists.example.org"}}, headersBrief)
	if n, value := countLabel(bare, "List"); n != 1 || value != "<dev.lists.example.org>" {
		t.Errorf("bare List-Id row = %d %q, want <dev.lists.example.org>", n, value)
	}
	hostile := headerRows([]email.HeaderField{{Name: "List-Id", Raw: "Dev\x01elopers <dev.lists.example.org>"}}, headersBrief)
	if _, value := countLabel(hostile, "List"); strings.ContainsAny(value, "\x01\x00") {
		t.Errorf("hostile List row kept a control: %q", value)
	}

	// The message view and the split preview both draw the row.
	m := openHeaderMessage(t, 120, raw)
	if screen := screenText(m); !strings.Contains(screen, "List: Developers <dev.lists.example.org>") {
		t.Errorf("brief message view lacks the List row:\n%s", screen)
	}
	m.mode = modeIndex
	m.splitPreview = true
	m.emails = []email.Email{{ID: "hdr", Subject: "Plans", ListID: "dev.lists.example.org"}}
	m.eIdx = 0
	screen := screenText(m)
	if !strings.Contains(screen, "List:") || !strings.Contains(screen, "dev.lists.example.org") {
		t.Errorf("split preview lacks the List row:\n%s", screen)
	}
}

// TestHeaderLevels_NoMessageIsHarmless: the key does nothing worse than
// change the level when nothing is open, as the random walks press it.
func TestHeaderLevels_NoMessageIsHarmless(t *testing.T) {
	m := newDetailModel(t, 80, 40, "INBOX", nil)
	m.cycleHeaders()
	if m.headerLevel != headersPeople || m.headerLevelNote() != "" {
		t.Errorf("level %s, note %q; want every address and no note without a message", m.headerLevel, m.headerLevelNote())
	}
}

// TestWrapWords: a value that is not an address list fills each line with
// words, whatever its commas.
func TestWrapWords(t *testing.T) {
	got := wrapWords("Tuesday, Dec 01, 2026 • 15:00 - 16:00 UTC (1h)", 30)
	want := []string{"Tuesday, Dec 01, 2026 • 15:00", "- 16:00 UTC (1h)"}
	if !slices.Equal(got, want) {
		t.Errorf("wrapWords = %q, want %q", got, want)
	}
	if !wrapsAsAddresses("CC") || wrapsAsAddresses("Subject") {
		t.Error("addresses are To, Cc and the like in any case, and nothing else")
	}
}

func TestWrapHeaderValue(t *testing.T) {
	cases := []struct {
		name, value string
		room        int
		want        []string
	}{
		{"fits", "Ann <a@x.example>", 20, []string{"Ann <a@x.example>"}},
		{"after commas", "Ann <a@x.example>, Bob <b@x.example>, Cy <c@x.example>", 38,
			[]string{"Ann <a@x.example>, Bob <b@x.example>,", "Cy <c@x.example>"}},
		{"a token wider than the room", strings.Repeat("x", 25), 10,
			[]string{strings.Repeat("x", 10), strings.Repeat("x", 10), strings.Repeat("x", 5)}},
		{"wide characters by cell", "日本語日本語, 日本", 8, []string{"日本語日", "本語,", "日本"}},
		{"a subject breaks between words", "Re: very long subject that keeps going", 15,
			[]string{"Re: very long", "subject that", "keeps going"}},
		{"a cut that lands on a space", "abcde fghij klmno", 11, []string{"abcde fghij", "klmno"}},
		{"empty", "", 10, []string{""}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := wrapHeaderValue(tc.value, tc.room)
			if !slices.Equal(got, tc.want) {
				t.Errorf("wrapHeaderValue(%q, %d) = %q, want %q", tc.value, tc.room, got, tc.want)
			}
			for _, piece := range got {
				if runewidth.StringWidth(piece) > tc.room {
					t.Errorf("piece %q is %d cells, over %d", piece, runewidth.StringWidth(piece), tc.room)
				}
			}
		})
	}
}

// briefLineAt is the index of the first line of text starting label, or
// -1 when there is none.
func briefLineAt(lines []string, label string) int {
	for i, line := range lines {
		if strings.HasPrefix(line, label+": ") {
			return i
		}
	}
	return -1
}

// briefMoreCount is the N of a collapsed line's "+N more", or -1 when the
// line carries no count.
func briefMoreCount(line string) int {
	i := strings.Index(line, " +")
	if i < 0 {
		return -1
	}
	rest := line[i+2:]
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	n, err := strconv.Atoi(rest[:end])
	if err != nil {
		return -1
	}
	return n
}

// TestBriefCollapsed_FortyRecipients: at brief the 40-recipient fixture's
// To (12) and Cc (28) each take exactly one line, ending in the count of
// those left out and with no expand hint anywhere; every line of the drawn
// content fits the pane.
func TestBriefCollapsed_FortyRecipients(t *testing.T) {
	raw := screenFixtures(t)["01-many-recipients"]
	for _, w := range []int{80, 120} {
		m := screenDetailModel(t, w, raw)
		m.headerLevel = headersBrief
		content := m.buildDetailContent(w)
		for _, line := range screenLines(content) {
			if terminal.Cells(line) > w {
				t.Errorf("at %d a line of %d cells is clipped: %q", w, terminal.Cells(line), line)
			}
		}
		if strings.Contains(content, "<i: expand>") {
			t.Errorf("at %d the content still draws an expand hint:\n%s", w, strings.Join(screenLines(content), "\n"))
		}
		lines := screenLines(content)
		for _, tc := range []struct {
			label, next string
			total       int
		}{{"To", "Cc", 12}, {"Cc", "Subject", 28}} {
			idx := briefLineAt(lines, tc.label)
			if idx < 0 || idx+1 >= len(lines) {
				t.Fatalf("at %d no %s line in:\n%s", w, tc.label, strings.Join(lines, "\n"))
			}
			line := lines[idx]
			if next := lines[idx+1]; !strings.HasPrefix(next, tc.next+": ") {
				t.Errorf("at %d %s takes more than one line, next line %q:\n%s", w, tc.label, next, line)
			}
			if count := briefMoreCount(line); count < 0 || !strings.HasSuffix(strings.TrimRight(line, " "), fmt.Sprintf("+%d more", count)) {
				t.Errorf("at %d %s line does not end in its +N more count: %q", w, tc.label, line)
			}
			shown := strings.Count(line, "Person Number")
			if got, want := briefMoreCount(line), tc.total-shown; got != want {
				t.Errorf("at %d %s shows %d of %d but counts %d more: %q", w, tc.label, shown, tc.total, got, line)
			}
			if shown == 0 {
				t.Errorf("at %d %s shows no name at all: %q", w, tc.label, line)
			}
		}
	}
}

// TestBriefCollapsed_EveryAddressLevelShowsEveryone: the same fixture at
// the every-address level still shows every recipient's address.
func TestBriefCollapsed_EveryAddressLevelShowsEveryone(t *testing.T) {
	m := screenDetailModel(t, 80, screenFixtures(t)["01-many-recipients"])
	m.headerLevel = headersPeople
	text := strings.Join(screenLines(m.buildDetailContent(80)), "\n")
	for i := range 40 {
		if addr := fmt.Sprintf("person%02d@corp.example", i+1); !strings.Contains(text, addr) {
			t.Errorf("every-address level lacks %s:\n%s", addr, text)
		}
	}
}

// TestBriefCollapsed_ShortToDrawnAsBefore: a To that fits one line at
// brief is drawn exactly as it always was -- verbose, with no hint and
// no count.
func TestBriefCollapsed_ShortToDrawnAsBefore(t *testing.T) {
	to := unicodetest.Zuzic.Address() + ", " + unicodetest.People[4].Address()
	raw := "From: Ann <ann@example.com>\r\nTo: " + to + "\r\nSubject: Plans\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 120, raw)
	lines := screenLines(m.buildDetailContent(120))
	idx := briefLineAt(lines, "To")
	if idx < 0 {
		t.Fatalf("no To line in:\n%s", strings.Join(lines, "\n"))
	}
	want := "To: " + email.FormatAddressListVerbose(new(mime.WordDecoder), to)
	if lines[idx] != want {
		t.Errorf("short To line = %q, want today's %q", lines[idx], want)
	}
	if strings.Contains(lines[idx], "expand") || briefMoreCount(lines[idx]) >= 0 {
		t.Errorf("a To that fits carries a hint or a count: %q", lines[idx])
	}
}

// TestBriefCollapsed_OwnAddressIsYou: in a collapsed Cc the user's own
// address -- written here in a different case, and twice -- leads the
// line once, as "you".
func TestBriefCollapsed_OwnAddressIsYou(t *testing.T) {
	var cc []string
	for _, p := range unicodetest.People[:6] {
		cc = append(cc, p.Address())
	}
	cc = append(cc, "Me Myself <ME@EXAMPLE.COM>")
	for _, p := range unicodetest.People[6:10] {
		cc = append(cc, p.Address())
	}
	cc = append(cc, "Me Again <me@example.com>")
	raw := "From: Ann <ann@example.com>\r\nTo: Bob <bob@example.com>\r\nCc: " + strings.Join(cc, ", ") + "\r\nSubject: Plans\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 80, raw)
	m.client.(*mailclient.MockMailClient).Cfg.MyEmails = []string{"me@example.com"}
	lines := screenLines(m.buildDetailContent(80))
	idx := briefLineAt(lines, "Cc")
	if idx < 0 {
		t.Fatalf("no Cc line in:\n%s", strings.Join(lines, "\n"))
	}
	line := lines[idx]
	if !strings.HasPrefix(line, "Cc: you, ") {
		t.Errorf("collapsed Cc does not start with you: %q", line)
	}
	if n := strings.Count(line, "you"); n != 1 {
		t.Errorf("collapsed Cc says you %d times, want once: %q", n, line)
	}
	if idx+1 >= len(lines) || !strings.HasPrefix(lines[idx+1], "Subject:") {
		t.Errorf("collapsed Cc takes more than one line: %q", line)
	}
}

// TestBriefCollapsed_RemappedHeadersKey: a rebound headers key carries no
// collapsed-line hint any more -- the lines end in their count -- and the
// key is named only where it belongs now, in the level note.
func TestBriefCollapsed_RemappedHeadersKey(t *testing.T) {
	raw := screenFixtures(t)["01-many-recipients"]
	m := screenDetailModel(t, 80, raw)
	m.keyMap = rebound(t, `{"format": 1, "message": {"headers": "9"}}`)
	content := m.buildDetailContent(80)
	if strings.Contains(content, "expand>") {
		t.Errorf("a collapsed line kept an expand hint under a remapped key:\n%s", strings.Join(screenLines(content), "\n"))
	}
	if !strings.Contains(email.StripEscapeSequences(content), "Headers: brief (9)") {
		t.Errorf("the level note does not show the remapped key:\n%s", strings.Join(screenLines(content), "\n"))
	}
	lines := screenLines(content)
	for _, label := range []string{"To", "Cc"} {
		idx := briefLineAt(lines, label)
		if idx < 0 {
			t.Fatalf("no %s line in:\n%s", label, strings.Join(lines, "\n"))
		}
		if briefMoreCount(lines[idx]) < 0 || !strings.HasSuffix(strings.TrimRight(lines[idx], " "), "more") {
			t.Errorf("%s line does not end in its count: %q", label, lines[idx])
		}
	}
	// Bcc collapses under the same rule.
	var bcc []string
	for i := range 15 {
		bcc = append(bcc, fmt.Sprintf("Person %02d <person%02d@example.com>", i, i))
	}
	rawBcc := "From: Ann <ann@example.com>\r\nBcc: " + strings.Join(bcc, ", ") + "\r\nSubject: Plans\r\n\r\nbody\r\n"
	mb := openHeaderMessage(t, 80, rawBcc)
	mb.keyMap = rebound(t, `{"format": 1, "message": {"headers": "9"}}`)
	blines := screenLines(mb.buildDetailContent(80))
	bidx := briefLineAt(blines, "Bcc")
	if bidx < 0 || briefMoreCount(blines[bidx]) < 0 || strings.Contains(blines[bidx], "expand") {
		t.Errorf("Bcc line is not one collapsed line ending in its count: %v", blines)
	}
}

// TestBriefCollapsed_RTLAndWideNames: a collapsed list of right-to-left
// and wide-CJK names fits the pane, shows its first names whole, and
// cuts no item in the middle.
func TestBriefCollapsed_RTLAndWideNames(t *testing.T) {
	people := []unicodetest.Person{
		unicodetest.People[9], unicodetest.People[13], unicodetest.People[10],
		unicodetest.People[16], unicodetest.People[14], unicodetest.People[15],
		unicodetest.People[17], unicodetest.People[18],
	}
	var cc []string
	for _, p := range people {
		cc = append(cc, p.Address())
	}
	raw := "From: Ann <ann@example.com>\r\nCc: " + strings.Join(cc, ", ") + "\r\nSubject: Plans\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 80, raw)
	lines := screenLines(m.buildDetailContent(80))
	idx := briefLineAt(lines, "Cc")
	if idx < 0 {
		t.Fatalf("no Cc line in:\n%s", strings.Join(lines, "\n"))
	}
	line := lines[idx]
	if terminal.Cells(line) > 80 {
		t.Errorf("collapsed RTL/CJK line is %d cells: %q", terminal.Cells(line), line)
	}
	if strings.Contains(line, "…") || briefMoreCount(line) < 0 {
		t.Errorf("collapsed RTL/CJK line cut an item or lost its count: %q", line)
	}
	for _, p := range people[:2] {
		if !strings.Contains(line, email.BidiDisplay(p.Name)) {
			t.Errorf("collapsed line lacks the whole name %q: %q", p.Name, line)
		}
	}
}

// TestBriefCollapsed_NarrowPaneKeepsCount: at 40 cells a Cc whose names
// are too long for one name keeps one line with the count and no hint.
func TestBriefCollapsed_NarrowPaneKeepsCount(t *testing.T) {
	people := []unicodetest.Person{
		unicodetest.People[2], unicodetest.People[3], unicodetest.People[5],
		unicodetest.People[18], unicodetest.People[6], unicodetest.People[7],
	}
	var to, cc []string
	for _, p := range people {
		to = append(to, p.Address())
		cc = append(cc, p.Address())
	}
	raw := "From: Ann <ann@example.com>\r\nTo: " + strings.Join(to, ", ") + "\r\nCc: " + strings.Join(cc, ", ") +
		"\r\nSubject: Plans\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 40, raw)
	lines := screenLines(m.buildDetailContent(40))
	for _, tc := range []struct{ label, next string }{{"To", "Cc"}, {"Cc", "Subject"}} {
		idx := briefLineAt(lines, tc.label)
		if idx < 0 || idx+1 >= len(lines) {
			t.Fatalf("at 40 no single %s line in:\n%s", tc.label, strings.Join(lines, "\n"))
		}
		line := lines[idx]
		if !strings.HasPrefix(lines[idx+1], tc.next+":") {
			t.Errorf("at 40 %s takes more than one line: %q", tc.label, line)
		}
		if terminal.Cells(line) > 40 {
			t.Errorf("at 40 %s line is %d cells: %q", tc.label, terminal.Cells(line), line)
		}
		if strings.Contains(line, "expand") {
			t.Errorf("at 40 %s carries a hint: %q", tc.label, line)
		}
		if briefMoreCount(line) < 0 {
			t.Errorf("at 40 %s dropped its count: %q", tc.label, line)
		}
	}
}

// TestAttachmentBadge_Colours: the badge's key part is drawn in the hint
// colour, the rest of the badge in the badge colour (ColorDate), as the
// badge line above the headers was.
func TestAttachmentBadge_Colours(t *testing.T) {
	m := screenDetailModel(t, 80, screenFixtures(t)["08-attachments"])
	content := m.buildDetailContent(80)
	if !strings.Contains(content, "\x1b[38;2;0;215;255m<v>") {
		t.Errorf("the badge key is not in the hint colour (#00d7ff)")
	}
	if !strings.Contains(content, "\x1b[38;2;136;136;136m📎 9:") {
		t.Errorf("the badge proper is not in the date colour (#888888)")
	}
	if strings.Contains(content, "\x1b[38;2;0;215;255m📎") {
		t.Errorf("the badge proper is in the hint colour, so the key does not stand out")
	}
}

// TestBriefCollapsed_SingleRecipientCutWhole: a header naming one person
// is never collapsed -- cut to one line with an ellipsis, with no count
// and no hint.
func TestBriefCollapsed_SingleRecipientCutWhole(t *testing.T) {
	raw := "From: Ann <ann@example.com>\r\nTo: A Very Long Recipient Name <averylongrecipientname@example.com>\r\n" +
		"Subject: Plans\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 60, raw)
	lines := screenLines(m.buildDetailContent(60))
	idx := briefLineAt(lines, "To")
	if idx < 0 || idx+1 >= len(lines) || !strings.HasPrefix(lines[idx+1], "Subject:") {
		t.Fatalf("the single-recipient To is not one line in:\n%s", strings.Join(lines, "\n"))
	}
	line := lines[idx]
	if terminal.Cells(line) > 60 || !strings.Contains(line, "…") {
		t.Errorf("single-recipient line is not cut to fit with an ellipsis: %q", line)
	}
	if strings.Contains(line, "more") || strings.Contains(line, "expand") {
		t.Errorf("a single recipient was collapsed: %q", line)
	}
}

// TestBriefCollapsed_FirstItemTooLong: when not even the first item fits
// whole, it is cut with an ellipsis and the count of the rest follows.
func TestBriefCollapsed_FirstItemTooLong(t *testing.T) {
	long := strings.Repeat("Longname ", 12) + "<long@example.com>"
	raw := "From: Ann <ann@example.com>\r\nCc: " + long + ", Bob <bob@example.com>, Cy <cy@example.com>\r\n" +
		"Subject: Plans\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 80, raw)
	lines := screenLines(m.buildDetailContent(80))
	idx := briefLineAt(lines, "Cc")
	if idx < 0 {
		t.Fatalf("no Cc line in:\n%s", strings.Join(lines, "\n"))
	}
	line := lines[idx]
	if terminal.Cells(line) > 80 {
		t.Errorf("cut-first line is %d cells: %q", terminal.Cells(line), line)
	}
	if !strings.Contains(line, "…") || briefMoreCount(line) != 2 {
		t.Errorf("cut-first line lacks the ellipsis or its count of 2: %q", line)
	}
	if !strings.HasSuffix(strings.TrimRight(line, " "), "+2 more") {
		t.Errorf("cut-first line does not end in its count: %q", line)
	}
}

// headerNoteLine is the first line holding note, or -1 and "" when none does.
func headerNoteLine(lines []string, note string) (int, string) {
	for i, line := range lines {
		if strings.Contains(line, note) {
			return i, line
		}
	}
	return -1, ""
}

// headerBlockLines are the lines up to the blank line before the body.
func headerBlockLines(lines []string) []string {
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			return lines[:i]
		}
	}
	return lines
}

// TestHeaderLevelNote_SharesFirstHeaderLine: at 80 columns the brief note
// rides at the right end of the From line in its dim colour, on no line of
// its own, and the header block is one line shorter than the four header
// rows plus the note's old line.
func TestHeaderLevelNote_SharesFirstHeaderLine(t *testing.T) {
	raw := "From: Ann <ann@example.com>\r\nTo: Bob <bob@example.com>\r\nSubject: Plans\r\n" +
		"Date: Tue, 24 Nov 2026 09:00:00 +0000\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 80, raw)
	content := m.buildDetailContent(80)
	lines := screenLines(content)
	const note = "Headers: brief (i)"
	for _, line := range lines {
		if strings.TrimSpace(line) == note {
			t.Errorf("the note has a line of its own:\n%s", strings.Join(lines, "\n"))
		}
	}
	idx, line := headerNoteLine(lines, note)
	if idx < 0 {
		t.Fatalf("no line holds %q:\n%s", note, strings.Join(lines, "\n"))
	}
	if !strings.HasPrefix(line, "From: ") || !strings.HasSuffix(line, note) {
		t.Errorf("the note does not end the From line: %q", line)
	}
	if got := terminal.Cells(line); got != 80 {
		t.Errorf("the From line is %d cells, want the note ending at column 80: %q", got, line)
	}
	if !strings.Contains(content, "\x1b[38;2;136;136;136m"+note) {
		t.Error("the inline note lost its dim colour (#888888)")
	}
	if block := headerBlockLines(lines); len(block) != 4 {
		t.Errorf("the header block is %d lines, want 4 (the rows, no note line):\n%s", len(block), strings.Join(block, "\n"))
	}
}

// TestHeaderLevelNote_SharesALineAtEveryLevel: the note names its level and
// sits on a header row at the every-address and all-headers levels too.
func TestHeaderLevelNote_SharesALineAtEveryLevel(t *testing.T) {
	raw := "From: Ann <ann@example.com>\r\nTo: Bob <bob@example.com>\r\nSubject: Plans\r\n" +
		"Date: Tue, 24 Nov 2026 09:00:00 +0000\r\nX-Mailer: Probe 1.0\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 80, raw)
	for _, tc := range []struct {
		level headerLevel
		note  string
	}{
		{headersBrief, "Headers: brief (i)"},
		{headersPeople, "Headers: every address (i)"},
		{headersAll, "Headers: all headers (i)"},
	} {
		m.headerLevel = tc.level
		lines := screenLines(m.buildDetailContent(80))
		_, line := headerNoteLine(lines, tc.note)
		if line == "" {
			t.Errorf("%s: no line holds %q:\n%s", tc.level, tc.note, strings.Join(lines, "\n"))
			continue
		}
		if strings.TrimSpace(line) == tc.note || !strings.HasPrefix(line, "From: ") {
			t.Errorf("%s: the note is not on the From row: %q", tc.level, line)
		}
		if !strings.HasSuffix(strings.TrimRight(line, " "), tc.note) || terminal.Cells(line) > 80 {
			t.Errorf("%s: the note does not end a line within the pane: %q", tc.level, line)
		}
	}
}

// TestHeaderLevelNote_LongFromGivesNoteToNextRoomyRow: a From whose first
// line fills the pane cannot take the note -- nor can its continuation --
// so the next row with room, Subject here, takes it instead.
func TestHeaderLevelNote_LongFromGivesNoteToNextRoomyRow(t *testing.T) {
	long := strings.Repeat("a", 68) + "@example.com"
	raw := "From: " + long + "\r\nSubject: Plans\r\nDate: Tue, 24 Nov 2026 09:00:00 +0000\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 80, raw)
	lines := screenLines(m.buildDetailContent(80))
	const note = "Headers: brief (i)"
	from := briefLineAt(lines, "From")
	if from < 0 || from+1 >= len(lines) {
		t.Fatalf("no wrapped From line in:\n%s", strings.Join(lines, "\n"))
	}
	if strings.Contains(lines[from], note) || strings.Contains(lines[from+1], note) {
		t.Errorf("the note landed on the full From row: %q / %q", lines[from], lines[from+1])
	}
	if got := terminal.Cells(lines[from]); got != 80 {
		t.Errorf("the From first line is %d cells, want it filled to 80: %q", got, lines[from])
	}
	idx, line := headerNoteLine(lines, note)
	if idx < 0 || !strings.HasPrefix(line, "Subject: ") || !strings.HasSuffix(line, note) {
		t.Errorf("the note did not go to the Subject row: %q", line)
	}
}

// TestHeaderLevelNote_OnFromNotOnCollapsedLines: in the 40-recipient
// fixture at brief the note rides the From line -- the first row with room
// -- and the collapsed To and Cc lines end in their count.
func TestHeaderLevelNote_OnFromNotOnCollapsedLines(t *testing.T) {
	m := screenDetailModel(t, 80, screenFixtures(t)["01-many-recipients"])
	m.headerLevel = headersBrief
	lines := screenLines(m.buildDetailContent(80))
	const note = "Headers: brief (i)"
	_, from := headerNoteLine(lines, note)
	if !strings.HasPrefix(from, "From: ") {
		t.Fatalf("the note is not on the From line: %q", from)
	}
	for _, label := range []string{"To", "Cc"} {
		idx := briefLineAt(lines, label)
		if idx < 0 {
			t.Fatalf("no %s line in:\n%s", label, strings.Join(lines, "\n"))
		}
		if !strings.HasSuffix(strings.TrimRight(lines[idx], " "), "more") || strings.Contains(lines[idx], note) {
			t.Errorf("the collapsed %s line does not end in its count: %q", label, lines[idx])
		}
	}
}

// TestHeaderLevelNote_CanRideACollapsedLine: the rule that kept the note
// off a collapsed recipient line is gone with the hint that line carried.
// A From whose first line fills the pane cannot take the note, so the
// collapsed To -- the next row with room -- does, after its count.
func TestHeaderLevelNote_CanRideACollapsedLine(t *testing.T) {
	longFrom := strings.Repeat("a", 68) + "@example.com"
	name := strings.Repeat("Longrecipientname", 2)
	var to []string
	for i, suffix := range []string{"One", "Two", "Three"} {
		to = append(to, fmt.Sprintf("%s%s <%s%d@example.com>", name, suffix, "person", i))
	}
	raw := "From: " + longFrom + "\r\nTo: " + strings.Join(to, ", ") + "\r\nSubject: Plans\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 80, raw)
	lines := screenLines(m.buildDetailContent(80))
	const note = "Headers: brief (i)"
	idx, line := headerNoteLine(lines, note)
	if idx < 0 || !strings.HasPrefix(line, "To: ") {
		t.Fatalf("the note is not on the collapsed To line:\n%s", strings.Join(lines, "\n"))
	}
	if !strings.HasSuffix(strings.TrimRight(line, " "), note) || !strings.Contains(line, "+2 more") {
		t.Errorf("the note does not follow the collapsed line's count: %q", line)
	}
	if terminal.Cells(line) > 80 {
		t.Errorf("the collapsed line with the note is %d cells: %q", terminal.Cells(line), line)
	}
}

// TestHeaderLevelNote_NarrowPaneFallsBackToItsOwnLine: at 24 columns no
// header row has room for the note beside two spaces, so it stands as its
// own line at the top of the block and nothing drawn exceeds the pane.
func TestHeaderLevelNote_NarrowPaneFallsBackToItsOwnLine(t *testing.T) {
	raw := "From: Ann <ann@example.com>\r\nTo: Bob <bob@example.com>\r\nSubject: Plans\r\n" +
		"Date: Tue, 24 Nov 2026 09:00:00 +0000\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 24, raw)
	lines := screenLines(m.buildDetailContent(24))
	for _, line := range lines {
		if terminal.Cells(line) > 24 {
			t.Errorf("a line of %d cells exceeds the 24-column pane: %q", terminal.Cells(line), line)
		}
	}
	const note = "Headers: brief (i)"
	idx, line := headerNoteLine(lines, note)
	if idx != 0 || strings.TrimSpace(line) != note {
		t.Errorf("the note is not its own top line: %q", line)
	}
	if idx+1 >= len(lines) || !strings.HasPrefix(lines[idx+1], "From: ") {
		t.Errorf("the fallback note is not above the header rows:\n%s", strings.Join(lines, "\n"))
	}
}

// TestHeaderLevelNote_RemappedKeyShownInline: a rebound headers key names
// itself in the inline note, as it did on its own line.
func TestHeaderLevelNote_RemappedKeyShownInline(t *testing.T) {
	raw := "From: Ann <ann@example.com>\r\nTo: Bob <bob@example.com>\r\nSubject: Plans\r\n\r\nbody\r\n"
	m := openHeaderMessage(t, 80, raw)
	m.keyMap = rebound(t, `{"format": 1, "message": {"headers": "9"}}`)
	lines := screenLines(m.buildDetailContent(80))
	const note = "Headers: brief (9)"
	_, line := headerNoteLine(lines, note)
	if !strings.HasPrefix(line, "From: ") || !strings.HasSuffix(line, note) {
		t.Errorf("the inline note does not show the remapped key: %q", line)
	}
}

// TestWrapHeaderValue_LongValueIsLinear: wrapping measured the whole rest
// of a value on every cut, so a 160 KB header of accented or wide letters
// took 9-14 s -- on every redraw of a message a sender crafted. 400 KB of
// each kind now wraps in well under the deadline (the quadratic version
// would take minutes), and every piece still fits.
func TestWrapHeaderValue_LongValueIsLinear(t *testing.T) {
	t.Parallel()
	values := map[string]string{
		"combining": strings.Repeat("é", 130_000),
		"wide":      strings.Repeat("日", 130_000),
		"no space":  strings.Repeat("x", 400_000),
		"zwj":       strings.Repeat("👩\u200d💻", 35_000),
		"zero":      strings.Repeat("\u200b", 130_000) + "tail",
	}
	for name, v := range values {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			pieces := wrapWords(v, 20)
			pieces = append(pieces, wrapHeaderValue(v, 20)...)
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("%s: wrapping took %v", name, d)
			}
			for _, p := range pieces {
				if w := runewidth.StringWidth(p); w > 20 {
					t.Fatalf("%s: a piece is %d cells, over 20", name, w)
				}
			}
		})
	}
}
