package tui

import (
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"
)

// The top-bar prompts scroll left on the input while keeping their label, so
// the tail and cursor of a long query stay visible at 60 columns.
func TestTopBarPrompt_KeepsLabelAndTypedTail(t *testing.T) {
	const tail = "Z9Y8X7W6"
	query := strings.Repeat("q", 32) + tail
	cases := []struct {
		name  string
		label string
		open  func(*tuiModel)
	}{
		{"tag pattern", "Tag Pattern:", func(m *tuiModel) { press(m, "T") }},
		{"filter", "/", func(m *tuiModel) { press(m, "/") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := hintListModel(t, 60, 24, 5)
			tc.open(m)
			typeKeys(m, query)
			first := strings.Split(screenText(m), "\n")[0]
			if !strings.Contains(first, tc.label) {
				t.Errorf("prompt label %q lost: %q", tc.label, first)
			}
			if !strings.Contains(first, tail) {
				t.Errorf("typed tail %q lost: %q", tail, first)
			}
			if !strings.Contains(first, "█") {
				t.Errorf("prompt cursor lost: %q", first)
			}
			if w := terminal.Cells(first); w > 60 {
				t.Errorf("top line is %d cells at width 60: %q", w, first)
			}
		})
	}
}

// At 60 columns the tagged count is still shown (shortened if needed)
// instead of being dropped outright.
func TestTopBar_NarrowKeepsTaggedCount(t *testing.T) {
	m := hintListModel(t, 60, 24, 30)
	m.taggedIDs = map[email.ID]bool{"m01": true, "m02": true}
	bar := email.StripEscapeSequences(renderTopBar(m))
	if !strings.Contains(bar, "2 tagged") && !strings.Contains(bar, "2 tg") && !strings.Contains(bar, "+2") {
		t.Errorf("tagged count dropped at 60 columns: %q", bar)
	}
	if !strings.Contains(bar, "30 unread") {
		t.Errorf("unread count lost at 60 columns: %q", bar)
	}
	if w := terminal.Cells(bar); w > 60 {
		t.Errorf("top bar is %d cells at width 60: %q", w, bar)
	}
}

// Under help the list background is exactly the list without help: the
// bottom line is still there and the visible row count does not change.
func TestOverlayBase_HelpKeepsListFooterAndRows(t *testing.T) {
	m := hintListModel(t, 80, 24, 30)
	baseLines := strings.Split(screenText(m), "\n")
	if len(baseLines) != 24 {
		t.Fatalf("base view has %d lines, want 24", len(baseLines))
	}
	last := baseLines[len(baseLines)-1]
	if !strings.Contains(last, "E archive") || !strings.Contains(last, "12/30") {
		t.Fatalf("base bottom line = %q", last)
	}
	press(m, "?")
	if !m.showHelp {
		t.Fatal("? did not open help")
	}
	helpLines := strings.Split(screenText(m), "\n")
	if len(helpLines) != len(baseLines) {
		t.Fatalf("help view has %d lines, want %d", len(helpLines), len(baseLines))
	}
	if helpLines[len(helpLines)-1] != last {
		t.Errorf("list footer under help = %q, want %q", helpLines[len(helpLines)-1], last)
	}
}

// Help over the open folder tree dims the tree, not the list below it.
func TestOverlayBase_HelpDimsFolderTree(t *testing.T) {
	m := folderBarModel(t)
	m.width, m.height = 90, 30
	if !m.treeOpen {
		t.Fatal("fixture tree not open")
	}
	press(m, "?")
	if !m.showHelp {
		t.Fatal("? did not open help")
	}
	view := screenText(m)
	lines := strings.Split(view, "\n")
	if !strings.HasPrefix(lines[0], " [F") {
		t.Errorf("help background top bar is not the tree's: %q", lines[0])
	}
	if !strings.Contains(view, "/:Search") {
		t.Errorf("help background lost the tree key bar:\n%s", view)
	}
}

