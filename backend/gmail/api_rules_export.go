package gmail

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/report"

	gmailapi "google.golang.org/api/gmail/v1"
)

// spamRuleNote is said once per export when any rule targets Spam: the
// filters API refuses addLabelIds SPAM (checked live), so those rules stay
// local and feral's own scan applies them.
const spamRuleNote = "Note: Gmail filters cannot send mail to Spam; feral's own scan applies %d rule(s) that file into Spam.\n"

func matchCasedLabel(parts []string, gmailLabels map[string]string) ([]string, bool) {
	rewritten := false
	result := make([]string, len(parts))
	copy(result, parts)
	for j := 1; j <= len(result); j++ {
		prefix := strings.Join(result[:j], "/")
		exactName, ok := gmailLabels[strings.ToLower(prefix)]
		if !ok {
			continue
		}
		exactParts := strings.Split(exactName, "/")
		for idx, val := range exactParts {
			if idx < len(result) && result[idx] != val {
				result[idx] = val
				rewritten = true
			}
		}
	}
	return result, rewritten
}

func syncRuleLabelCasing(rep report.Reporter, config *Config, gmailLabels map[string]string) {
	configRulesUpdated := false
	for i, rule := range config.Rules {
		parts := strings.Split(rule.Label, "/")
		newParts, rewritten := matchCasedLabel(parts, gmailLabels)
		if !rewritten {
			continue
		}
		newLabel := strings.Join(newParts, "/")
		if newLabel != rule.Label {
			desc := rule.Sender
			if rule.Subject != "" {
				desc = "subject " + rule.Subject
			} else if rule.List != "" {
				desc = "list " + rule.List
			}
			rep.Infof("Casing mismatch detected for rule '%s': Rewriting local config label %q to %q to match existing Gmail folders.\n", desc, rule.Label, newLabel)
			config.Rules[i].Label = newLabel
			configRulesUpdated = true
		}
	}

	if configRulesUpdated {
		rep.Infof("Saving updated rule labels with corrected casing to config.json...\n")
		if err := updateLocalRulesInConfig(config, config.Rules); err != nil {
			rep.Warnf("Warning: Failed to save corrected rules to config.json: %v\n", err)
		} else {
			rep.Successf("Successfully saved updated rules to config.json\n")
		}
	}
}

func findExistingRuleFilter(filters []*gmailapi.Filter, r rule) *gmailapi.Filter {
	if strings.TrimSpace(r.List) != "" {
		return nil // a list rule is feral's to apply, never a server filter
	}
	cleanSubject := strings.ToLower(strings.TrimSpace(r.Subject))
	cleanSender := strings.ToLower(strings.TrimSpace(r.Sender))
	if cleanSubject == "" && cleanSender == "" {
		return nil
	}

	for _, f := range filters {
		if f == nil || f.Criteria == nil {
			continue
		}
		criteria := *f.Criteria
		criteria.From = strings.ToLower(strings.TrimSpace(criteria.From))
		criteria.Subject = strings.ToLower(strings.TrimSpace(criteria.Subject))
		if reflect.DeepEqual(criteria, gmailapi.FilterCriteria{From: cleanSender, Subject: cleanSubject}) {
			return f
		}
	}
	return nil
}

func buildRuleFilter(rule rule, labelID string) *gmailapi.Filter {
	criteria := &gmailapi.FilterCriteria{}
	if rule.Subject != "" {
		criteria.Subject = rule.Subject
	}
	if rule.Sender != "" {
		criteria.From = rule.Sender
	}
	return &gmailapi.Filter{
		Criteria: criteria,
		Action: &gmailapi.FilterAction{
			AddLabelIds:    []string{labelID},
			RemoveLabelIds: []string{"INBOX"},
		},
	}
}

func filterHasLabel(action *gmailapi.FilterAction, labelID string) bool {
	return reflect.DeepEqual(action, buildRuleFilter(rule{}, labelID).Action)
}

func forceOverwriteRemoteFilter(rep report.Reporter, srv *gmailapi.Service, config *Config, rule *rule, ruleDesc string, existingID string, labelID string) (bool, error) {
	rep.Infof("Conflict found for '%s'. Force overwriting existing remote filter...\n", ruleDesc)
	filter := buildRuleFilter(*rule, labelID)
	replacement, errCreate := srv.Users.Settings.Filters.Create("me", filter).Do()
	if errCreate != nil {
		if IsInsufficientScopeError(errCreate) {
			return false, HandleScopeError(rep, config, errCreate)
		}
		rep.Warnf("Warning: Failed to recreate filter for '%s' on Gmail: %v\n", ruleDesc, errCreate)
		rule.Exported = false
		return false, nil
	}
	if replacement.Id == "" || replacement.Id == existingID {
		return false, fmt.Errorf("cannot confirm replacement filter for %q", ruleDesc)
	}
	if errDel := srv.Users.Settings.Filters.Delete("me", existingID).Do(); errDel != nil {
		return false, fmt.Errorf("replacement filter created but failed to retire Gmail filter %s: %w", existingID, errDel)
	}
	rep.Successf("Successfully overwrote Gmail server filter for '%s' -> label %q (archives automatically)\n", ruleDesc, rule.Label)
	rule.Exported = true
	return true, nil
}

