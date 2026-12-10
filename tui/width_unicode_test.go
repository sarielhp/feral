package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/unicodetest"
)

// The attachment list's size column lines up whatever script a file is named
// in: the name was cut and padded by bytes, so a cut fell inside a letter and
// a Japanese name pushed the size out of line.
func TestAttachmentList_ColumnsLineUpInAnyScript(t *testing.T) {
	mockClient := &mailclient.MockMailClient{Cfg: &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir())}}
	m := newTuiModel(mockClient, "INBOX", nil)
	m.width, m.height = 120, 60
	m.emails = []email.Email{{ID: "msg-1", Subject: "files"}}
	m.attachments = []email.Attachment{{Filename: "plain.txt", ContentType: "text/plain", Data: []byte("12345")}}
	for _, p := range unicodetest.People { // a file named after each invented person
		m.attachments = append(m.attachments, email.Attachment{Filename: p.Name + " report.pdf", ContentType: "application/pdf", Data: []byte("12345")})
	}
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	screen := ansi.Strip(res.(*tuiModel).View())
	cols, rows := map[int]bool{}, 0
	for _, line := range strings.Split(screen, "\n") {
		if i := strings.Index(line, "5 B"); i >= 0 && strings.Contains(line, "] ") {
			cols[terminal.Cells(line[strings.Index(line, "] ")+2:i])] = true // from the name: row numbers differ in width
			rows++
		}
	}
	if rows != len(m.attachments) || len(cols) != 1 {
		t.Fatalf("size column at cells %v; want one:\n%s", cols, screen)
	}
}

// The unsubscribe preview wraps by cells, so a line of wide text never
// overflows its box; and a box too narrow for the indent still ends.
func TestWrapUnsubPreview_WrapsByCells(t *testing.T) {
	preview := "https://example.com/取り消し/日本語のとても長いリンク/ここをクリックしてください"
	for _, w := range []int{1, 3, 8, 9, 20, 40} {
		for _, line := range wrapUnsubPreview(preview, w) {
			if line != "  …" && terminal.Cells(line) > max(w, 2) { // the overflow mark
				t.Errorf("width %d: line %q is %d cells", w, line, terminal.Cells(line))
			}
		}
	}
}

// The attachment list's title cuts the subject by cells: cut by bytes, a
// Croatian subject broke inside a letter.
func TestAttachmentList_TitleCutsTheSubjectWhole(t *testing.T) {
	mockClient := &mailclient.MockMailClient{Cfg: &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir())}}
	m := newTuiModel(mockClient, "INBOX", nil)
	m.width, m.height = 120, 30
	m.emails = []email.Email{{ID: "msg-1", Subject: strings.Repeat("Žužić ", 10)}} // 9 bytes each: byte 37 is inside a Ž
	m.attachments = []email.Attachment{{Filename: "a.txt", ContentType: "text/plain", Data: []byte("x")}}
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	screen := ansi.Strip(res.(*tuiModel).View())
	if !utf8.ValidString(screen) || strings.ContainsRune(screen, utf8.RuneError) {
		t.Fatalf("the subject was cut inside a character:\n%s", screen)
	}
	if !strings.Contains(screen, "Message: Žužić Žužić") {
		t.Fatalf("no subject in the title:\n%s", screen)
	}
}
