package tui

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// The screen review: awkward but ordinary messages (testdata/screens, built
// by tools/screen_fixtures.rb) drawn at three widths. The viewport clips a
// line that is too wide, silently -- that is how a long Cc hid everyone past
// the pane's edge -- so the check is on the content before the viewport:
// no line may be wider than the pane it is drawn for.
//
// FERAL_SCREENS_DIR=<dir> also writes each screen as plain text there, for
// reading by eye before a release.

var screenWidths = []int{60, 80, 120}

func screenFixtures(t *testing.T) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "testdata", "screens", "*.eml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no screen fixtures (%v): run ruby tools/screen_fixtures.rb", err)
	}
	out := map[string][]byte{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[strings.TrimSuffix(filepath.Base(p), ".eml")] = data
	}
	return out
}

// tooWide are the lines of text wider than width cells, after escapes.
func tooWide(text string, width int) []string {
	var out []string
	for line := range strings.SplitSeq(text, "\n") {
		plain := email.StripEscapeSequences(line)
		if runewidth.StringWidth(plain) > width {
			out = append(out, plain)
		}
	}
	return out
}

func dumpScreen(t *testing.T, name, text string) {
	t.Helper()
	dir := os.Getenv("FERAL_SCREENS_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(email.StripEscapeSequences(text)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScreens_MessageViewFitsItsPane(t *testing.T) {
	if testing.Short() {
		t.Skip("draws every fixture at every width")
	}
	for name, raw := range screenFixtures(t) {
		for _, w := range screenWidths {
			m := newDetailModel(t, w, 50, "INBOX", nil)
			m.client.(*mailclient.MockMailClient).RawMessages = map[email.ID][]byte{"s": raw}
			m.handleDetailLoaded(m.loadDetailCmd("s")().(detailMsg))
			for level := range headerLevelCount {
				m.headerLevel = level
				content := m.buildDetailContent(w)
				for _, line := range tooWide(content, w) {
					t.Errorf("%s at %d, %s: a line of %d cells is clipped: %q", name, w, level,
						runewidth.StringWidth(line), line)
				}
				m.detailVpDirty = true
				dumpScreen(t, name+"-"+level.String()+"-"+strconv.Itoa(w), m.View())
			}
		}
	}
}

func TestScreens_ListRowsFitTheList(t *testing.T) {
	fixtures := screenFixtures(t)
	var emails []email.Email
	for name, raw := range fixtures {
		em := email.ParseReader(bytes.NewReader(raw), email.ID(name), "")
		if em == nil {
			t.Fatalf("%s does not parse", name)
		}
		emails = append(emails, *em)
	}
	for _, w := range screenWidths {
		m := newDetailModel(t, w, 30, "INBOX", emails)
		m.mode = modeIndex
		screen := m.View()
		for _, line := range tooWide(screen, w) {
			t.Errorf("list at %d: a row of %d cells: %q", w, runewidth.StringWidth(line), line)
		}
		dumpScreen(t, "list-"+strconv.Itoa(w), screen)
	}
}

// TestScreens_AttachmentFinderFitsItsPane: the finder (A) -- its title with
// the counts and filter, its columns, and its typing footer -- at every
// screen width, with a scope too long for the pane and a filter matching
// nothing.
func TestScreens_AttachmentFinderFitsItsPane(t *testing.T) {
	for _, w := range screenWidths {
		m, _ := attFinderModel(t)
		m.width, m.height = w, 40
		openFinder(t, m)
		f := m.attFinder
		f.folder = "%virtual:thread: Re: Release 0.9 checklist with a long descriptive tail that keeps going"
		f.entries[0].name = "A very long attachment filename with a descriptive name (final) (2).pdf"
		f.entries[0].sender = "A Very Long Sender Name <a.very.long.sender.address@averylongdomain.example.org>"
		f.filter = "zzz"
		f.typing = true
		f.cursor = 0
		screen := m.View()
		for _, line := range tooWide(screen, w) {
			t.Errorf("attachment finder at %d: a line of %d cells: %q", w, runewidth.StringWidth(line), line)
		}
		plain := email.StripEscapeSequences(screen)
		for _, want := range []string{"0 of 3", "filter: zzz", "Enter: done", "Esc: clear", "…"} {
			if !strings.Contains(plain, want) {
				t.Errorf("attachment finder at %d lacks %q:\n%s", w, want, plain)
			}
		}
		dumpScreen(t, "attachment-finder-"+strconv.Itoa(w), screen)
	}
}

// TestScreens_RuleFormFitsItsPane: the make-a-rule dialog (K) -- its fields
// with a long subject, its warning and footer wrapped, and both shapes of
// its after-save prompt -- at every screen width.
func TestScreens_RuleFormFitsItsPane(t *testing.T) {
	for _, w := range screenWidths {
		f := ruleFormModel(t)
		m := f.m
		m.emails[0].FromEmail = "a.very.long.sender.address@averylongdomain.example.org"
		m.emails[0].Subject = "A very long subject line that keeps going and going and going with more distinctive tail words"
		m.width, m.height = w, 40
		openRuleForm(t, f)
		form := m.ruleForm
		press(m, "up") // sender -> subject, the long text
		form.err = "archive folder: archive target folder not found on server (neither Archive nor All Mail exists here)"
		for _, state := range []string{"form", "apply", "readonly"} {
			switch state {
			case "apply":
				form.err = ""
				form.applyPrompt = true
				form.savedFolder = "%virtual:thread: Re: Release 0.9 checklist with a long tail"
			case "readonly":
				form.refuseReadOnly = true
			}
			screen := m.View()
			for _, line := range tooWide(screen, w) {
				t.Errorf("rule form %s at %d: a line of %d cells: %q", state, w, runewidth.StringWidth(line), line)
			}
			dumpScreen(t, "rule-form-"+state+"-"+strconv.Itoa(w), screen)
		}
	}
}

// TestScreens_AttachmentNamesKeepTheirEnds: a long name is cut in its middle,
// so names that differ only at the end stay apart and the extension shows.
func TestScreens_AttachmentNamesKeepTheirEnds(t *testing.T) {
	name := "Quarterly report draft 1 with a very long descriptive filename (final) (2).pdf"
	for _, w := range []int{20, 40, 60} {
		got := fitMiddle(name, w)
		if runewidth.StringWidth(got) > w || !strings.HasSuffix(got, ".pdf") || !strings.HasPrefix(got, "Quarterly") {
			t.Errorf("fitMiddle at %d = %q: want at most %d cells keeping the start and the extension", w, got, w)
		}
	}
	if got := fitMiddle("短い名前.pdf", 40); got != "短い名前.pdf" {
		t.Errorf("a name that fits changed: %q", got)
	}
	// The cut keeps the start and the extension only: splicing the
	// name's tail onto its start ("wit…final) (2).pdf") reads as a
	// different, broken name.
	if got := fitMiddle(name, 43); strings.Contains(got, "final") || !strings.HasSuffix(got, "….pdf") {
		t.Errorf("fitMiddle at 43 = %q, want the start, an ellipsis and the extension, no spliced tail", got)
	}
	if got := fitMiddle("日本語のとても長いファイル名です.pdf", 20); runewidth.StringWidth(got) > 20 || !strings.HasSuffix(got, ".pdf") {
		t.Errorf("wide name: %q", got)
	}
}

// screenDetailModel opens raw as the message view at width w, as
// TestScreens_MessageViewFitsItsPane does per fixture and level.
func screenDetailModel(t *testing.T, w int, raw []byte) *tuiModel {
	t.Helper()
	m := newDetailModel(t, w, 50, "INBOX", nil)
	m.client.(*mailclient.MockMailClient).RawMessages = map[email.ID][]byte{"s": raw}
	m.handleDetailLoaded(m.loadDetailCmd("s")().(detailMsg))
	return m
}

// screenLines are text's lines, escape sequences stripped.
func screenLines(text string) []string {
	return strings.Split(email.StripEscapeSequences(text), "\n")
}

// TestScreens_VirtualFolderShownByHumanName: a "%virtual:" view is
// named by its human name wherever a folder is shown -- the
// attachment finder's scope and the rule form's apply prompt named
// it raw ("Attachments — %virtual:thread: …", "Apply to %virtual:…"),
// and so did the folder-lock notice and a refused rule apply. The
// title bar's folderDisplayName is the one naming.
func TestScreens_VirtualFolderShownByHumanName(t *testing.T) {
	const virtual = "%virtual:thread: Re: Release 0.9 checklist"
	for _, w := range screenWidths {
		m, _ := attFinderModel(t)
		m.width, m.height = w, 40
		openFinder(t, m)
		m.attFinder.folder = virtual + " with a long descriptive tail that keeps going"
		plain := email.StripEscapeSequences(m.View())
		if strings.Contains(plain, "%virtual:") {
			t.Errorf("attachment finder at %d shows the internal view name:\n%s", w, plain)
		}
		if w == 120 && !strings.Contains(plain, "Attachments — thread: Re: Release 0.9 checklist") {
			t.Errorf("attachment finder at 120 lacks the human scope name:\n%s", plain)
		}
	}
	f := ruleFormModel(t)
	f.m.width, f.m.height = 120, 40
	openRuleForm(t, f)
	form := f.m.ruleForm
	form.applyPrompt = true
	form.savedFolder = virtual + " with a long tail"
	plain := email.StripEscapeSequences(f.m.View())
	if strings.Contains(plain, "%virtual:") {
		t.Errorf("rule apply prompt shows the internal view name:\n%s", plain)
	}
	if !strings.Contains(plain, "Apply to thread: Re: Release 0.9 checklist") {
		t.Errorf("rule apply prompt lacks the human folder name:\n%s", plain)
	}
	lm := newDetailModel(t, 80, 40, virtual, nil)
	lm.toggleFolderLock()
	if lm.notice == "" || strings.Contains(lm.notice, "%virtual:") ||
		!strings.Contains(lm.notice, "thread: Re: Release 0.9 checklist") {
		t.Errorf("folder lock notice = %q, want the human view name", lm.notice)
	}
	refusal, _ := lm.ruleApplyRefusal(&ruleFormState{savedFolder: virtual}, nil)
	if strings.Contains(refusal, "%virtual:") || !strings.Contains(refusal, `"thread: Re: Release 0.9 checklist"`) {
		t.Errorf("rule apply refusal = %q, want the human view name", refusal)
	}
}

// TestScreens_EmptyImagePlaceholderIsNotBodyText: the HTML-only
// fixture's tracking-pixel <img> reached the body as a line containing
// only "[]". No line of the drawn message is that alone, and the
// article link and its References entry survive.
func TestScreens_EmptyImagePlaceholderIsNotBodyText(t *testing.T) {
	// This assertion checks an OSC 8 label. Terminals without hyperlinks
	// display the literal Markdown reference instead.
	t.Setenv("TERM_PROGRAM", "wezterm")
	if _, err := exec.LookPath("w3m"); err != nil {
		t.Skip("w3m not installed; the HTML body would not render this way")
	}
	m := screenDetailModel(t, 80, screenFixtures(t)["10-html-only"])
	lines := screenLines(m.buildDetailContent(80))
	for _, line := range lines {
		if strings.TrimSpace(line) == "[]" {
			t.Errorf("an empty image placeholder is a line of body text:\n%s", strings.Join(lines, "\n"))
		}
	}
	text := strings.Join(lines, "\n")
	for _, want := range []string{"Read the article", "References:", "https://letters.example/a"} {
		if !strings.Contains(text, want) {
			t.Errorf("the HTML body lost %q:\n%s", want, text)
		}
	}
}

// TestScreens_CalendarHintStaysWhole: the calendar pane's title hint
// "[p: hide, Tab: focus]" was wrapped inside its brackets at 120
// ("[p: hide, Tab:" / "focus]"). The whole hint stands on one line.
func TestScreens_CalendarHintStaysWhole(t *testing.T) {
	m := screenDetailModel(t, 120, screenFixtures(t)["09-invitation"])
	plain := email.StripEscapeSequences(m.View())
	if !strings.Contains(plain, "[p: hide, Tab: focus]") {
		t.Errorf("the calendar hint is split or lost:\n%s", plain)
	}
}

// TestScreens_ICSBannerIconsAreSpaced: the message view's attachment
// badge ran its two icons together ("⏰📎 Attachments (1): …"). One space
// stands between them, on the Date line the badge now rides, and the name
// follows the count. The event card below the headers is unchanged.
func TestScreens_ICSBannerIconsAreSpaced(t *testing.T) {
	m := screenDetailModel(t, 80, screenFixtures(t)["09-invitation"])
	content := m.buildDetailContent(80)
	lines := screenLines(content)
	idx := briefLineAt(lines, "Date")
	if idx < 0 {
		t.Fatalf("no Date line in 09-invitation at 80:\n%s", strings.Join(lines, "\n"))
	}
	if line := lines[idx]; !strings.Contains(line, "⏰ 📎 1: invite.ics <v>") {
		t.Errorf("Date line runs its icons together or lost the name: %q", line)
	}
	if strings.Contains(content, "⏰📎") {
		t.Errorf("the icons still run together:\n%s", strings.Join(lines, "\n"))
	}
	for _, want := range []string{"📅 CALENDAR EVENT DETAILS", "Design review with a long summary"} {
		if !strings.Contains(content, want) {
			t.Errorf("the event card lost %q:\n%s", want, strings.Join(lines, "\n"))
		}
	}
}

// TestScreens_MissingFromAndSubjectShowPlaceholders: a message with
// no From and no Subject showed neither line at the brief and
// every-address levels, so "missing" could not be told from "hidden".
// Both lines stand with the list's placeholders there; at all-headers
// nothing changes and neither placeholder appears.
func TestScreens_MissingFromAndSubjectShowPlaceholders(t *testing.T) {
	m := screenDetailModel(t, 80, screenFixtures(t)["06-no-from-no-subject"])
	for _, level := range []headerLevel{headersBrief, headersPeople} {
		m.headerLevel = level
		text := strings.Join(screenLines(m.buildDetailContent(80)), "\n")
		for _, want := range []string{"From: (unknown sender)", "Subject: (No Subject)"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q:\n%s", level, want, text)
			}
		}
	}
	m.headerLevel = headersAll
	lines := screenLines(m.buildDetailContent(80))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "From:") || strings.HasPrefix(trimmed, "Subject:") ||
			strings.Contains(line, "(unknown sender)") || strings.Contains(line, "(No Subject)") {
			t.Errorf("all-headers gained a placeholder line: %q", line)
		}
	}
}

