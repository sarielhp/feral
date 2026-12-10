package email

import (
	"strings"
	"testing"
)

// SanitizeFilename is documented as reducing a sender's filename to a bare,
// terminal-safe basename, shown verbatim in attachment lists. Explicit bidi
// controls (U+202E and its kin) are not letters: left in a name they reorder
// how the name and its extension read on a bidi-aware terminal. An RFC 2231
// filename carrying %E2%80%AE must not keep it.
func TestFilenameBidi(t *testing.T) {
	bidiControls := []rune{'\u202a', '\u202b', '\u202c', '\u202d', '\u202e', '\u2066', '\u2067', '\u2068', '\u2069'}
	raw := "From: a@example.com\r\nSubject: x\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=B\r\n\r\n" +
		"--B\r\nContent-Type: application/octet-stream\r\n" +
		"Content-Disposition: attachment; filename*=utf-8''evil%E2%80%AEtxt.exe\r\n\r\nZZ\r\n--B--\r\n"
	atts, err := ExtractAttachments([]byte(raw))
	if err != nil {
		t.Fatalf("ExtractAttachments: %v", err)
	}
	if len(atts) != 1 {
		t.Fatalf("got %d attachments, want 1", len(atts))
	}
	name := atts[0].Filename
	for _, r := range bidiControls {
		if strings.ContainsRune(name, r) {
			t.Errorf("attachment filename %q keeps bidi control %U", name, r)
		}
	}
	if !strings.Contains(name, "evil") || !strings.HasSuffix(name, ".exe") {
		t.Errorf("attachment filename %q lost the name's text", name)
	}
	if got := SanitizeFilename("evil\u202etxt.exe"); strings.ContainsRune(got, '\u202e') {
		t.Errorf("SanitizeFilename kept U+202E: %q", got)
	}
}
