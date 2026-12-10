package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sarielhp/feral/email"
)

// SanitizeFilename is documented as reducing a sender's filename to a bare
// name every save and open path joins onto a directory. A sender can send
// a name far beyond a filesystem component limit (255 bytes): the name
// survives sanitizing whole, and every sink that joins it --
// writeTempAttachment on Enter, writeNewFile in the save dialog -- fails
// with ENAMETOOLONG, so the attachment cannot be opened or saved at all.
// A sanitized name must fit a component limit, stay valid UTF-8 (never cut
// inside a letter) and keep its extension, which the opener routes on.
func TestSanitizeFilename_LengthBound(t *testing.T) {
	for _, in := range []string{
		strings.Repeat("a", 300) + ".txt",
		strings.Repeat("é", 200) + ".txt",
	} {
		got := email.SanitizeFilename(in)
		if len(got) > 255 {
			t.Errorf("SanitizeFilename(%d-byte name) is %d bytes, want at most 255 so it can be created on disk", len(in), len(got))
		}
		if !utf8.ValidString(got) {
			t.Errorf("SanitizeFilename(%q…) is not valid UTF-8: %q", in[:20], got)
		}
		if !strings.HasSuffix(got, ".txt") {
			t.Errorf("SanitizeFilename(%q…) = %q, want the .txt extension kept", in[:20], got)
		}
	}
}
