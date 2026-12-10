package email

import (
	"testing"
)

// DecodeURLDefense reports (original, false) when a URL cannot be decoded
// (the v1 path does this on an unescape failure). The v2 path must do the
// same: when its QueryUnescape fails it currently returns the
// half-transformed string (still percent-encoded, e.g. "https%3A//...")
// with ok=true, so UnwrapURLDefenseInText replaces the sender's URL with
// that mangled string presented as the decoded destination.
func TestDecodeURLDefenseV2UnescapeFailure(t *testing.T) {
	u := "https://urldefense.proofpoint.com/v2/url?u=https-3A__example.com_100%25link&d=x"
	clean, ok := DecodeURLDefense(u)
	if ok {
		t.Fatalf("DecodeURLDefense on a v2 URL whose unescape fails: got ok=true and clean=%q, want ok=false", clean)
	}
}
