package tui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/tui/render"
)

// renderSender puts BidiDisplay on the ordinary sender column, but a collapsed
// thread's ThreadSenderSummary replaces it afterwards, unreordered. On a
// terminal (which applies no bidi algorithm) a Hebrew summary therefore
// shows in logical order while every other sender shows in visual order.
func TestThreadSummaryBidiDisplay(t *testing.T) {
	summary := "אבגדה וזחטי כלמנס"
	e := email.Email{ID: "m1", Subject: "plan", FromRaw: "Bob <b@example.com>",
		ThreadHasReplies: true, ThreadCollapsed: true, ThreadSenderSummary: summary}
	row := render.EmailRowStyled(e, 120, 40, 1, render.RowStyle{}).Plain()
	if visual := email.BidiDisplay("אבגדה"); !strings.Contains(row, visual) {
		t.Errorf("collapsed-thread sender summary is not in display order (want %q):\n%q", visual, row)
	}
	if strings.Contains(row, "אבגדה") {
		t.Errorf("collapsed-thread sender summary is in logical order:\n%q", row)
	}
}