// TestScreens_RuleFormErrorContinuationUnderValue: the rule form's
// error "archive folder: archive target … (neither Archive nor All
// Mail exists here)" wrapped its continuation flush under the label.
// The continuation stands under the value's first column, as the
// "Match on" field's continuations already do.
func TestScreens_RuleFormErrorContinuationUnderValue(t *testing.T) {
	f := ruleFormModel(t)
	m := f.m
	m.width, m.height = 120, 40
	openRuleForm(t, f)
	m.ruleForm.err = "archive folder: archive target folder not found on server (neither Archive nor All Mail exists here)"
	lines := screenLines(m.View())
	for i, line := range lines {
		if !strings.Contains(line, "archive folder:") {
			continue
		}
		if i+1 >= len(lines) {
			t.Fatalf("the error is the last line, with no continuation:\n%s", strings.Join(lines, "\n"))
		}
		valueCol := strings.Index(line, "archive target")
		contCol := strings.Index(lines[i+1], "(neither")
		if valueCol < 0 || contCol != valueCol {
			t.Errorf("continuation at column %d, value at %d:\n%q\n%q", contCol, valueCol, line, lines[i+1])
		}
		return
	}
	t.Errorf("no archive folder error line:\n%s", strings.Join(lines, "\n"))
}

// TestScreens_JapaneseLineNeverStartsWithClosingPunctuation: at 60
// the wide-chars body broke a line open with "。" ("です" / "。日本語").
// No drawn line opens with closing punctuation; the break moves one
// grapheme earlier.
func TestScreens_JapaneseLineNeverStartsWithClosingPunctuation(t *testing.T) {
	for _, w := range screenWidths {
		m := screenDetailModel(t, w, screenFixtures(t)["05-wide-chars"])
		for _, line := range screenLines(m.buildDetailContent(w)) {
			for _, r := range strings.TrimLeft(line, " ") {
				if strings.ContainsRune("。、，．！？）」』】", r) {
					t.Errorf("width %d: a line starts with %c: %q", w, r, line)
				}
				break
			}
		}
	}
}