// Dialogs taller than the terminal keep their top border and title while
// their body is cut, instead of being returned whole.
func TestDimmedOverlay_CropsTallDialogBody(t *testing.T) {
	base := strings.Repeat("base\n", 8)
	content := "╭────╮\n│ TITLE │\n"
	for i := range 20 {
		content += fmt.Sprintf("│ body %02d │\n", i)
	}
	content += "│ HINT │\n╰────╯"
	out := renderDimmedOverlay(40, 8, base, content)
	lines := strings.Split(ansi.Strip(out), "\n")
	if len(lines) != 8 {
		t.Fatalf("overlay has %d lines, want 8", len(lines))
	}
	plain := strings.Join(lines, "\n")
	for _, want := range []string{"╭────╮", "TITLE", "HINT"} {
		if !strings.Contains(plain, want) {
			t.Errorf("cropped dialog lost %q:\n%s", want, plain)
		}
	}
}

// The sort menu and the save-folder picker fit 40x15 with their top border
// and footer hints visible.
func TestDialogsFitAt40x15(t *testing.T) {
	check := func(t *testing.T, m *tuiModel, title, hint string) {
		t.Helper()
		view := screenText(m)
		lines := strings.Split(view, "\n")
		if len(lines) > m.height {
			t.Fatalf("view has %d lines, want at most %d:\n%s", len(lines), m.height, view)
		}
		for _, line := range lines {
			if w := terminal.Cells(line); w > m.width {
				t.Errorf("line is %d cells at width %d: %q", w, m.width, line)
			}
		}
		if !strings.Contains(view, "╭") && !strings.Contains(view, "┌") {
			t.Errorf("dialog top border missing:\n%s", view)
		}
		if !strings.Contains(view, title) {
			t.Errorf("dialog title %q missing:\n%s", title, view)
		}
		if !strings.Contains(view, hint) {
			t.Errorf("dialog hint/footer %q missing:\n%s", hint, view)
		}
	}
	t.Run("sort", func(t *testing.T) {
		m := hintListModel(t, 40, 15, 3)
		press(m, "o")
		if !m.sortMenuOpen {
			t.Fatal("o did not open the sort menu")
		}
		check(t, m, "SORT MESSAGES", "Esc: close")
	})
	t.Run("save folder", func(t *testing.T) {
		m, _ := setupTestSaveFolderModel(t)
		m.width, m.height = 40, 15
		press(m, "s")
		if !m.savingMessageToFolder {
			t.Fatal("s did not open the save-folder picker")
		}
		check(t, m, "COPY TO FOLDER/LABEL", "[Esc] Cancel")
	})
}

// The aliases modal footer wraps onto several rows instead of being cut
// mid-hint at narrow widths.
func TestAliasesFooterFitsWithoutCuttingHints(t *testing.T) {
	for _, width := range []int{60, 80} {
		m := aliasModel(t)
		m.width, m.height = width, 30
		press(m, "f6")
		if m.aliasView == nil {
			t.Fatal("f6 did not open aliases")
		}
		view := stripANSI(m.View())
		for _, want := range []string{"Ctrl+n: new alias", "Ctrl+E: edit alias and name", "Esc: close"} {
			if !strings.Contains(view, want) {
				t.Errorf("width %d: aliases footer lost %q:\n%s", width, want, view)
			}
		}
		for _, line := range strings.Split(view, "\n") {
			if w := terminal.Cells(line); w > width {
				t.Errorf("width %d: line is %d cells: %q", width, w, line)
			}
		}
	}
}

