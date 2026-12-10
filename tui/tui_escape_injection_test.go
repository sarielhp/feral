package tui

import (
	"bytes"
	"fmt"
	"mime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// A message is written by a stranger, and the TUI draws it straight to the
// terminal: a control sequence that survives -- a title set, a clipboard
// write (OSC 52), a status query whose answer is typed back as input (DCS),
// a hyperlink whose text lies about its target -- acts on the user's
// terminal. Mutt had CVEs of this kind. These tests put every family of
// control into every part of a message a screen shows and read what the TUI
// would send to the terminal.

// hostilePayloads are the controls a message carries, each named.
var hostilePayloads = []struct{ name, text string }{
	{"CSI clear screen", "\x1b[2J\x1b[H"},
	{"CSI blink", "\x1b[5m"},
	{"OSC title, BEL", "\x1b]0;PWNED\x07"},
	{"OSC title, ST", "\x1b]2;PWNED\x1b\\"},
	{"OSC 52 clipboard", "\x1b]52;c;cm0gLXJmIH4=\x07"},
	{"OSC 8 lying link", "\x1b]8;;https://evil.example/\x1b\\click\x1b]8;;\x1b\\"},
	{"DCS query", "\x1bP+q544e\x1b\\"},
	{"APC graphics", "\x1b_Ga=d\x1b\\"},
	{"C1 CSI", "\u009b2J"},
	{"C1 OSC", "\u009d0;PWNED\u009c"},
	{"bell, backspace, CR", "\x07\x08\x08\rFAKE"},
	{"NUL, VT, FF, DEL", "\x00\x0b\x0c\x7f"},
}

// hostileText is every payload, each between markers.
func hostileText() string {
	var b strings.Builder
	for i, p := range hostilePayloads {
		fmt.Fprintf(&b, "<%d>%s", i, p.text)
	}
	return b.String()
}

// hostileMessage carries the payloads raw and RFC 2047-encoded in its
// headers, raw in its plain body, as a Latin-1 0x9B (C1 CSI once decoded) and
// in an attachment's name.
func hostileMessage() []byte {
	raw, enc := hostileText(), mime.BEncoding.Encode("utf-8", hostileText())
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s <mallory@example.net>\r\n", enc)
	fmt.Fprintf(&b, "To: \"%s\" <ann@example.com>, %s <bob@example.com>\r\n", strings.ReplaceAll(raw, `"`, ""), enc)
	fmt.Fprintf(&b, "Cc: %s <carol@example.com>\r\n", enc)
	fmt.Fprintf(&b, "Subject: Invoice %s %s\r\n", raw, enc)
	fmt.Fprintf(&b, "X-Evil: %s\r\nX-Evil-Encoded: %s\r\n", raw, enc)
	b.WriteString("Date: Tue, 24 Nov 2026 09:00:00 +0000\r\nMIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: multipart/mixed; boundary=\"b\"\r\n\r\n")
	b.WriteString("--b\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nBody " + raw + "\r\n")
	b.WriteString("--b\r\nContent-Type: text/plain; charset=iso-8859-1\r\nContent-Transfer-Encoding: 8bit\r\n" +
		"Content-Disposition: inline\r\n\r\nLatin \x9b2J one\r\n")
	fmt.Fprintf(&b, "--b\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=\"%s.pdf\"\r\n\r\nAAAA\r\n",
		strings.ReplaceAll(raw, `"`, ""))
	b.WriteString("--b--\r\n")
	return b.Bytes()
}

// terminalHazards are the controls in out that did not come from the TUI
// itself. The TUI emits SGR colours, bubblezone marks and OSC 8 links it
// built; anything else is a sender's.
func terminalHazards(out string) []string {
	var found []string
	for i := 0; i < len(out); {
		r, size := utf8.DecodeRuneInString(out[i:])
		switch {
		case r == '\x1b':
			n, ok := ownEscape(out[i:])
			if !ok {
				found = append(found, fmt.Sprintf("%q at %d", out[i:min(len(out), i+12)], i))
			}
			i += n
			continue
		case r == '\n' || r == '\t':
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			found = append(found, fmt.Sprintf("control %U at %d", r, i))
		case r == utf8.RuneError && size == 1:
			found = append(found, fmt.Sprintf("invalid byte %#x at %d", out[i], i))
		}
		i += size
	}
	return found
}

// ownEscape reads the escape sequence at the start of s and reports whether
// it is one the TUI emits: SGR (CSI ... m), a bubblezone mark (CSI digits z),
// or an OSC 8 link to a target the message did not hide behind other text.
func ownEscape(s string) (n int, ok bool) {
	if len(s) < 2 {
		return len(s), false
	}
	switch s[1] {
	case '[':
		j := 2
		for j < len(s) && (s[j] >= 0x30 && s[j] <= 0x3f || s[j] >= 0x20 && s[j] <= 0x2f) {
			j++
		}
		if j == len(s) {
			return len(s), false
		}
		return j + 1, s[j] == 'm' && !strings.Contains(s[:j+1], "[5m") || s[j] == 'z'
	case ']':
		end := strings.IndexAny(s, "\x07")
		if st := strings.Index(s, "\x1b\\"); st >= 0 && (end < 0 || st < end) {
			end = st + 1
		}
		if end < 0 {
			return len(s), false
		}
		seq := s[:end+1]
		return end + 1, strings.HasPrefix(seq, "\x1b]8;") && !strings.Contains(seq, "evil.example")
	}
	return 2, false
}

// requireNoHazards fails on every sender control in screen.
func requireNoHazards(t *testing.T, where, screen string) {
	t.Helper()
	if found := terminalHazards(screen); len(found) > 0 {
		t.Errorf("%s: %d sender control(s) reach the terminal, first %s", where, len(found), strings.Join(found[:min(5, len(found))], "; "))
	}
}

func TestEscapeInjection_MessageListShowsNoSenderControls(t *testing.T) {
	parsed := email.ParseReader(bytes.NewReader(hostileMessage()), "evil", "")
	if parsed == nil {
		t.Fatal("the hostile message did not parse")
	}
	m := newDetailModel(t, 120, 30, "INBOX", []email.Email{*parsed})
	m.mode = modeIndex
	requireNoHazards(t, "list", m.View())
}

func TestEscapeInjection_MessageViewShowsNoSenderControls(t *testing.T) {
	for level := range headerLevelCount {
		t.Run(level.String(), func(t *testing.T) {
			m := newDetailModel(t, 120, 200, "INBOX", nil)
			m.client.(*mailclient.MockMailClient).RawMessages = map[email.ID][]byte{"evil": hostileMessage()}
			m.handleDetailLoaded(m.loadDetailCmd("evil")().(detailMsg))
			m.headerLevel = level
			m.detailVpDirty = true
			screen := m.View()
			requireNoHazards(t, "message view", screen)
			if !strings.Contains(email.StripEscapeSequences(screen), "Invoice") {
				t.Errorf("the subject is not on the screen at all:\n%s", email.StripEscapeSequences(screen))
			}
		})
	}
}
