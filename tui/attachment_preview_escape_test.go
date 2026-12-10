package tui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
)

// A text attachment is sender bytes. Its previews -- the modal's wrapped
// text and the code viewer's (bat, or the raw fallback) -- must not carry
// the sender's escape sequences or controls to the terminal: the message
// body is stripped at parse time for exactly this reason (see
// tui_escape_injection_test.go), and an attachment preview is no safer.
func TestAttachmentPreviewEscape(t *testing.T) {
	att := email.Attachment{Filename: "notes.txt", ContentType: "text/plain",
		Data: []byte("hello \x1b]52;c;ZXZpbA==\x07 \x1b[2Jworld\x07 end")}
	got := generateAttachmentPreviewText(att, 40)
	if strings.Contains(got, "\x1b") || strings.ContainsRune(got, '\a') {
		t.Errorf("modal text preview carries sender escapes/controls: %q", got)
	}
	if !strings.Contains(got, "hello") || !strings.Contains(got, "world") {
		t.Errorf("modal text preview lost the readable text: %q", got)
	}
	code := renderCodeAttachmentPreview(att, 40)
	if strings.Contains(code, "\x1b]52") || strings.Contains(code, "\x1b[2J") {
		t.Errorf("code preview carries sender escapes: %q", code)
	}
}
