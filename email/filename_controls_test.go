package email

import (
	"strings"
	"testing"
	"unicode"
)

// SanitizeFilename strips terminal escape sequences and control characters
// (its doc), and attachment names are shown verbatim in lists. An RFC 2231
// filename can carry TAB/CR/LF percent-encoded; none of those controls may
// survive into the name a listing draws on one line.
func TestFilenameControls(t *testing.T) {
	raw := "From: a@example.com\r\nSubject: x\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=B\r\n\r\n" +
		"--B\r\nContent-Type: application/octet-stream\r\n" +
		"Content-Disposition: attachment; filename*=utf-8''evil%09%0D%0Aname.txt\r\n\r\nZZ\r\n--B--\r\n"
	atts, err := ExtractAttachments([]byte(raw))
	if err != nil {
		t.Fatalf("ExtractAttachments: %v", err)
	}
	if len(atts) != 1 {
		t.Fatalf("got %d attachments, want 1", len(atts))
	}
	name := atts[0].Filename
	for _, r := range name {
		if unicode.IsControl(r) {
			t.Errorf("attachment filename %q keeps control %q", name, r)
		}
	}
	if !strings.Contains(name, "evil") || !strings.Contains(name, ".txt") {
		t.Errorf("attachment filename %q lost the name's text", name)
	}
	// The direct sanitizer carries the same promise.
	if got := SanitizeFilename("evil\nname\t.txt"); strings.IndexFunc(got, unicode.IsControl) >= 0 {
		t.Errorf("SanitizeFilename kept a control: %q", got)
	}
}