// skipSpamRule handles a rule whose target is Gmail's Spam system label: no
// server filter is exported (the filters API refuses addLabelIds SPAM), and
// the rule stays unexported so feral's own scan applies it. The caller says
// so once per export (spamRuleNote).
// spamRuleCount is 1 for a rule that files into Spam, else 0.
func spamRuleCount(r *rule) int {
	if id, ok := systemLabelID(r.Label); ok && id == "SPAM" {
		return 1
	}
	return 0
}

func skipSpamRule(r *rule) bool {
	if id, ok := systemLabelID(r.Label); !ok || id != "SPAM" {
		return false
	}
	r.Exported = false
	return true
}

// resolveRuleLabelID returns the Gmail label ID for a rule target: a system
// label (SPAM, TRASH, ...) is resolved without creating anything, while an
// ordinary user label is ensured through its hierarchy. ok is false when a
// label could not be ensured and the failure has already been reported.
func resolveRuleLabelID(rep report.Reporter, srv *gmailapi.Service, config *Config, r *rule, ruleDesc string, labelNameToID, labelIDToName map[string]string) (id string, ok bool, err error) {
	if systemID, isSystem := systemLabelID(r.Label); isSystem {
		return systemID, true, nil
	}
	id, ensureErr := ensureLabelHierarchyREST(rep, srv, r.Label, labelNameToID, labelIDToName)
	if ensureErr == nil {
		return id, true, nil
	}
	if IsInsufficientScopeError(ensureErr) {
		return "", false, HandleScopeError(rep, config, ensureErr)
	}
	rep.Warnf("Warning: Failed to ensure label %q for rule '%s': %v\n", r.Label, ruleDesc, ensureErr)
	return "", false, nil
}

func exportSingleRule(rep report.Reporter, srv *gmailapi.Service, config *Config, rule *rule, labelNameToID, labelIDToName map[string]string, filters []*gmailapi.Filter) (bool, bool, error) {
	if strings.TrimSpace(rule.List) != "" {
		rule.Exported = false
		return false, true, nil
	}
	ruleDesc := rule.Sender
	if rule.Subject != "" {
		ruleDesc = fmt.Sprintf("subject:%s", rule.Subject)
	}

	if skipSpamRule(rule) {
		return false, true, nil
	}

	if rule.Exported && !config.ForceLearn {
		if config.Verbose {
			rep.Successf("    rule for '%s' -> label %q is already marked as exported. Skipping.\n", ruleDesc, rule.Label)
		}
		return false, true, nil
	}

	labelID, ok, errLabel := resolveRuleLabelID(rep, srv, config, rule, ruleDesc, labelNameToID, labelIDToName)
	if errLabel != nil {
		return false, false, errLabel
	}
	if !ok {
		rule.Exported = false
		return false, false, nil
	}

	existing := findExistingRuleFilter(filters, *rule)
	if existing != nil {
		if filterHasLabel(existing.Action, labelID) {
			if config.Verbose {
				rep.Successf("    rule for '%s' -> label %q already exists on Gmail. Skipping.\n", ruleDesc, rule.Label)
			}
			rule.Exported = true
			return false, true, nil
		}
		if config.ForceLearn {
			overwritten, err := forceOverwriteRemoteFilter(rep, srv, config, rule, ruleDesc, existing.Id, labelID)
			if err != nil {
				return false, false, err
			}
			if overwritten {
				return true, false, nil
			}
		}
		remoteActionDesc := describeFilterAction(existing.Action, labelIDToName)
		rep.Warnf("Filter for '%s' already exists on Gmail with different action (%s). Skipping to avoid conflict.\n", ruleDesc, remoteActionDesc)
		rep.Printf("    -> Remote filter action: %s\n", remoteActionDesc)
		rep.Printf("    -> Local rule suggests:  Add label %q and archive (remove INBOX)\n", rule.Label)
		rep.Printf("    -> To overwrite conflicting remote filters, run 'feral rule export force' or use '--force'.\n")
		rule.Exported = false
		return false, true, nil
	}

	filter := buildRuleFilter(*rule, labelID)
	_, errCreate := srv.Users.Settings.Filters.Create("me", filter).Do()
	if errCreate != nil {
		if IsInsufficientScopeError(errCreate) {
			return false, false, HandleScopeError(rep, config, errCreate)
		}
		rep.Warnf("Warning: Failed to create filter for '%s' on Gmail: %v\n", ruleDesc, errCreate)
		rule.Exported = false
		return false, false, nil
	}

	rep.Successf("Successfully created Gmail server filter for '%s' -> label %q (archives automatically)\n", ruleDesc, rule.Label)
	rule.Exported = true
	return true, false, nil
}

