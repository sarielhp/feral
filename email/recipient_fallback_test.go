package email

import (
	"mime"
	"testing"
)

// ParseRecipientList promises to handle malformed entries gracefully. When
// one entry is malformed, its fallback decodes the whole header first and
// splits afterwards, so a comma decoded out of a good recipient's encoded
// name becomes a separator: the name's first half turns into a fake
// recipient and the good recipient keeps only its second half as name.
func TestRecipientFallbackCommaInEncodedName(t *testing.T) {
	name := "Žužić, Đurđica"
	hdr := mime.QEncoding.Encode("UTF-8", name) + " <a@example.com>, garbage"

	recips := ParseRecipientList(nil, hdr)
	if len(recips) != 2 {
		t.Fatalf("ParseRecipientList(%q) = %+v, want the good recipient and the garbage entry", hdr, recips)
	}
	if recips[0].Name != name || recips[0].Address != "a@example.com" {
		t.Errorf("first recipient = %+v, want name %q at a@example.com", recips[0], name)
	}
	if recips[1].Address != "garbage" {
		t.Errorf("second recipient = %+v, want the malformed entry kept as garbage", recips[1])
	}
}
