package email

import (
	"strings"
	"testing"
)

// StripAttachmentsFromEML must report a failure to rewrite a nested
// multipart part as an error. Currently a nested rewrite failure (here a
// boundary multipart.Writer.SetBoundary refuses) is swallowed, the
// original nested part is kept verbatim, and because a top-level target
// was stripped the call returns stripped=true with a nil error while the
// nested target attachment is still present in the result.
func TestStripNestedRewriteError(t *testing.T) {
	longBoundary := strings.Repeat("n", 80)
	raw := "From: a@example.com\r\nTo: b@example.com\r\nSubject: x\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"OUTER\"\r\n\r\n" +
		"--OUTER\r\nContent-Type: multipart/mixed; boundary=\"" + longBoundary + "\"\r\n\r\n" +
		"--" + longBoundary + "\r\nContent-Type: application/pdf; name=\"secret.pdf\"\r\n" +
		"Content-Disposition: attachment; filename=\"secret.pdf\"\r\n\r\nSECRETBYTES\r\n" +
		"--" + longBoundary + "--\r\n" +
		"--OUTER\r\nContent-Type: application/pdf; name=\"other.pdf\"\r\n" +
		"Content-Disposition: attachment; filename=\"other.pdf\"\r\n\r\notherbytes\r\n" +
		"--OUTER--\r\n"
	out, stripped, err := StripAttachmentsFromEML([]byte(raw), []string{"secret.pdf", "other.pdf"})
	if err == nil {
		t.Fatalf("StripAttachmentsFromEML with a failing nested rewrite: got nil error, stripped=%v, secret still present=%v; want the nested error reported, not a partial success", stripped, strings.Contains(string(out), "SECRETBYTES"))
	}
}
