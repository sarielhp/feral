package cfg_g

import (
	"fmt"
	"strings"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
)

// RuleCriterion is which field of a rule a new rule matches on: the sender
// (the default), the subject prefix, or the mailing list's List-Id. It
// replaces the bySubject bool UpsertRule used to take, which could not name
// a third criterion.
type RuleCriterion int

const (
	// RuleCriterionSender matches on the rule's Sender.
	RuleCriterionSender RuleCriterion = iota
	// RuleCriterionSubject matches on the rule's Subject prefix.
	RuleCriterionSubject
	// RuleCriterionList matches on the rule's List, a List-Id.
	RuleCriterionList
)

// RuleDesc describes a rule the way a status line does: its subject, its
// list, or its sender, in that order.
func RuleDesc(r cfg_acc.Rule) string {
	if r.Subject != "" {
		return "subject " + r.Subject
	}
	if r.List != "" {
		return "list " + r.List
	}
	return r.Sender
}

// prepareRule validates newRule for criterion and returns it as it will be
// stored: a list rule's List normalized, the others as given.
func prepareRule(newRule cfg_acc.Rule, criterion RuleCriterion) (cfg_acc.Rule, error) {
	switch criterion {
	case RuleCriterionSubject:
		if strings.TrimSpace(newRule.Subject) == "" {
			return cfg_acc.Rule{}, fmt.Errorf("refusing a rule with an empty subject: name the subject the rule matches")
		}
	case RuleCriterionList:
		id := email.ParseListID(newRule.List)
		if id == "" {
			return cfg_acc.Rule{}, fmt.Errorf("refusing a rule with an empty list: name the List-Id the rule matches")
		}
		newRule.List = id
	default:
		if strings.TrimSpace(newRule.Sender) == "" {
			return cfg_acc.Rule{}, fmt.Errorf("refusing a rule with an empty sender: name the sender the rule matches")
		}
	}
	if newRule.Sender != "" && !email.IsValidEmailOrDomain(newRule.Sender) {
		return cfg_acc.Rule{}, fmt.Errorf("%q is not a valid email address or domain pattern (must contain '@' and valid domain)", newRule.Sender)
	}
	return newRule, nil
}

// sameCriterion reports whether existing already matches on what newRule
// matches on, by criterion alone: a sender rule is never the same rule as a
// subject or list rule that happens to share its empty fields.
func sameCriterion(existing, newRule cfg_acc.Rule, criterion RuleCriterion) bool {
	switch criterion {
	case RuleCriterionSubject:
		return strings.EqualFold(existing.Subject, newRule.Subject)
	case RuleCriterionList:
		return existing.List != "" && cfg_acc.NormalizeListID(existing.List) == cfg_acc.NormalizeListID(newRule.List)
	default:
		return strings.EqualFold(existing.Sender, newRule.Sender)
	}
}

// UpsertRule adds newRule to resolved's account, or retargets the rule that
// already matches on the same criterion (its sender, its subject prefix, or
// its list, per criterion) to newRule's label, marking it unexported either
// way. It is the one path the CLI's `rule add` and the TUI's
// rule-from-message form share, so both end in SaveConfigFile -- the single
// writer -- and neither writes a shared file by hand. It reports whether an
// existing rule was retargeted, the rule as stored, and the label it
// replaced ("" when the rule is new), for the caller's status line.
func UpsertRule(resolved Resolved, newRule cfg_acc.Rule, criterion RuleCriterion) (updated bool, rule cfg_acc.Rule, replaced string, err error) {
	newRule, err = prepareRule(newRule, criterion)
	if err != nil {
		return false, cfg_acc.Rule{}, "", err
	}
	for i, existing := range resolved.Account.Rules {
		if !sameCriterion(existing, newRule, criterion) {
			continue
		}
		resolved.Account.Rules[i].Label = newRule.Label
		resolved.Account.Rules[i].Exported = false
		if criterion == RuleCriterionList {
			resolved.Account.Rules[i].List = newRule.List
		}
		if err := SaveConfigFile(resolved.Path, resolved.File); err != nil {
			return false, cfg_acc.Rule{}, "", err
		}
		return true, resolved.Account.Rules[i], existing.Label, nil
	}
	resolved.Account.Rules = append(resolved.Account.Rules, newRule)
	if err := SaveConfigFile(resolved.Path, resolved.File); err != nil {
		return false, cfg_acc.Rule{}, "", err
	}
	return false, newRule, "", nil
}
