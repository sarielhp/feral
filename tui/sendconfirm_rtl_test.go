package tui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
)

// sendConfirmSubjectLine truncates with truncateTo(BidiDisplay(subject), n):
// reorder first, cut after. For a long right-to-left subject that keeps the
// visual end -- the subject's logical end -- and drops its start, the exact
// failure renderSubject's RTL path exists to avoid. Cut in reading order,
// then reorder.
func TestSendConfirmRtlCut(t *testing.T) {
	subject := "אבגדה וזחטי כלמנס עפצקר שתאבג דהוזח טיכלמ נסעפצ קרשתא בגדהו"
	got := sendConfirmSubjectLine(&composeState{Subject: subject})
	if first := email.BidiDisplay("אבגדה"); !strings.Contains(got, first) {
		t.Errorf("confirm line lost the subject's first word (visual %q): %q", first, got)
	}
	if last := email.BidiDisplay("בגדהו"); strings.Contains(got, last) {
		t.Errorf("confirm line kept the subject's last word (visual %q) over its first: %q", last, got)
	}
}
