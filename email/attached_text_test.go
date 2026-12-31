package email

import (
	"bytes"
	"net/mail"
	"strings"
	"testing"
)

// A text file attached to a message is a file, not the message: it was read
// as part of the body, and where the body was HTML alone it was all that
// showed.
func TestAttachedTextIsNotTheBody(t *testing.T) {
	const file = "--b\r\nContent-Type: text/plain; name=\"log.txt\"\r\nContent-Disposition: attachment; filename=\"log.txt\"\r\n\r\nLOGFILE\r\n--b--\r\n"
	for name, tc := range map[string]struct{ parts, want string }{
		"plain body": {"--b\r\nContent-Type: text/plain\r\n\r\nHello\r\n" + file, "Hello"},
		"HTML body":  {"--b\r\nContent-Type: text/html\r\n\r\n<p>Hello</p>\r\n" + file, "Hello"},
		"inline text": {"--b\r\nContent-Type: text/plain\r\n\r\nHello\r\n--b\r\nContent-Type: text/plain; name=\"sig.txt\"\r\n" +
			"Content-Disposition: inline\r\n\r\nLOGFILE\r\n--b--\r\n", "Hello\nLOGFILE"},
		"no name to list it by": {"--b\r\nContent-Type: text/plain\r\nContent-Disposition: attachment\r\n\r\nHello\r\n--b--\r\n", "Hello"},
	} {
		raw := "Subject: x\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" + tc.parts
		msg, err := mail.ReadMessage(bytes.NewReader([]byte(raw)))
		if err != nil {
			t.Fatal(err)
		}
		body, err := ExtractPlainBodyText(msg)
		if err != nil || strings.TrimSpace(body) != tc.want {
			t.Errorf("%s: body = %q, %v; want %q", name, body, err, tc.want)
		}
	}
}

// Header words in the charsets mailers name. The IANA registry has no decoder
// for several of these names, and their bytes were shown as they came.
func TestHeaderWordsInTheCharsetsMailersName(t *testing.T) {
	for word, want := range map[string]string{
		"=?gb2312?B?xOO6ww==?=":         "你好",
		"=?GBK?B?xOO6ww==?=":            "你好",
		"=?ks_c_5601-1987?B?vsiz5w==?=": "안녕",
		"=?euc-kr?B?vsiz5w==?=":         "안녕",
		"=?x-sjis?B?k/qWew==?=":         "日本",
		"=?big5?B?p0Gmbg==?=":           "你好",
		"=?koi8-r?B?8NLJ18XU?=":         "Привет",
		"=?cp1252?Q?caf=E9?=":           "café",
		"=?iso-8859-1?Q?=93caf=E9=94?=": "“café”",
		"=?ANSI_X3.4-1968?Q?a_b?=":      "a b",
		"=?iso-8859-8-i?B?+ezl7Q==?=":   "שלום",
		"=?unknown-8bit?Q?a=E9b?=":      "a\uFFFDb",
	} {
		if got := DecodeHeader(nil, word); got != want {
			t.Errorf("DecodeHeader(%s) = %q, want %q", word, got, want)
		}
		if want == "“café”" || strings.Contains(want, "\uFFFD") {
			continue
		}
		if addr, err := ParseAddress(word + " <x@example.com>"); err != nil || addr.Name != want {
			t.Errorf("ParseAddress(%s) = %v, %v; want the name %q", word, addr, err, want)
		}
	}
}