// TestScreens_AttachmentBannerKeepsExtension: the badge cut its names at
// the very end ("…filename (final) (2).…"), leaving a dot and dropping
// the extension. Cut as the attachment list cuts, the badge on the Date
// line ends "….pdf" before its key hint.
func TestScreens_AttachmentBannerKeepsExtension(t *testing.T) {
	m := screenDetailModel(t, 120, screenFixtures(t)["08-attachments"])
	lines := screenLines(m.buildDetailContent(120))
	idx := briefLineAt(lines, "Date")
	if idx < 0 {
		t.Fatalf("no Date line in 08-attachments at 120:\n%s", strings.Join(lines, "\n"))
	}
	if line := lines[idx]; !strings.Contains(line, "….pdf <v>") {
		t.Errorf("badge cut lost the extension: %q", line)
	}
	if line := lines[idx]; strings.Contains(line, "(2).…") {
		t.Errorf("badge ends on the name's last dot: %q", line)
	}
}

// TestScreens_AttachmentBadgeOnDateAt80: the many-attachments fixture at
// 80 carries no attachment line of its own; the Date line ends the badge
// -- count, a name cut with its extension kept, and the key -- and the
// header block is one line shorter than the badge line plus the rows.
func TestScreens_AttachmentBadgeOnDateAt80(t *testing.T) {
	m := screenDetailModel(t, 80, screenFixtures(t)["08-attachments"])
	content := m.buildDetailContent(80)
	lines := screenLines(content)
	for _, line := range lines {
		if strings.HasPrefix(line, "📎") || strings.HasPrefix(line, "Attachments") {
			t.Errorf("a line of its own carries the attachments: %q", line)
		}
	}
	idx := briefLineAt(lines, "Date")
	if idx < 0 {
		t.Fatalf("no Date line in 08-attachments at 80:\n%s", strings.Join(lines, "\n"))
	}
	line := lines[idx]
	if !strings.HasSuffix(strings.TrimRight(line, " "), "<v>") {
		t.Errorf("the Date line does not end in the badge key: %q", line)
	}
	if !strings.Contains(line, "📎 9:") {
		t.Errorf("the Date line lacks the badge count: %q", line)
	}
	if !strings.Contains(line, "Quarterly") || !strings.Contains(line, ".pdf") {
		t.Errorf("the Date line holds no name with its extension: %q", line)
	}
	if block := headerBlockLines(lines); len(block) != 4 {
		t.Errorf("the header block is %d lines, want 4 (the rows, the badge sharing one):\n%s", len(block), strings.Join(block, "\n"))
	}
	for _, wide := range tooWide(content, 80) {
		t.Errorf("a line at 80 is clipped: %q", wide)
	}
}

