package tui

import (
	"fmt"
	"mime"
	"slices"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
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
// the screen at each level, wrapped rather than cut at the pane's edge.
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
		{"brief", []string{"Carol Cole", "Subject: Plans", "Headers: brief (i)"}, []string{"carol@example.com", "team@example.org", "X-Mailer"}},
		{"every address", []string{"carol@example.com", "Reply-To: team@example.org", "Sender: list-bounces@example.org", "Headers: every address"}, []string{"X-Mailer"}},
		{"all headers", []string{"X-Mailer: Probe 1.0", "Headers: all headers", "carol@example.com"}, nil},
		{"brief again", []string{"Carol Cole", "Headers: brief (i)"}, []string{"carol@example.com", "X-Mailer"}},
	}
	for i, step := range steps {
		if i > 0 {
			m.Update(fsmKey("i"))
		}
		screen := screenText(m)
		for j := range 15 {
			if addr := fmt.Sprintf("person%02d@example.com", j); !strings.Contains(screen, addr) {
				t.Errorf("%s: %s is not on the screen:\n%s", step.name, addr, screen)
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
