package tui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/tui/render"
)

// A right-to-left sender name too long for the sender column is cut in
// reading order first, then reordered for display -- as renderSubject does
// for a subject (TestRenderSubject_RightToLeftKeepsItsFirstWords in
// tui/render). Cutting after BidiDisplay keeps the visual end of the name,
// which is its logical end, and drops the words it starts with.
func TestSenderRtlCutBeforeReorder(t *testing.T) {
	logical := "אבגדה וזחטי כלמנס עפצקר שתאבג"
	e := email.Email{ID: "m1", Subject: "plan", FromRaw: logical + " <a@example.com>"}
	row := render.EmailRowStyled(e, 120, 40, 1, render.RowStyle{}).Plain()
	if first := email.BidiDisplay("אבגדה"); !strings.Contains(row, first) {
		t.Errorf("sender column lost the name's first word (visual %q):\n%q", first, row)
	}
	if last := email.BidiDisplay("שתאבג"); strings.Contains(row, last) {
		t.Errorf("sender column kept the name's last word (visual %q) over its first:\n%q", last, row)
	}
}
