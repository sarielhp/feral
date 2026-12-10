package email

import (
	"bytes"
	"net/mail"
	"strings"
	"testing"
)

// The quote attribution is sender text drawn in the compose view. The From
// header is RFC2047-decoded and stripped of terminal escapes there; the Date
// header written into the same "On <date>, <from> wrote:" line must be too,
// or a Date carrying an escape sequence reaches the terminal untouched.
func TestReplyQuoteDate(t *testing.T) {
	raw := "From: Ann <ann@example.com>\r\n" +
		"Date: Mon\x1b[31m, 1 Jan 2024 10:00:00 +0000\r\n" +
		"Subject: hi\r\nContent-Type: text/plain\r\n\r\nbody text\r\n"
	msg, err := mail.ReadMessage(bytes.NewReader([]byte(raw)))
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	quote := FormatReplyQuote(msg)
	if strings.ContainsRune(quote, '\x1b') {
		t.Errorf("quote attribution keeps an escape sequence: %q", quote)
	}
	if !strings.Contains(quote, "1 Jan 2024") || !strings.Contains(quote, "> body text") {
		t.Errorf("quote lost its date or body: %q", quote)
	}
}