// The rule form's focused field stays in the same column as the others; the
// cursor at the value marks focus instead.
func TestRuleForm_FieldsShareLabelColumn(t *testing.T) {
	const label = "Match on:"
	for _, focused := range []bool{false, true} {
		lines := ruleFormFieldLines("Match on", "sender", focused, 60)
		if len(lines) == 0 {
			t.Fatal("no field lines")
		}
		plain := ansi.Strip(lines[0])
		if col := displayColumn(plain, label); col != 2 {
			t.Errorf("focused=%v: %q starts at column %d, want 2", focused, plain, col)
		}
	}
	f := ruleFormModel(t)
	openRuleForm(t, f)
	plain := ansi.Strip(f.m.View())
	matchLine, actionLine := "", ""
	for _, line := range strings.Split(plain, "\n") {
		if strings.Contains(line, label) {
			matchLine = line
		}
		if strings.Contains(line, "Action:") {
			actionLine = line
		}
	}
	if matchLine == "" || actionLine == "" {
		t.Fatalf("form fields missing:\n%s", plain)
	}
	if displayColumn(matchLine, label) != displayColumn(actionLine, "Action:") {
		t.Errorf("label columns differ:\n%q\n%q", matchLine, actionLine)
	}
}

// The attachment viewer header is cut to the pane with an ellipsis instead
// of wrapping onto a second row.
func TestAttachmentViewerHeaderFitsWidth(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		m := newDetailModel(t, width, 24, "INBOX", []email.Email{{ID: "att", Subject: "Subject"}})
		m.attachments = []email.Attachment{{
			Filename:    strings.Repeat("quarterly-report-", 8) + "final.pdf",
			ContentType: "application/pdf",
			Data:        make([]byte, 4096),
		}}
		m.attachmentListOpen = true
		m.attachmentListCursor = 0
		m.attachmentViewerOpen = true
		m.attachmentViewerVp = viewport.New(max(20, width-4), 10)
		view := screenText(m)
		lines := strings.Split(view, "\n")
		if len(lines) < 2 {
			t.Fatalf("width %d: view too short:\n%s", width, view)
		}
		header := lines[0]
		if w := terminal.Cells(header); w > width {
			t.Errorf("width %d: header is %d cells: %q", width, w, header)
		}
		if !strings.Contains(header, "Attachment:") || !strings.Contains(header, "…") {
			t.Errorf("width %d: header is not the cut header: %q", width, header)
		}
	}
}

// A long URL inside angle brackets stays within the wrap width: the two
// bracket cells are part of the line budget.
func TestReplyWrap_AngleBracketedLinkFits60(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "wezterm")
	url := "https://example.com/" + strings.Repeat("a", 80)
	body := "See <" + url + "> for details."
	cs := render.ColorReplyLinesWrap(body, 60)
	var plain strings.Builder
	for _, seg := range cs.Segments {
		plain.WriteString(seg.Text)
	}
	text := email.StripEscapeSequences(plain.String())
	for _, line := range strings.Split(text, "\n") {
		if w := email.VisibleStringWidth(line); w > 60 {
			t.Errorf("wrapped line is %d cells: %q", w, line)
		}
	}
	if !strings.Contains(text, "<https://") || !strings.Contains(text, ">") {
		t.Errorf("bracketed link lost:\n%s", text)
	}
}

// Diagnostics log lines end in an ellipsis when cut, and the footer fits
// without pushing content out of the terminal.
func TestDiagnosticsPanel_TruncatesLogLinesAndFitsFooter(t *testing.T) {
	oldLog := slog.Default()
	oldWriter := log.Writer()
	app.InitTuiLogger(t.TempDir())
	t.Cleanup(func() {
		app.CloseTuiLogger()
		log.SetOutput(oldWriter)
		slog.SetDefault(oldLog)
	})
	const marker = "MARKER-"

	for _, width := range []int{60, 80} {
		m := hintListModel(t, width, 12, 3)
		slog.Info(marker + strings.Repeat("x", 180))
		m.showDiag = true
		view := screenText(m)
		lines := strings.Split(view, "\n")
		if len(lines) > m.height {
			t.Errorf("width %d: diagnostics view has %d lines, want at most %d", width, len(lines), m.height)
		}
		for _, line := range lines {
			if w := terminal.Cells(line); w > width {
				t.Errorf("width %d: line is %d cells: %q", width, w, line)
			}
		}
		found := false
		for _, line := range lines {
			if strings.Contains(line, marker) {
				found = true
				if !strings.Contains(line, "…") {
					t.Errorf("width %d: long log line was hard-cut without an ellipsis: %q", width, line)
				}
			}
		}
		if !found {
			t.Errorf("width %d: log line missing from diagnostics:\n%s", width, view)
		}
		for _, hint := range []string{"Diagnostics Panel", "Ctrl+D: Close", "j/k: Scroll", "End: Bottom"} {
			if !strings.Contains(view, hint) {
				t.Errorf("width %d: diagnostics footer lost %q:\n%s", width, hint, view)
			}
		}
	}
}

