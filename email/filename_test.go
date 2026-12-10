package email

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/unicodetest"
)

func TestMessageFileStem(t *testing.T) {
	date := time.Date(2026, 11, 25, 14, 30, 0, 0, time.UTC)
	short := string(ComputeShortID("msg-1"))
	local := date.Local().Format("2006-01-02_1504")
	for _, c := range []struct {
		id   ID
		date time.Time
		want string
	}{
		{"msg-1", date, local + "_" + short},
		{"msg-1", time.Time{}, short},
		{"", date, local},
		{"", time.Time{}, "message"},
	} {
		if got := MessageFileStem(c.id, c.date); got != c.want {
			t.Errorf("MessageFileStem(%q, %v) = %q, want %q", c.id, c.date, got, c.want)
		}
	}
}

// The subject never reaches a file name: the same message under any subject
// -- one a sender chose to look like a file or a path, one in any script,
// none -- gets the same name, made of characters any file system keeps.
func TestMessageFileStem_IgnoresTheSubject(t *testing.T) {
	subjects := []string{"", "invoice.pdf", "../../etc/passwd", "Re: Fwd: [list] Hello", "a/b\\c:d*e?"}
	for _, p := range unicodetest.People {
		subjects = append(subjects, p.Name)
	}
	var names []string
	for _, subj := range subjects {
		raw := "Subject: " + subj + "\r\nDate: Wed, 25 Nov 2026 14:30:00 +0000\r\n\r\nbody\r\n"
		em := ParseReader(bytes.NewReader([]byte(raw)), "msg-1", "")
		if em == nil {
			t.Fatalf("%q did not parse", subj)
		}
		names = append(names, MessageFileStem(em.ID, em.EmailDate))
	}
	for i, name := range names {
		if name != names[0] {
			t.Errorf("subject %q named the file %q, not %q", subjects[i], name, names[0])
		}
	}
	if strings.Trim(names[0], "0123456789ABCDEF-_") != "" {
		t.Errorf("name %q holds more than digits, hex, - and _", names[0])
	}
}
