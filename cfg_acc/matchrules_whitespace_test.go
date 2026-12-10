package cfg_acc

import "testing"

// A rule with neither criterion can never match, or it would swallow
// everything (TestMatchRulesEmptyInputs). A whitespace-only subject
// is such a rule after the trimming MatchRules itself does: it must
// match nothing, not every subject (a saved whitespace rule matches
// all mail), and a whitespace-only sender must not match senderless
// mail.
func TestMatchRulesWhitespaceOnlyCriteriaMatchNothing(t *testing.T) {
	rules := []Rule{{Subject: "   ", Label: "All"}}
	if got := MatchRules(rules, RuleInput{Sender: "a@b.example", Subject: "Newsletter"}); got != nil {
		t.Errorf("whitespace-subject rule matched %q for an unrelated subject, want no match: it swallows everything", got.Label)
	}
	rules = []Rule{{Sender: "   ", Label: "All"}}
	if got := MatchRules(rules, RuleInput{Subject: "Newsletter"}); got != nil {
		t.Errorf("whitespace-sender rule matched senderless mail (%q), want no match", got.Label)
	}
	rules = []Rule{{List: "   ", Label: "All"}}
	if got := MatchRules(rules, RuleInput{ListID: "dev.lists.example.org"}); got != nil {
		t.Errorf("whitespace-list rule matched mail from a list (%q), want no match", got.Label)
	}
}