// TestScreens_AttachmentBadgeAt40: at 40 columns no name fits beside the
// Date line, so the badge rides the first other row with room for the
// count alone -- or, where no row has that room, keeps its fallback line.
// Either way the count is never lost and nothing exceeds the pane.
func TestScreens_AttachmentBadgeAt40(t *testing.T) {
	m := screenDetailModel(t, 40, screenFixtures(t)["08-attachments"])
	content := m.buildDetailContent(40)
	lines := screenLines(content)
	for _, wide := range tooWide(content, 40) {
		t.Errorf("a line at 40 is clipped: %q", wide)
	}
	plain := email.StripEscapeSequences(content)
	if strings.Contains(plain, "📎 9:") {
		t.Errorf("a name was cut into the badge where no name fits:\n%s", strings.Join(lines, "\n"))
	}
	countOnly := strings.Contains(plain, "📎 9 <v>")
	fallback := strings.Contains(plain, "📎 Attachments (9):")
	if !countOnly && !fallback {
		t.Errorf("neither the count-only badge nor the fallback line is drawn:\n%s", strings.Join(lines, "\n"))
	}
}

// TestScreens_AttachmentBadgeRemappedKey: the badge's key part names the
// attachments action's key as rebound.
func TestScreens_AttachmentBadgeRemappedKey(t *testing.T) {
	m := screenDetailModel(t, 80, screenFixtures(t)["08-attachments"])
	m.keyMap = rebound(t, `{"format": 1, "message": {"attachments": "9"}}`)
	lines := screenLines(m.buildDetailContent(80))
	idx := briefLineAt(lines, "Date")
	if idx < 0 {
		t.Fatalf("no Date line in 08-attachments at 80:\n%s", strings.Join(lines, "\n"))
	}
	if line := lines[idx]; !strings.HasSuffix(strings.TrimRight(line, " "), "<9>") {
		t.Errorf("the badge does not show the remapped attachments key: %q", line)
	}
}

