package email

import (
	"mime"
	"regexp"
	"strings"
)

// rfc2231First matches the first segment of an RFC 2231 extended parameter --
// ;name*=charset'lang'value, or name*0*= when the value continues -- from the
// semicolon that starts it, never from inside a name, and captures the
// spacing Go allows around the name and the equals sign, the name, the
// continuation mark and the charset (spacing as unicode.IsSpace, which Go
// uses). Name and charset are held to RFC 2045 token characters -- printable
// ASCII but the tspecials, as Go reads them -- less the star that ends a name
// and the quote that ends a charset, so a value Go would refuse is not made
// acceptable by renaming it. A name may be empty: Go accepts one.
var rfc2231First = regexp.MustCompile(`;([\t\n\v\f\r\x{85}\pZ]*)([0-9A-Za-z!#$%&'+.^_\x60{|}~-]*)\*(0\*)?([\t\n\v\f\r\x{85}\pZ]*)=([\t\n\v\f\r\x{85}\pZ]*)([0-9A-Za-z!#$%&*+.^_\x60{|}~-]*)'`)

// parseMediaType is mime.ParseMediaType with an RFC 2231 value in any charset.
// Go decodes only UTF-8 and US-ASCII ones: a file name sent as
// filename*=iso-8859-2'hr'%AEu%BEi%E6.pdf -- which Croatian, Polish and Czech
// mailers write -- was dropped, and one continued over several segments lost
// its first segment and kept the rest as raw ISO-8859-2 bytes. The charset is
// named UTF-8 for Go, which then percent-decodes the bytes unchanged, and
// the value is converted from the real charset after. A charset nothing
// knows keeps its bytes, made valid UTF-8.
func parseMediaType(v string) (string, map[string]string, error) {
	charsets := map[string]string{}
	twice := false
	renamed := outsideQuotes(v, func(text string) string {
		return rfc2231First.ReplaceAllStringFunc(text, func(seg string) string {
			m := rfc2231First.FindStringSubmatch(seg)
			name, charset := strings.ToLower(m[2]), m[6]
			if _, seen := charsets[name]; seen {
				twice = true
			}
			charsets[name] = charset
			switch strings.ToLower(charset) {
			case "utf-8", "us-ascii": // what Go decodes; it drops an empty charset too
				return seg
			}
			return ";" + m[1] + m[2] + "*" + m[3] + m[4] + "=" + m[5] + "utf-8'"
		})
	})
	if twice {
		// Go accepts a parameter named twice only when both values are
		// equal; renaming their charsets could make them so.
		return mime.ParseMediaType(v)
	}
	mediaType, params, err := mime.ParseMediaType(renamed)
	for name, charset := range charsets {
		switch strings.ToLower(charset) {
		case "utf-8", "us-ascii":
			continue
		}
		if val, ok := params[name]; ok {
			params[name] = strings.ToValidUTF8(string(convertCharset([]byte(val), charset)), "_")
		}
	}
	return mediaType, params, err
}

// outsideQuotes is v with edit applied to each stretch outside a quoted
// string: a quoted file name such as "a*=b'c" is the sender's text, not a
// parameter.
func outsideQuotes(v string, edit func(string) string) string {
	var b strings.Builder
	start, quoted := 0, false
	for i := 0; i < len(v); i++ {
		switch {
		case quoted && v[i] == '\\':
			i++
		case v[i] == '"' && quoted:
			b.WriteString(v[start : i+1])
			start, quoted = i+1, false
		case v[i] == '"':
			b.WriteString(edit(v[start:i]))
			start, quoted = i, true
		}
	}
	if quoted {
		b.WriteString(v[start:])
	} else {
		b.WriteString(edit(v[start:]))
	}
	return b.String()
}
