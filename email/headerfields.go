package email

import (
	"bytes"
	"mime"
	"strings"
)

// HeaderField is one header of a message as it was written: its name and its
// raw value, unfolded but not decoded.
type HeaderField struct {
	Name, Raw string
}

// HeaderFields are the headers of raw, in the order the message has them,
// repeats kept: net/mail's Header is a map and loses both. It reads up to
// the first blank line, with CRLF or LF line ends, and unfolds continuation
// lines. A line that is neither a header nor a continuation is skipped.
func HeaderFields(raw []byte) []HeaderField {
	var fields []HeaderField
	for line := range bytes.Lines(raw) {
		text := strings.TrimRight(string(line), "\r\n")
		if text == "" {
			break
		}
		if text[0] == ' ' || text[0] == '\t' {
			if n := len(fields); n > 0 {
				fields[n-1].Raw += " " + strings.TrimSpace(text)
			}
			continue
		}
		name, value, ok := strings.Cut(text, ":")
		if !ok || !isFieldName(name) {
			continue
		}
		fields = append(fields, HeaderField{Name: name, Raw: strings.TrimSpace(value)})
	}
	return fields
}

// isFieldName reports whether name is an RFC 5322 field name: printable
// ASCII other than the colon, nothing else. A line whose name holds a
// control (fuzzing found "\r") is not a header.
func isFieldName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		if name[i] < 33 || name[i] > 126 {
			return false
		}
	}
	return true
}

// HeaderText is a header value ready to show on one line: RFC 2047 decoded,
// terminal escapes stripped, and every line break or other control
// character a space. A sender can encode a newline into a word, and a header
// view that splits on lines would draw what follows as a header of its own.
func HeaderText(dec *mime.WordDecoder, raw string) string {
	return OneLine(DecDecode(dec, raw))
}

// OneLine is s with every control character a space, so it stays one line:
// SanitizeLine, which also strips escape sequences and explicit bidi
// controls whole instead of leaving their printable bytes behind.
func OneLine(s string) string {
	return SanitizeLine(s)
}