// exportRulesToGmailREST exports local rules from config.json to Gmail filters.
func exportRulesToGmailREST(rep report.Reporter, config *Config) error {
	if len(config.Rules) == 0 {
		rep.Infof("No rules defined in config.json. Nothing to export.\n")
		return nil
	}

	srv, err := GetGmailService(rep, config)
	if err != nil {
		return err
	}

	rep.Infof("Fetching existing labels from Gmail...\n")
	labelsRes, err := srv.Users.Labels.List("me").Do()
	if err != nil {
		return HandleScopeError(rep, config, fmt.Errorf("failed to list Gmail labels: %w", err))
	}

	gmailLabels := make(map[string]string)
	labelNameToID := make(map[string]string)
	labelIDToName := make(map[string]string)
	for _, l := range labelsRes.Labels {
		lowerName := strings.ToLower(l.Name)
		gmailLabels[lowerName] = l.Name
		labelNameToID[lowerName] = l.Id
		labelIDToName[l.Id] = l.Name
	}

	syncRuleLabelCasing(rep, config, gmailLabels)

	rep.Infof("Fetching existing filters from Gmail...\n")
	filtersRes, err := srv.Users.Settings.Filters.List("me").Do()
	if err != nil {
		return HandleScopeError(rep, config, fmt.Errorf("failed to list Gmail filters: %w", err))
	}

	rep.Infof("Processing %d local rules...\n", len(config.Rules))
	createdCount := 0
	skippedCount := 0
	configRulesStatusChanged := false
	reportedListRule := false
	spamRules := 0

	for i := range config.Rules {
		rule := &config.Rules[i]
		if strings.TrimSpace(rule.List) != "" {
			reportedListRule = skipListRule(rep, rule, reportedListRule, &configRulesStatusChanged)
			continue
		}
		if rule.Internal || (rule.Sender == "" && rule.Subject == "") || rule.Label == "" {
			continue
		}
		spamRules += spamRuleCount(rule)
		origExported := rule.Exported
		created, skipped, err := exportSingleRule(rep, srv, config, rule, labelNameToID, labelIDToName, filtersRes.Filter)
		if err != nil {
			return err
		}
		if rule.Exported != origExported {
			configRulesStatusChanged = true
		}
		if created {
			createdCount++
		}
		if skipped {
			skippedCount++
		}
	}

	if spamRules > 0 {
		rep.Infof(spamRuleNote, spamRules)
	}
	if configRulesStatusChanged {
		rep.Infof("Saving updated rule export statuses to config.json...\n")
		if errSave := updateLocalRulesInConfig(config, config.Rules); errSave != nil {
			rep.Warnf("Warning: Failed to save updated rules to config.json: %v\n", errSave)
		} else {
			rep.Successf("Successfully saved updated rules to config.json\n")
		}
	}

	rep.Printf("\n%s Export finished. Created %d new filters, skipped %d rules.\n", app.PrefixSuccess, createdCount, skippedCount)
	return nil
}

// skipListRule leaves a list rule out of the export: Gmail is not told
// about it, its Exported mark is cleared, and the note that list rules
// stay local is given once per run. It returns whether the note was given.
func skipListRule(rep report.Reporter, rule *cfg_acc.Rule, reported bool, changed *bool) bool {
	if !reported {
		rep.Warnf("Note: list rules are applied by feral, not exported to the server\n")
	}
	if rule.Exported {
		rule.Exported = false
		*changed = true
	}
	return true
}

func describeFilterAction(action *gmailapi.FilterAction, labelIDToName map[string]string) string {
	if action == nil {
		return "no action defined"
	}
	var parts []string

	if len(action.AddLabelIds) > 0 {
		parts = append(parts, fmt.Sprintf("Add label(s): %s", strings.Join(formatFilterActionLabels(action.AddLabelIds, labelIDToName), ", ")))
	}

	if len(action.RemoveLabelIds) > 0 {
		parts = append(parts, fmt.Sprintf("Remove label(s): %s", strings.Join(formatFilterActionLabels(action.RemoveLabelIds, labelIDToName), ", ")))
	}

	if action.Forward != "" {
		parts = append(parts, fmt.Sprintf("Forward to: %s", action.Forward))
	}

	if len(parts) == 0 {
		return "other action"
	}
	return strings.Join(parts, "; ")
}

// updateLocalRulesInConfig saves the rules slice back to ~/.config/feral/config.json