// The busy notice is centred on the whole screen, not the top half.
func TestLoadingOverlay_CentredOnFullScreen(t *testing.T) {
	m := hintListModel(t, 80, 24, 3)
	m.showLoad = loadConversation
	view := screenText(m)
	lines := strings.Split(view, "\n")
	if len(lines) != 24 {
		t.Fatalf("loading view has %d lines, want 24", len(lines))
	}
	idx := -1
	for i, line := range lines {
		if strings.Contains(line, "Building conversation") {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatalf("loading notice missing:\n%s", view)
	}
	wantTop := (m.height - 1) / 2
	if idx < wantTop-1 || idx > wantTop+1 {
		t.Errorf("loading notice on row %d, want near the middle row %d", idx, wantTop)
	}
}

// Help wording, the view editor's own group, the Flagged view's key hint,
// the pane actions' wording, the pipe prompt's label, and a missing pipe
// command's error.
func TestHelpAndPipeWording(t *testing.T) {
	m := helpModel(t)
	entries := m.helpEntries()
	menus, editorRows, flaggedRows, paneRows := 0, 0, 0, 0
	for _, e := range entries {
		if e.action == "menu" {
			menus++
			if e.desc != "Menu bar (Mail, Message, View)" {
				t.Errorf("menu entry = %q, want the menu bar wording", e.desc)
			}
		}
		if e.group == "View editor (Ctrl+v)" {
			editorRows++
			if strings.HasPrefix(e.desc, "View editor:") {
				t.Errorf("view editor row still repeats its group in the description: %q", e.desc)
			}
		}
		if strings.HasPrefix(e.desc, "View editor:") {
			t.Errorf("row %q stays in group %q instead of its own group", e.desc, e.group)
		}
		if e.view == flaggedViewName {
			flaggedRows++
			if e.keyText != "f → Flagged" {
				t.Errorf("Flagged view key cell = %q, want %q", e.keyText, "f → Flagged")
			}
		}
		if e.action == actFocusPane || e.action == actHidePane {
			paneRows++
			if !strings.Contains(e.desc, "invitation pane") {
				t.Errorf("%s description = %q, want the invitation pane", e.action, e.desc)
			}
		}
	}
	for name, n := range map[string]int{"menu": menus, "view editor": editorRows, "flagged": flaggedRows, "pane action": paneRows} {
		if n == 0 {
			t.Errorf("no %s help rows found", name)
		}
	}

	pm := hintListModel(t, 80, 24, 3)
	press(pm, "|")
	first := strings.Split(screenText(pm), "\n")[0]
	if !strings.Contains(first, "Pipe to command: ") {
		t.Errorf("pipe prompt has no label: %q", first)
	}

	pe := hintListModel(t, 80, 24, 3)
	pe.Update(pipeFinishedMsg{cmd: "definitely-not-a-command", err: &exec.Error{
		Name: "definitely-not-a-command", Err: exec.ErrNotFound,
	}})
	if pe.err == nil || !strings.Contains(pe.err.Error(), "command not found: definitely-not-a-command") {
		t.Errorf("missing pipe command error = %v", pe.err)
	}
	if !strings.Contains(screenText(pe), "command not found: definitely-not-a-command") {
		t.Errorf("missing pipe command error not drawn:\n%s", screenText(pe))
	}
}

// "~" searches the cached folders -- help says so -- and its view starts
// with every thread folded, so glyphs from a thread unfolded in the folder
// do not leak into the all-cache list.
func TestFuzzyAll_HelpSaysCachedAndFoldThreads(t *testing.T) {
	m := helpModel(t)
	found := false
	for _, e := range m.helpEntries() {
		if e.action != "fuzzy_all" {
			continue
		}
		found = true
		if e.desc != "Fuzzy search (every cached folder, this account)" {
			t.Errorf("fuzzy_all entry on %s = %q, want the cached-folder wording", e.screen, e.desc)
		}
	}
	if !found {
		t.Fatal("no fuzzy_all help entry")
	}

	account := cachedir.At(t.TempDir())
	root := "Message-ID: <root@thread.example>\r\nDate: Mon, 1 Jun 2026 10:00:00 +0000\r\nFrom: A <a@example.com>\r\nSubject: Thread topic\r\n\r\nroot"
	reply := "Message-ID: <reply@thread.example>\r\nIn-Reply-To: <root@thread.example>\r\nDate: Mon, 1 Jun 2026 11:00:00 +0000\r\nFrom: B <b@example.com>\r\nSubject: Re: Thread topic\r\n\r\nreply"
	if err := msg.Store(account, "root", []byte(root), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := msg.Store(account, "reply", []byte(reply), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(account, "INBOX", []email.ID{"root", "reply"}); err != nil {
		t.Fatal(err)
	}
	client := &mailclient.MockMailClient{Cfg: &cfg_g.Config{AccountCache: account}}
	lm := newTuiModel(client, "INBOX", nil)
	lm.width, lm.height = 80, 40
	lm.folders = []label.Item{{Name: "INBOX", FullName: "INBOX"}}
	lm.currentF = "INBOX"
	lm.loadCachedEmailsForFolder("INBOX")
	lm.expandedThreads[threadKey{header: "<root@thread.example>"}] = true
	lm.rebuildVisibleEmails()
	if view := screenText(lm); !strings.Contains(view, "┌──") && !strings.Contains(view, "└──") {
		t.Fatalf("fixture thread is not unfolded before ~:\n%s", view)
	}
	press(lm, "~")
	view := screenText(lm)
	if strings.Contains(view, "┌──") || strings.Contains(view, "└──") {
		t.Errorf("unfolded-thread glyphs leaked into ~ view:\n%s", view)
	}
}

// Recent folders fold two spellings of one folder into one entry, both in
// the file and in the F8 picker.
func TestRecentFoldersFoldCaseSpellings(t *testing.T) {
	m, account := recentFixture(t)
	if _, err := cache.RecordRecentFolders(account, "Inbox", "INBOX"); err != nil {
		t.Fatal(err)
	}
	got, err := cache.LoadRecentFolders(account)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "INBOX" {
		t.Fatalf("recorded recent folders = %q, want one INBOX entry", got)
	}
	data, err := json.Marshal([]string{"INBOX", "Inbox", "B"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(account.Path(), "recent_folders.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	m.currentF = "C"
	m = pressKey(m, tea.KeyMsg{Type: tea.KeyF8})
	if len(m.recentFolders) != 2 {
		t.Fatalf("picker lists %q, want one spelling of INBOX and B", m.recentFolders)
	}
	m.recentOpen = false
	m.currentF = "inbox"
	m = pressKey(m, tea.KeyMsg{Type: tea.KeyF8})
	for _, f := range m.recentFolders {
		if strings.EqualFold(f, "INBOX") {
			t.Errorf("current folder Inbox did not hide INBOX: %q", m.recentFolders)
		}
	}
}
