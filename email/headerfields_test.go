package email

import (
	"mime"
	"reflect"
	"strings"
	"testing"
)

// TestHeaderFields_OrderRepeatsAndFolding: the headers come back in the
// message's order with repeats kept, continuation lines unfolded, CRLF and LF
// alike, and nothing from the body.
func TestHeaderFields_OrderRepeatsAndFolding(t *testing.T) {
	raw := "Received: from a\r\n\tby b\r\nReceived: from c\r\nTo: Ann <ann@example.com>,\r\n Bob <bob@example.com>\n" +
		"not a header line\nSubject: hi\r\n\r\nBody: not a header\r\n"
	got := HeaderFields([]byte(raw))
	want := []HeaderField{
		{"Received", "from a by b"},
		{"Received", "from c"},
		{"To", "Ann <ann@example.com>, Bob <bob@example.com>"},
		{"Subject", "hi"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("HeaderFields = %q\nwant %q", got, want)
	}
}

// TestHeaderText_EncodedNewlineStaysOneLine: a sender can encode a line
// break into a header; a view that splits on lines would draw what follows
// it as a header of its own.
func TestHeaderText_EncodedNewlineStaysOneLine(t *testing.T) {
	raw := mime.QEncoding.Encode("utf-8", "x\nFrom: boss@example.com\r\x1b[31m")
	got := HeaderText(new(mime.WordDecoder), raw)
	if strings.ContainsAny(got, "\r\n\x1b") {
		t.Errorf("HeaderText(%q) = %q: a line break or escape survived", raw, got)
	}
	if !strings.Contains(got, "From: boss@example.com") {
		t.Errorf("HeaderText(%q) = %q: the text itself was lost", raw, got)
	}
}
