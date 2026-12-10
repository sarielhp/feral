package ui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
)

// subjectCell exists because the terminal does not apply the
// bidirectional algorithm: feral computes the visual order itself and
// must hand the terminal plain visual-order text. Explicit embedding,
// override and isolate controls (U+202A-U+202E, U+2066-U+2069) from a
// sender's subject must not be forwarded: on a terminal that does
// apply the algorithm they reorder the already-reordered text again
// (and can spoof what a subject reads), and they are never needed
// once BidiDisplay has run.
func TestSubjectBidiOverride(t *testing.T) {
	const explicitBidiControls = "\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069"

	for _, subj := range []string{
		"hello\u202eworld\u202c",
		"שלום\u202eevil\u202cעולם",
		"\u2066שלום\u2069 hi",
	} {
		got := subjectCell(subj, 40)
		if strings.ContainsAny(got, explicitBidiControls) {
			t.Errorf("subjectCell(%q, 40) = %q forwards explicit bidi controls to the terminal", subj, got)
		}
	}

	// Reachable from a stranger's mail: the parser keeps these format
	// controls in a decoded subject, raw UTF-8 here.
	em := email.ParseReader(strings.NewReader(
		"From: Ann <ann@example.com>\r\nSubject: hi\u202Eevil\u202Cthere\r\n\r\nbody\r\n"), "probe", "")
	if em == nil {
		t.Fatal("probe message did not parse")
	}
	if got := subjectCell(em.Subject, 40); strings.ContainsAny(got, explicitBidiControls) {
		t.Errorf("subjectCell of a parsed subject forwards explicit bidi controls: %q (from subject %q)", got, em.Subject)
	}
	if got := subjectCell(em.Subject, 40); !strings.Contains(got, "evil") {
		t.Errorf("subjectCell dropped the visible subject text: %q", got)
	}
}