// TestScreens_AttachmentBadgeAllHeaders: at the all-headers level the
// badge is placed the same way, on whichever row has the room -- here the
// Date row takes the level note, so the badge rides the next row, and the
// two never share a row.
func TestScreens_AttachmentBadgeAllHeaders(t *testing.T) {
	m := screenDetailModel(t, 80, screenFixtures(t)["08-attachments"])
	m.headerLevel = headersAll
	content := m.buildDetailContent(80)
	lines := screenLines(content)
	for _, wide := range tooWide(content, 80) {
		t.Errorf("a line at 80 is clipped: %q", wide)
	}
	_, noteLine := headerNoteLine(lines, "Headers: all headers (i)")
	if strings.Contains(noteLine, "📎") {
		t.Errorf("the badge shares the level note's row: %q", noteLine)
	}
	found := false
	for _, line := range lines {
		if strings.HasSuffix(strings.TrimRight(line, " "), "<v>") && strings.Contains(line, "📎 9:") {
			found = true
		}
	}
	if !found {
		t.Errorf("no header row ends in the badge at the all-headers level:\n%s", strings.Join(lines, "\n"))
	}
}

// TestScreens_QuotedParagraphsStayApart: the lone ">" between two quoted
// paragraphs is drawn, so the attribution under it keeps its own line. The
// screen review found it dropped and "Shall we?" joined to "On Sun, Bob
// wrote:".
func TestScreens_QuotedParagraphsStayApart(t *testing.T) {
	m := newDetailModel(t, 80, 50, "INBOX", nil)
	m.client.(*mailclient.MockMailClient).RawMessages = map[email.ID][]byte{"s": screenFixtures(t)["07-deep-quotes"]}
	m.handleDetailLoaded(m.loadDetailCmd("s")().(detailMsg))
	var lines []string
	for line := range strings.SplitSeq(email.StripEscapeSequences(m.buildDetailContent(80)), "\n") {
		lines = append(lines, strings.TrimRight(line, " "))
	}
	text := strings.Join(lines, "\n")
	if !strings.Contains(text, "> Shall we?\n>\n> On Sun, Bob wrote:") {
		t.Errorf("the quoted paragraphs ran together:\n%s", text)
	}
}

// TestScreens_AttachmentBadgeShowsNoNameStub: at 60 columns the Date line
// had room only for "Quar….pdf" and "i….ics", stubs that name nothing; the
// badge shows the count alone there, and a name again where one fits.
func TestScreens_AttachmentBadgeShowsNoNameStub(t *testing.T) {
	cases := []struct {
		fixture, at60, at120 string
	}{
		{"08-attachments", "📎 9 <v>", "📎 9: Quarterly"},
		{"09-invitation", "⏰ 📎 1 <v>", "⏰ 📎 1: invite.ics <v>"},
	}
	for _, c := range cases {
		for width, want := range map[int]string{60: c.at60, 120: c.at120} {
			m := screenDetailModel(t, width, screenFixtures(t)[c.fixture])
			text := strings.Join(screenLines(m.buildDetailContent(width)), "\n")
			if !strings.Contains(text, want) {
				t.Errorf("%s at %d lacks %q:\n%s", c.fixture, width, want, text)
			}
			for _, line := range strings.Split(text, "\n") {
				if width == 60 && strings.Contains(line, "<v>") && strings.Contains(line, "….") {
					t.Errorf("%s at 60 shows a cut name stub: %q", c.fixture, line)
				}
			}
		}
	}
}
