package email

import (
	"bytes"
	"mime"
	"strings"
	"testing"
	"unicode/utf8"
)

// The fuzz targets read a message as a stranger wrote it. Run one with
//
//	go test ./email/ -run '^$' -fuzz FuzzParseReader -fuzztime 60s
//
// A crasher found is fixed in the code and its input kept under
// testdata/fuzz, where every ordinary `go test` replays it. The targets
// never see text/html, which goes to w3m.

// fuzzSeedMessages are synthetic messages on reserved domains.
var fuzzSeedMessages = []string{
	"From: Ann <ann@example.com>\r\nTo: Bob <bob@example.org>\r\nSubject: hi\r\n\r\nbody\r\n",
	"From: =?utf-8?b?16nXnNeV150=?= <a@example.com>\r\nSubject: =?iso-8859-1?q?caf=E9?=\r\nCc: x@example.com,\r\n y@example.com\r\n\r\nb\r\n",
	"Subject: \x1b]0;t\x07\xc2\x9b2J\r\nFrom: \"\x1b[31m\" <m@example.net>\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/plain; charset=iso-8859-1\r\n\r\n\x9b2J\r\n--b\r\nContent-Disposition: attachment; filename=\"a\x1b[2J.pdf\"\r\n\r\nAA\r\n--b--\r\n",
	"Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n=1B]52;c;eA=3D=3D=07 soft=\r\nbreak\r\n",
}

// controlIn is the first control in s a terminal could act on -- C0 other
// than tab, newline and carriage return, DEL, or C1 -- or "" when there is
// none.
func controlIn(s string, allowBreaks bool) string {
	for _, r := range s {
		if allowBreaks && (r == '\t' || r == '\n' || r == '\r') {
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return string(r)
		}
	}
	return ""
}

func isHTML(data []byte) bool {
	return bytes.Contains(bytes.ToLower(data), []byte("html"))
}

func FuzzStripEscapeSequences(f *testing.F) {
	for _, s := range []string{"plain", "a\x1b[31mb", "\x1b]8;;https://e.example\x1b\\x\x1b]8;;\x1b\\", "\xc2\x9b2J", "\x1bP+q\x1b\\", "\x1b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := StripEscapeSequences(s)
		if c := controlIn(out, true); c != "" {
			t.Fatalf("StripEscapeSequences(%q) = %q keeps control %q", s, out, c)
		}
		if again := StripEscapeSequences(out); again != out {
			t.Fatalf("not idempotent: %q -> %q -> %q", s, out, again)
		}
	})
}

func FuzzParseReader(f *testing.F) {
	for _, s := range fuzzSeedMessages {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if isHTML(data) {
			return
		}
		em := ParseReader(bytes.NewReader(data), "fuzz", "")
		if em == nil {
			return
		}
		for field, v := range map[string]string{"Subject": em.Subject, "FromEmail": em.FromEmail, "FromRaw": em.FromRaw,
			"ToEmail": em.ToEmail, "ToRaw": em.ToRaw, "CcEmail": em.CcEmail, "CcRaw": em.CcRaw, "ListID": em.ListID} {
			if c := controlIn(v, true); c != "" {
				t.Fatalf("%s %q keeps control %q", field, v, c)
			}
		}
	})
}

func FuzzHeaderText(f *testing.F) {
	for _, s := range fuzzSeedMessages {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		dec := new(mime.WordDecoder)
		for _, field := range HeaderFields(data) {
			if field.Name == "" || strings.ContainsAny(field.Name, ": \t\r\n") {
				t.Fatalf("header name %q", field.Name)
			}
			text := HeaderText(dec, field.Raw)
			if c := controlIn(text, false); c != "" {
				t.Fatalf("HeaderText(%q) = %q keeps control %q", field.Raw, text, c)
			}
			for _, list := range []string{FormatAddressListVerbose(dec, field.Raw), FormatAddressListNames(dec, field.Raw)} {
				if c := controlIn(list, true); c != "" {
					t.Fatalf("address list of %q = %q keeps control %q", field.Raw, list, c)
				}
			}
		}
	})
}

func FuzzExtractBodyAndAttachments(f *testing.F) {
	for _, s := range fuzzSeedMessages {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if isHTML(data) {
			return
		}
		if body, _, err := ExtractAlternativeBodyParts(data); err == nil {
			if c := controlIn(body, true); c != "" {
				t.Fatalf("body %q keeps control %q", body, c)
			}
		}
		atts, _ := ExtractAttachments(data)
		for _, a := range atts {
			if c := controlIn(a.Filename, false); c != "" {
				t.Fatalf("attachment name %q keeps control %q", a.Filename, c)
			}
			if !utf8.ValidString(a.Filename) {
				t.Fatalf("attachment name %q is not UTF-8", a.Filename)
			}
		}
	})
}

// parseMediaType differs from mime.ParseMediaType only where it decodes an
// RFC 2231 value Go would not: the media type and whether it parsed are Go's,
// and every value it changed is valid UTF-8.
func FuzzParseMediaType(f *testing.F) {
	for _, s := range []string{
		`attachment; filename*=iso-8859-2''%AEu%BEi%E6.pdf`,
		`attachment; filename*0*=iso-8859-2''%AEu; filename*1*=%BEi%E6.pdf`,
		`application/pdf; name*=''x.pdf; name="y.pdf"`,
		`attachment; filename="a*=b'c"`,
		`text/plain; charset=utf-8`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		mt, params, err := parseMediaType(v)
		goMT, goParams, goErr := mime.ParseMediaType(v)
		if (err == nil) != (goErr == nil) || mt != goMT {
			t.Fatalf("parseMediaType(%q) = %q, %v; Go: %q, %v", v, mt, err, goMT, goErr)
		}
		for k, val := range params {
			if goVal, ok := goParams[k]; ok && goVal == val {
				continue
			}
			if !utf8.ValidString(val) {
				t.Fatalf("parseMediaType(%q): %s = %q is not UTF-8", v, k, val)
			}
		}
	})
}

// FuzzGuessSubject holds a guessed subject to what a header needs whatever
// the draft holds -- a reply's draft quotes a stranger's text: valid UTF-8,
// no control character (so no line break), and bounded.
func FuzzGuessSubject(f *testing.F) {
	f.Add("Hi Dana,\n\nThe homework is up.\n-- \nS\n", "hw2.pdf")
	f.Add("https://www.google.com/url?q=https://example.zoom.us/j/1\n", "")
	f.Add("Thanks... I hope you are well!! ...\n> quoted\n", "a\x00b.pdf")
	f.Fuzz(func(t *testing.T, body, file string) {
		var files []string
		if file != "" {
			files = []string{file, file}
		}
		got := GuessSubject(body, files)
		if !utf8.ValidString(got) && utf8.ValidString(body) && utf8.ValidString(file) {
			t.Fatalf("invalid UTF-8 subject %q", got)
		}
		for _, r := range got {
			if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
				t.Fatalf("control character %U in subject %q", r, got)
			}
		}
		if n := utf8.RuneCountInString(got); n > guessFileSubjectMax+20 {
			t.Fatalf("subject of %d runes: %q", n, got)
		}
	})
}
