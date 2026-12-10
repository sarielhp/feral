package ui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
)

// The verbose detail lines are one entry per line, each indented. A
// sender name/address decoded from an RFC 2047 word can still hold
// \r or \n (the email parser strips escapes and other C0 controls but
// keeps tab/newline/CR); printed raw it breaks out of its detail line
// and can forge a following line, e.g. a second "Sender Name:".
func TestVerboseControls(t *testing.T) {
	raws := []string{
		"From: =?UTF-8?Q?Evil=0ASender_Name:_FAKE?= <ann@example.com>\r\nSubject: hi\r\n\r\nbody\r\n",
		"From: =?UTF-8?Q?a=0Db?= <ann@example.com>\r\nSubject: hi\r\n\r\nbody\r\n",
	}
	for _, raw := range raws {
		em := email.ParseReader(strings.NewReader(raw), "probe", "")
		if em == nil {
			t.Fatalf("probe message %q did not parse", raw)
		}
		var buf bytes.Buffer
		renderVerboseEmailDetails(&buf, *em, nil, true)
		out := buf.String()
		if strings.ContainsRune(out, '\r') {
			t.Errorf("verbose details for %q carry \\r to the terminal: %q", raw, out)
		}
		for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
			if !strings.HasPrefix(line, "  ") {
				t.Errorf("verbose detail line breaks out of its entry for %q: line %q in %q", raw, line, out)
			}
		}
		if !strings.Contains(out, "ann@example.com") {
			t.Errorf("verbose details lost the sender address for %q: %q", raw, out)
		}
	}
}
