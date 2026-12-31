package gmail

import (
	"strings"
	"testing"
)

func TestOAuthInstructionsSayCtrlCToCancel(t *testing.T) {
	rep := &bufferReporter{}
	printOAuthInstructions(rep, "https://example.test/auth", 1234)
	if !strings.Contains(rep.text.String(), "(Ctrl+C to cancel)") {
		t.Errorf("sign-in prompt does not say how to cancel:\n%s", rep.text.String())
	}
}
