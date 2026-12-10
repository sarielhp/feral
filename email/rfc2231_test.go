package email

import (
	"fmt"
	"mime"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"

	"github.com/sarielhp/feral/unicodetest"
)

// pct percent-encodes every byte of s, as an RFC 2231 value.
func pct(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		fmt.Fprintf(&b, "%%%02X", s[i])
	}
	return b.String()
}

func encodeIn(t *testing.T, enc encoding.Encoding, s string) string {
	t.Helper()
	out, err := enc.NewEncoder().String(s)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// An RFC 2231 file name in a charset other than UTF-8 is decoded from it,
// whole or continued over segments. Go decodes only UTF-8 and US-ASCII: it
// dropped the first form and kept the second's later segments as raw bytes.
func TestParseMediaType_RFC2231InAnyCharset(t *testing.T) {
	zuzic := unicodetest.Zuzic.Name + ".pdf"
	latin2 := pct(encodeIn(t, charmap.ISO8859_2, zuzic))
	cyrillic := unicodetest.People[8].Name + ".doc"
	cp1251 := pct(encodeIn(t, charmap.Windows1251, cyrillic))
	half := len(latin2) / 2 / 3 * 3 // a cut between two %XX
	for _, c := range []struct{ hdr, key, want string }{
		{`attachment; filename*=iso-8859-2''` + latin2, "filename", zuzic},
		{`attachment; filename*=ISO-8859-2'hr'` + latin2, "filename", zuzic},
		{`attachment; filename*0*=iso-8859-2''` + latin2[:half] + `; filename*1*=` + latin2[half:], "filename", zuzic},
		{`application/msword; name*=windows-1251''` + cp1251, "name", cyrillic},
		{`attachment; filename*=utf-8''` + pct(zuzic), "filename", zuzic},
		{`attachment; filename*=''plain.txt`, "filename", "plain.txt"},
		{`attachment; filename="quoted name.txt"`, "filename", "quoted name.txt"},
	} {
		_, params, err := parseMediaType(c.hdr)
		if err != nil {
			t.Errorf("%s: %v", c.hdr, err)
			continue
		}
		if got := params[c.key]; got != c.want {
			t.Errorf("%s: %s = %q, want %q", c.hdr, c.key, got, c.want)
		}
	}
}

// A charset nothing knows keeps its bytes, made valid UTF-8, rather than
// losing the name.
func TestParseMediaType_UnknownCharsetStaysValidUTF8(t *testing.T) {
	_, params, err := parseMediaType(`attachment; filename*=x-nothing''%AEu%BE.pdf`)
	if err != nil {
		t.Fatal(err)
	}
	if got := params["filename"]; !utf8.ValidString(got) || !strings.HasSuffix(got, ".pdf") {
		t.Fatalf("filename = %q", got)
	}
}

func TestExtractAttachments_RFC2231NameInISO88592(t *testing.T) {
	name := unicodetest.Zuzic.Name + ".pdf"
	raw := "From: a@example.com\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/plain\r\n\r\nhi\r\n" +
		"--b\r\nContent-Type: application/pdf\r\n" +
		"Content-Disposition: attachment; filename*=iso-8859-2''" + pct(encodeIn(t, charmap.ISO8859_2, name)) + "\r\n\r\nPDF\r\n--b--\r\n"
	atts, err := ExtractAttachments([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(atts) != 1 || atts[0].Filename != name {
		t.Fatalf("attachments = %+v, want one named %s", atts, name)
	}
}

// Text inside a quoted value is the sender's, not a parameter, and is left
// as Go reads it.
func TestParseMediaType_LeavesQuotedTextAlone(t *testing.T) {
	for _, hdr := range []string{
		`attachment; filename="a*=iso-8859-2'b.txt"`,
		`attachment; filename="x\"y*=latin1'z"; name*=iso-8859-2''%AE`,
	} {
		_, got, err := parseMediaType(hdr)
		_, want, goErr := mime.ParseMediaType(hdr)
		if err != nil || goErr != nil {
			t.Fatalf("%s: %v / %v", hdr, err, goErr)
		}
		if got["filename"] != want["filename"] {
			t.Errorf("%s: filename = %q, want Go's %q", hdr, got["filename"], want["filename"])
		}
	}
}

// Spacing Go allows around a parameter's name and equals sign does not hide
// its charset.
func TestParseMediaType_RFC2231WithSpacing(t *testing.T) {
	name := unicodetest.Zuzic.Name + ".pdf"
	hdr := "attachment ;  filename* = iso-8859-2''" + pct(encodeIn(t, charmap.ISO8859_2, name))
	if _, params, err := parseMediaType(hdr); err != nil || params["filename"] != name {
		t.Fatalf("%s: %q, %v", hdr, params["filename"], err)
	}
}
