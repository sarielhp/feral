package tui

import (
	"bytes"
	"os"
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
