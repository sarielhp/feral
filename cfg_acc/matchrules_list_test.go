package cfg_acc

import "testing"

// A list rule matches only the exact List-Id, however either side is written:
// bare, bracketed, with its phrase, in any case. A prefix or a substring of a
// list's identifier is a different list.
func TestMatchRulesByList(t *testing.T) {
	rules := []Rule{{List: "dev.lists.example.org", Label: "Dev"}}

	tests := []struct {
		name   string
		listID string
		want   bool
	}{
		{name: "exact bare id", listID: "dev.lists.example.org", want: true},
		{name: "upper case", listID: "DEV.LISTS.EXAMPLE.ORG", want: true},
		{name: "bracketed", listID: "<dev.lists.example.org>", want: true},
		{name: "phrase and brackets", listID: "Developers <dev.lists.example.org>", want: true},
		{name: "surrounding space", listID: "  dev.lists.example.org  ", want: true},
		{name: "a prefix of the id", listID: "dev.lists.example", want: false},
		{name: "the id is a prefix of it", listID: "dev.lists.example.org.evil.example", want: false},
		{name: "a different list", listID: "ops.lists.example.org", want: false},
		{name: "no list at all", listID: "", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MatchRules(rules, RuleInput{Sender: "anyone@example.com", ListID: tc.listID})
			if (got != nil) != tc.want {
				t.Errorf("MatchRules(ListID=%q) = %v, want match=%v", tc.listID, got, tc.want)
			}
			if tc.want && got.Label != "Dev" {
				t.Errorf("MatchRules(ListID=%q) = %q, want the Dev rule", tc.listID, got.Label)
			}
		})
	}

	// The rule's own value is normalized the same way, so a rule stored with
	// its phrase still matches the bare identifier.
	phrased := []Rule{{List: "Developers <DEV.LISTS.EXAMPLE.ORG>", Label: "Dev"}}
	if got := MatchRules(phrased, RuleInput{ListID: "dev.lists.example.org"}); got == nil {
		t.Error("a phrased rule List did not match the bare List-Id")
	}
}

// Subject keeps precedence over list, and list over sender -- within a rule
// carrying more than one criterion, and across rules in order.
func TestMatchRulesListPrecedence(t *testing.T) {
	msg := RuleInput{
		Sender: "alice@example.com", Subject: "Report Q3",
		ListID: "dev.lists.example.org",
	}
	subjectFirst := []Rule{
		{Subject: "Report", Label: "BySubject"},
		{List: "dev.lists.example.org", Label: "ByList"},
		{Sender: "alice@example.com", Label: "BySender"},
	}
	if got := MatchRules(subjectFirst, msg); got == nil || got.Label != "BySubject" {
		t.Errorf("got %v, want the subject rule to win over list and sender", got)
	}
	listFirst := []Rule{
		{List: "dev.lists.example.org", Label: "ByList"},
		{Sender: "alice@example.com", Label: "BySender"},
	}
	if got := MatchRules(listFirst, msg); got == nil || got.Label != "ByList" {
		t.Errorf("got %v, want the list rule", got)
	}
	// A legacy rule with several criteria is judged on its subject alone,
	// then its list, then its sender.
	legacy := []Rule{{Subject: "Report", List: "dev.lists.example.org", Sender: "alice@example.com", Label: "Legacy"}}
	if got := MatchRules(legacy, RuleInput{Sender: "alice@example.com", ListID: "dev.lists.example.org"}); got != nil {
		t.Errorf("subject-carrying rule matched on its list/sender: %v", got)
	}
	legacyList := []Rule{{List: "dev.lists.example.org", Sender: "alice@example.com", Label: "LegacyList"}}
	if got := MatchRules(legacyList, RuleInput{Sender: "alice@example.com", ListID: "ops.lists.example.org"}); got != nil {
		t.Errorf("list-carrying rule matched on its sender: %v", got)
	}
}
