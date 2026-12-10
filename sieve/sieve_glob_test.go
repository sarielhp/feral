package sieve

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
)

// A subject rule is a literal prefix locally (cfg_acc.MatchRules).
// Its Sieve export puts the subject in a :matches pattern, where
// "*" and "?" are wildcards: a subject carrying them (prefilled
// from a message by the rule form) must be escaped in the pattern,
// or the exported filter matches far more than the rule shown.
func TestGenerateSieveScriptEscapesSubjectGlob(t *testing.T) {
	script := generateSieveScript([]cfg_acc.Rule{
		{Subject: "Alert * now?", Label: "Projects"},
	})
	if strings.Contains(script, `"Alert * now?*"`) {
		t.Errorf("exported Sieve pattern %q leaves the subject's * and ? as wildcards:\n%s", "Alert * now?*", script)
	}
	if !strings.Contains(script, `Alert \* now\?*`) {
		t.Errorf("exported Sieve pattern does not escape the subject's * and ?:\n%s", script)
	}
	if !strings.Contains(script, "Alert") || !strings.Contains(script, `:matches "Subject"`) {
		t.Errorf("exported script lost the subject rule:\n%s", script)
	}
}
