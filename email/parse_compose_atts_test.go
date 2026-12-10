package email

import (
	"testing"
)

// ParseRFC822ToCompose returns an error for a message it cannot parse, and
// its callers (draft resume) report that error. A single-part attachment
// whose base64 cannot be decoded makes ExtractAttachments fail; that
// failure must be returned, not converted into a successful conversion
// with the attachment silently dropped (a resumed draft saved afterwards
// would lose it without a trace).
func TestParseRFC822ToComposeAttachmentError(t *testing.T) {
	raw := "From: a@example.com\r\nTo: b@example.com\r\nSubject: x\r\n" +
		"Content-Type: application/octet-stream; name=\"x.bin\"\r\n" +
		"Content-Disposition: attachment; filename=\"x.bin\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n!!!not-valid-base64!!!\r\n"
	cm, err := ParseRFC822ToCompose([]byte(raw))
	if err == nil {
		t.Fatalf("ParseRFC822ToCompose on undecodable attachment: got nil error and cm=%+v, want the ExtractAttachments error", cm)
	}
}
