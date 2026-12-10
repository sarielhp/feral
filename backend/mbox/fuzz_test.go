package mbox

import (
	"bytes"
	"testing"
)

// FuzzScanMbox holds scanMbox to its promise: every byte of the stream is in
// exactly one span, in order, which is what lets a rewrite copy the spans it
// keeps byte for byte.
func FuzzScanMbox(f *testing.F) {
	f.Add([]byte("From a@example.com Tue Nov 24 09:00:00 2026\nSubject: x\n\nbody\n>From quoted\n\nFrom b Tue\n\nlast"))
	f.Add([]byte("preamble\nFrom \nFrom \n"))
	f.Add([]byte(""))
	f.Fuzz(func(t *testing.T, data []byte) {
		var next int64
		err := scanMbox(bytes.NewReader(data), func(s mboxSpan) error {
			if s.start != next || s.end <= s.start {
				t.Fatalf("span [%d,%d) after %d", s.start, s.end, next)
			}
			next = s.end
			return nil
		})
		if err != nil {
			t.Fatalf("scanMbox: %v", err)
		}
		if next != int64(len(data)) {
			t.Fatalf("spans cover %d of %d bytes", next, len(data))
		}
	})
}
