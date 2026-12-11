package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"

	"github.com/sarielhp/clihelp"
)

func runRuleRoot(ctx *clihelp.Context, session *Session) error {
	if flagRuleExportFile != "" {
		return session.rules().Export(session.Config, flagRuleExportFile)
	}
	if flagRuleImportFile != "" {
		return session.rules().Import(session.Config, flagRuleImportFile)
	}
	ctx.App.RenderCommand(clihelp.Options{Writer: ctx.Stdout}, "rule")
	return nil
}

func newRuleAddCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:            "add",
		Title:           "rule add <email|message_id> [lbl]",
		Description:     "Add rule by sender or message ID.",
		LongDescription: "Add a server filter rule to auto-label emails from a sender or from a cached message ID.",
		UsageLine:       "feral rule add <email|message_id> [lbl]",
		Parameters: []clihelp.Param{
			{Name: "<email|message_id>", Description: "The sender email address or cached message ID."},
			{Name: "[lbl]", Description: "Target label (optional with message_id).", Complete: CompleteLabelRefs},
		},
		Args: clihelp.RangeArgs(1, 2),
		Run: func(ctx *clihelp.Context) error {
			arg0 := ctx.Args[0]
			label, err := ruleLabelArg(session, ctx.Args, 1)
			if err != nil {
				return err
			}
			if email.IsValidEmailOrDomain(arg0) {
				if label == "" {
					return fmt.Errorf("target label required when adding rule by email address: feral rule add %s <lbl>", arg0)
				}
				return addRuleToConfig(session, arg0, label, "")
			}
			return addRuleFromMessageID(session, arg0, label)
		},
		Examples: []clihelp.Example{
			{Line: `feral rule add notifications@github.com %Dev/GitHub`},
			{Line: `feral rule add 12345 %Dev/GitHub`},
			{Line: "feral rule add 12345"},
		},
	}
}

func newRuleAddByTitleCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:            "add-title",
		Title:           "rule add-title <title> <lbl>",
		Description:     "Add rule matching subject prefix.",
		LongDescription: "Add a server filter rule to auto-label emails with matching subject prefix.",
		UsageLine:       "feral rule add-title <title> <lbl>",
		Parameters: []clihelp.Param{
			{Name: "<title>", Description: "Subject prefix/substring to match."},
			{Name: "<lbl>", Description: "The target label/folder hierarchy.", Complete: CompleteLabelRefs},
		},
		Args: clihelp.ExactArgs(2),
		Run: func(ctx *clihelp.Context) error {
			label, err := ruleLabelArg(session, ctx.Args, 1)
			if err != nil {
				return err
			}
			return addRuleToConfig(session, "", label, ctx.Args[0])
		},
		Examples: []clihelp.Example{
			{Line: `feral rule add-title "[JIRA]" %Work/Jira`},
		},
	}
}

func newRuleAddListCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:            "add-list",
		Title:           "rule add-list <list-id|message_id> <lbl>",
		Description:     "Add rule matching a mailing list.",
		LongDescription: "Add a local rule filing every message from a mailing list, named by its List-Id or by a cached message from it. List rules are applied by feral itself; they are not exported to the server.",
		UsageLine:       "feral rule add-list <list-id|message_id> <lbl>",
		Parameters: []clihelp.Param{
			{Name: "<list-id|message_id>", Description: "Mailing list ID or cached message ID."},
			{Name: "<lbl>", Description: "The target label/folder hierarchy.", Complete: CompleteLabelRefs},
		},
		Args: clihelp.ExactArgs(2),
		Run: func(ctx *clihelp.Context) error {
			label, err := ruleLabelArg(session, ctx.Args, 1)
			if err != nil {
				return err
			}
			return addListRuleToConfig(session, ctx.Args[0], label)
		},
		Examples: []clihelp.Example{
			{Line: `feral rule add-list dev.lists.example.org %Lists/Dev`},
			{Line: `feral rule add-list 12345 %Lists/Dev`},
		},
	}
}

func newRuleDelCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:            "rm",
		NoAbbrev:        true,
		Aliases:         []string{"del"},
		Title:           "rule del <email|title|list:<id>>",
		Description:     "Remove rule by sender, subject or list.",
		LongDescription: "Remove an auto-labeling rule by sender email address, subject title, or list:<id> for a mailing-list rule.",
		UsageLine:       "feral rule rm <email|title|list:<id>>",
		Parameters: []clihelp.Param{
			{Name: "<email|title|list:<id>>", Description: "Sender, title or list:<id> to remove."},
		},
		Args: clihelp.ExactArgs(1),
		Run: func(ctx *clihelp.Context) error {
			return deleteRuleFromConfig(session, ctx.Args[0], os.Stdin)
		},
		Examples: []clihelp.Example{
			{Line: "feral rule rm notifications@github.com"},
			{Line: "feral rule rm list:dev.lists.example.org"},
		},
	}
}

func newRuleListCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:            "list",
		Aliases:         []string{"ls"},
		Title:           "rule list",
		Description:     "List custom routing rules.",
		LongDescription: "List custom routing rules with their target labels and export status.",
		UsageLine:       "feral rule list [flags]",
		Options: []clihelp.Option{
			clihelp.Bool(&flagRuleListAll, "-a, --all", false, "List all custom routing rules, including those already exported"),
		},
		Args: clihelp.NoArgs,
		Run: func(_ *clihelp.Context) error {
			return listRules(session)
		},
		Examples: []clihelp.Example{
			{Line: "feral rule list"},
			{Line: "feral rule list --all"},
		},
	}
}

// ruleActionSpec names a no-argument `rule` subcommand that runs an action.
type ruleActionSpec struct {
	name        string
	title       string
	description string
	longDesc    string
	usageLine   string
	action      func(*Session) error
}

func newRuleActionCmd(session *Session, spec ruleActionSpec) clihelp.Command {
	return clihelp.Command{
		Name:            spec.name,
		Title:           spec.title,
		Description:     spec.description,
		LongDescription: spec.longDesc,
		UsageLine:       spec.usageLine,
		Args:            clihelp.NoArgs,
		Run: func(_ *clihelp.Context) error {
			return spec.action(session)
		},
		Examples: []clihelp.Example{
			{Line: spec.usageLine},
		},
	}
}

func newRuleTidyCmd(session *Session) clihelp.Command {
	return newRuleActionCmd(session, ruleActionSpec{
		name:        "tidy",
		title:       "rule tidy",
		description: "Remove duplicate routing rules.",
		longDesc:    "Remove duplicate routing rules, keeping the last rule for each sender, subject or list.",
		usageLine:   "feral rule tidy",
		action:      tidyRules,
	})
}

func newRuleDeleteAllCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:            "rm-all",
		Title:           "rule rm-all",
		Description:     "Delete all rules for account.",
		LongDescription: "Delete all routing rules for the selected account.",
		UsageLine:       "feral rule rm-all [--yes]",
		Args:            clihelp.NoArgs,
		Options: []clihelp.Option{
			clihelp.Bool(&flagRuleDeleteAllYes, "-y, --yes", false, "Proceed without the confirmation prompt."),
		},
		Run: func(_ *clihelp.Context) error {
			if err := session.Confirm("delete every routing rule for this account", flagRuleDeleteAllYes); err != nil {
				return declined(session, err)
			}
			return deleteAllRules(session)
		},
		Examples: []clihelp.Example{
			{Line: "feral rule rm-all"},
		},
	}
}

func newRuleUpdateCmd(session *Session) clihelp.Command {
	return newRuleActionCmd(session, ruleActionSpec{
		name:        "update",
		title:       "rule update",
		description: "Sync blacklisted senders to rules.",
		longDesc:    "Ensure all blacklisted senders have a corresponding local rule.",
		usageLine:   "feral rule update",
		action:      syncBlacklistToRules,
	})
}

func newRuleExportCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:            "push",
		Aliases:         []string{"export"},
		Title:           "rule push",
		Description:     "Export local rules to server filters.",
		LongDescription: "Export local rules to mail server filters (e.g. Gmail filters or Sieve script). Mailing-list rules are skipped — feral applies them itself — and the export says so once.",
		UsageLine:       "feral rule push [force] [flags]",
		Parameters: []clihelp.Param{
			{
				Name:        "[force]",
				Description: "Overwrite existing remote filters.",
				Complete: func(toComplete string) []string {
					const forceArg = "force"
					if strings.HasPrefix(forceArg, strings.ToLower(toComplete)) {
						return []string{"force\toverwrite conflicting remote filters"}
					}
					return nil
				},
			},
		},
		Options: []clihelp.Option{
			clihelp.String(&flagSieveExport, "--sieve <file>", "", "Export rules as a Sieve script to file path"),
			clihelp.Bool(&flagForceRuleExport, "-f, --force", false, "Force overwrite conflicting remote filters"),
		},
		Args: clihelp.MaximumNArgs(1),
		Run: func(ctx *clihelp.Context) error {
			args := ctx.Args
			if flagForceRuleExport || (len(args) > 0 && strings.EqualFold(args[0], "force")) {
				session.Config.ForceLearn = true
			}
			if flagSieveExport != "" {
				return session.rules().ExportSieve(session.Config, flagSieveExport)
			}
			client, err := GetValidatedClient(session)
			if err != nil {
				return err
			}
			return client.ExportRules()
		},
		Examples: []clihelp.Example{
			{Line: "feral rule push"},
			{Line: "feral rule push --sieve ~/rules.sieve"},
		},
	}
}

// RuleCmd returns the clihelp.Command for the rule command.
func RuleCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:            "rule",
		Group:           "Rules",
		Description:     "Manage routing rules and server filters.",
		LongDescription: "Configure local routing rules and sync them as remote server-side filters (e.g. Gmail filters or JMAP/Sieve scripts) to automatically label or discard incoming messages. Mailing-list rules (`rule add-list`) are the exception: feral applies them itself and does not export them to server filters.",
		UsageLine:       "feral rule <subcommand> [args...]",
		// No positional arguments of its own: that is what lets clihelp tell a
		// mistyped subcommand from an argument, and suggest the right one.
		Args: clihelp.NoArgs,
		Options: []clihelp.Option{
			clihelp.String(&flagRuleExportFile, "--export <file>", "", "Export all existing rules to a file"),
			clihelp.String(&flagRuleImportFile, "--import <file>", "", "Import rules from a file"),
		},
		Subcommands: []clihelp.Command{
			newRuleAddCmd(session),
			newRuleAddByTitleCmd(session),
			newRuleAddListCmd(session),
			ruleAddDomainCmd(session),
			newRuleDelCmd(session),
			newRuleListCmd(session),
			newRuleTidyCmd(session),
			newRuleDeleteAllCmd(session),
			newRuleUpdateCmd(session),
			newRuleExportCmd(session),
			RuleRemoteCmd(session),
			hiddenRuleSubcommand(newRuleAddByTitleCmd(session), "add-by-title", "feral rule add-by-title <title> <lbl>"),
			hiddenRuleSubcommand(newRuleDeleteAllCmd(session), "delete-all", "feral rule delete-all [--yes]"),
			hiddenRuleSubcommand(newRuleDeleteAllCmd(session), "del-all", "feral rule del-all [--yes]"),
			hiddenRuleSubcommand(newRuleDelCmd(session), "delete", "feral rule delete <email|title|list:<id>>"),
		},
		Run: func(ctx *clihelp.Context) error {
			return runRuleRoot(ctx, session)
		},
		Examples: []clihelp.Example{
			{Line: "feral rule list"},
			{Line: `feral rule add notifications@github.com %Dev/GitHub`},
			{Line: `feral rule add-title "[ALERT]" "Alerts"`},
			{Line: "feral rule push"},
		},
	}
}

func hiddenRuleSubcommand(cmd clihelp.Command, name, usageLine string) clihelp.Command {
	cmd.Name = name
	cmd.Aliases = nil
	cmd.Hidden = true
	cmd.UsageLine = usageLine
	return cmd
}

// ruleLabelArg resolves the label argument at index i, if one was given, to
// the folder as the server spells it. A folder that does not exist yet is
// taken as written: a rule may be set up before the first message arrives.
//
// A rule belongs to the selected account, so a reference naming another one
// is refused rather than silently filed under the wrong account.
func ruleLabelArg(session *Session, args []string, i int) (string, error) {
	if len(args) <= i {
		return "", nil
	}
	raw := args[i]
	ref, err := cfg_g.ParseLabelRef(raw)
	if err != nil {
		return "", err
	}
	if ref.Account != "" {
		return "", fmt.Errorf("%w: rules belong to the selected account; use -A %s and write the label as %s%s",
			clihelp.ErrUsage, ref.Account, cfg_g.LabelSigil, ref.Label)
	}
	t, err := session.ResolveDestFolder(raw)
	if err != nil {
		return "", err
	}
	// Rules are stored as text in the config file.
	return t.Folder.String(), nil
}

func addRuleToConfig(session *Session, emailAddr, label, title string) error {
	resolved, err := cfg_g.Resolve(session.Config)
	if err != nil {
		return err
	}

	if emailAddr != "" {
		if !email.IsValidEmailOrDomain(emailAddr) {
			return fmt.Errorf("%q is not a valid email address or domain pattern (must contain '@' and valid domain)", emailAddr)
		}
		return upsertRule(session, resolved, cfg_acc.Rule{Sender: emailAddr, Label: label}, cfg_g.RuleCriterionSender)
	}
	return upsertRule(session, resolved, cfg_acc.Rule{Subject: title, Label: label}, cfg_g.RuleCriterionSubject)
}

// addListRuleToConfig adds a rule matching a mailing list. The argument is a
// List-Id (a phrase and brackets are allowed; UpsertRule stores it
// normalized) or a cached message ID, resolved to that message's List-Id --
// refused when the message has none, since there is then no list to match.
func addListRuleToConfig(session *Session, arg, label string) error {
	resolved, err := cfg_g.Resolve(session.Config)
	if err != nil {
		return err
	}
	if label == "" {
		return fmt.Errorf("target label required when adding a rule by list: feral rule add-list %s <lbl>", arg)
	}
	listID, found, err := listIDForCachedMessage(session, resolved.Account, arg)
	if err != nil {
		return err
	}
	if found {
		if listID == "" {
			return fmt.Errorf("message %s has no List-Id to match", arg)
		}
		arg = listID
	}
	return upsertRule(session, resolved, cfg_acc.Rule{List: arg, Label: label}, cfg_g.RuleCriterionList)
}

// upsertRule adds newRule to the selected account's rules -- retargeting the
// rule that already matches its sender, subject or list -- through
// cfg_g.UpsertRule, the path the TUI's rule-from-message form shares, and
// reports what it did.
func upsertRule(session *Session, resolved cfg_g.Resolved, newRule cfg_acc.Rule, criterion cfg_g.RuleCriterion) error {
	updated, stored, replaced, err := cfg_g.UpsertRule(resolved, newRule, criterion)
	if err != nil {
		return err
	}
	if updated {
		fmt.Fprintf(session.errOut(), "%s Updated existing rule for %s: %s -> %s (Account: %s)\n", app.PrefixSuccess, cfg_g.RuleDesc(stored), replaced, stored.Label, resolved.Account.Name)
		return nil
	}
	fmt.Fprintf(session.errOut(), "%s Added rule for %s -> %s (Account: %s)\n", app.PrefixSuccess, cfg_g.RuleDesc(stored), stored.Label, resolved.Account.Name)
	return nil
}

// normalizedListID is a List-Id as cli compares and displays it:
// email.ParseListID's normalized form, or the trimmed, lower-cased value
// when that refuses it.
func normalizedListID(value string) string {
	if id := email.ParseListID(value); id != "" {
		return id
	}
	return strings.ToLower(strings.TrimSpace(value))
}

// ruleIdent names a rule in a listing: its sender, its subject in brackets,
// or "list <id>" for a mailing-list rule.
func ruleIdent(r cfg_acc.Rule) string {
	if r.Subject != "" {
		return "[Subject: " + r.Subject + "]"
	}
	if r.List != "" {
		return "list " + normalizedListID(r.List)
	}
	return r.Sender
}

// ruleIndexForTarget is the index of the rule target names: a list:<id>
// target matches only a list rule, by its normalized List-Id; any other
// target matches by sender (as written, or as the parsed address) or subject.
// A rule is never matched on a field it does not have, so a list rule is not
// the empty sender/subject rule.
func ruleIndexForTarget(rules []cfg_acc.Rule, target string) int {
	targetClean := strings.TrimSpace(target)
	if len(targetClean) >= len("list:") && strings.EqualFold(targetClean[:len("list:")], "list:") {
		want := normalizedListID(strings.TrimSpace(targetClean[len("list:"):]))
		for i, r := range rules {
			if want != "" && r.List != "" && normalizedListID(r.List) == want {
				return i
			}
		}
		return -1
	}
	targetAddr := strings.ToLower(email.ParseEmailAddress(targetClean))
	for i, r := range rules {
		senderClean := strings.TrimSpace(r.Sender)
		senderAddr := strings.ToLower(email.ParseEmailAddress(senderClean))
		matchSender := senderClean != "" && (strings.EqualFold(senderClean, targetClean) ||
			(targetAddr != "" && (strings.EqualFold(senderAddr, targetAddr) || strings.EqualFold(senderClean, targetAddr))))
		matchSubject := r.Subject != "" && strings.EqualFold(r.Subject, targetClean)
		if matchSender || matchSubject {
			return i
		}
	}
	return -1
}

func deleteRuleFromConfig(session *Session, target string, stdin io.Reader) error {
	resolved, err := cfg_g.Resolve(session.Config)
	if err != nil {
		return err
	}

	var targetRuleIndex = -1
	var targetRule cfg_acc.Rule
	isIndexMatch := false

	// First, try matching as a 1-based index (rule number)
	if num, err := strconv.Atoi(target); err == nil && num > 0 {
		idx := num - 1
		if idx < len(resolved.Account.Rules) {
			targetRuleIndex = idx
			targetRule = resolved.Account.Rules[idx]
			isIndexMatch = true
		}
	}

	// If not matched as a valid index, search by sender, subject or list:<id>
	if targetRuleIndex == -1 {
		if idx := ruleIndexForTarget(resolved.Account.Rules, target); idx >= 0 {
			targetRuleIndex = idx
			targetRule = resolved.Account.Rules[idx]
		}
	}

	if targetRuleIndex == -1 {
		fmt.Fprintf(session.errOut(), "%s Rule %s not found.\n", app.PrefixWarn, target)
		return nil
	}

	// Show rule details
	ident := ruleIdent(targetRule)
	status := "pending"
	if targetRule.Exported {
		status = "exported"
	}
	if targetRule.Internal {
		status = "internal"
	}

	if isIndexMatch {
		fmt.Fprintf(session.out(), "Rule %d: %s -> %s [%s]\n", targetRuleIndex+1, ident, targetRule.Label, status)

		// Ask for confirmation Y/N from the user
		fmt.Fprint(session.out(), "Delete this rule? (y/N): ")
		reader := bufio.NewReader(stdin)
		input, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		input = strings.TrimSpace(strings.ToLower(input))
		if input != "y" && input != "yes" {
			fmt.Fprintln(session.out(), "Cancelled.")
			return nil
		}
	}

	// Delete this rule
	resolved.Account.Rules = append(resolved.Account.Rules[:targetRuleIndex], resolved.Account.Rules[targetRuleIndex+1:]...)
	fmt.Fprintf(session.errOut(), "%s Deleted rule for %s on account %s.\n", app.PrefixSuccess, ident, resolved.Account.Name)
	return cfg_g.SaveConfigFile(resolved.Path, resolved.File)
}

// tidyRules deduplicates rules and persists the result. This is what
// 'rule list' used to do silently as a side effect of listing.
func tidyRules(session *Session) error {
	resolved, err := cfg_g.Resolve(session.Config)
	if err != nil {
		return err
	}
	kept, removed := dedupeRules(session.out(), resolved.Account.Rules, true)
	if removed == 0 {
		fmt.Fprintf(session.errOut(), "%s No duplicate rules found for account %s.\n", app.PrefixInfo, resolved.Account.Name)
		return nil
	}
	resolved.Account.Rules = kept
	if saveErr := cfg_g.SaveConfigFile(resolved.Path, resolved.File); saveErr != nil {
		return fmt.Errorf("failed to save config during rule deduplication: %w", saveErr)
	}
	fmt.Fprintf(session.errOut(), "%s Removed %d duplicate rule(s) for account %s.\n", app.PrefixSuccess, removed, resolved.Account.Name)
	return nil
}

// dedupeRules returns the rules with earlier duplicates dropped (the last rule
// for a given sender, subject or list wins) and the number removed. When
// report is true each removal is printed. It never writes to disk.
func dedupeRules(w io.Writer, rules []cfg_acc.Rule, report bool) ([]cfg_acc.Rule, int) {
	seen := make(map[string]int)
	keyOf := func(r cfg_acc.Rule) string {
		if r.Sender != "" {
			return "sender:" + strings.ToLower(r.Sender)
		}
		if r.Subject != "" {
			return "subject:" + strings.ToLower(r.Subject)
		}
		if r.List != "" {
			return "list:" + normalizedListID(r.List)
		}
		return ""
	}
	for i, r := range rules {
		if k := keyOf(r); k != "" {
			seen[k] = i
		}
	}
	var kept []cfg_acc.Rule
	removed := 0
	for i, r := range rules {
		k := keyOf(r)
		if k == "" || i == seen[k] {
			kept = append(kept, r)
			continue
		}
		removed++
		if report {
			ident := ruleIdent(r)
			fmt.Fprintf(w, "%s Duplicate rule for '%s' -> %q (superseded by %q).\n",
				app.PrefixInfo, ident, r.Label, rules[seen[k]].Label)
		}
	}
	return kept, removed
}

func listRules(session *Session) error {
	resolved, err := cfg_g.Resolve(session.Config)
	if err != nil {
		return err
	}

	// Listing must not modify state. Report duplicates and let the user decide.
	// The notice is status, so it does not land in a redirected listing.
	if _, removed := dedupeRules(session.errOut(), resolved.Account.Rules, false); removed > 0 {
		fmt.Fprintf(session.errOut(), "%s %d duplicate rule(s) present. Run 'feral rule tidy' to remove them.\n",
			app.PrefixWarn, removed)
	}

	if wantJSON() {
		return session.emitJSON(ruleListing(resolved.Account.Rules))
	}

	if len(resolved.Account.Rules) == 0 {
		fmt.Fprintf(session.out(), "No rules found for account %s.\n", resolved.Account.Name)
		return nil
	}

	fmt.Fprintf(session.out(), "Rules for account %s:\n", resolved.Account.Name)
	for i, r := range resolved.Account.Rules {
		if !flagRuleListAll && r.Exported {
			continue
		}
		status := "pending"
		if r.Exported {
			status = "exported"
		}
		if r.Internal {
			status = "internal"
		}
		ident := ruleIdent(r)
		fmt.Fprintf(session.out(), "  %d. %s -> %s [%s]\n", i+1, ident, r.Label, status)
	}
	return nil
}

func deleteAllRules(session *Session) error {
	resolved, err := cfg_g.Resolve(session.Config)
	if err != nil {
		return err
	}

	resolved.Account.Rules = nil
	fmt.Fprintf(session.errOut(), "%s Deleted all rules for account %s.\n", app.PrefixSuccess, resolved.Account.Name)
	return cfg_g.SaveConfigFile(resolved.Path, resolved.File)
}

func syncBlacklistToRules(session *Session) error {
	resolved, err := cfg_g.Resolve(session.Config)
	if err != nil {
		return err
	}

	if len(resolved.Account.Blacklist) == 0 {
		fmt.Fprintf(session.out(), "No blacklisted senders for account %s.\n", resolved.Account.Name)
		return nil
	}

	if resolved.Account.SpamLearn == "" {
		return fmt.Errorf("no SpamLearn folder configured for account %s", resolved.Account.Name)
	}

	added := 0
	for _, emailAddr := range resolved.Account.Blacklist {
		found := false
		for _, r := range resolved.Account.Rules {
			if r.Sender != "" && strings.EqualFold(r.Sender, emailAddr) {
				found = true
				break
			}
		}
		if !found {
			resolved.Account.Rules = append(resolved.Account.Rules, cfg_acc.Rule{Sender: emailAddr, Label: resolved.Account.SpamLearn})
			fmt.Fprintf(session.out(), "  + %s -> %s\n", emailAddr, resolved.Account.SpamLearn)
			added++
		}
	}

	if added > 0 {
		fmt.Fprintf(session.errOut(), "%s Added %d rule(s) for blacklisted sender(s) on account %s.\n", app.PrefixSuccess, added, resolved.Account.Name)
	} else {
		fmt.Fprintf(session.out(), "All blacklisted senders already have rules for account %s.\n", resolved.Account.Name)
	}
	return cfg_g.SaveConfigFile(resolved.Path, resolved.File)
}

// ruleJSON is one routing rule as a script sees it.
type ruleJSON struct {
	Sender   string `json:"sender,omitempty"`
	Subject  string `json:"subject,omitempty"`
	List     string `json:"list,omitempty"`
	Label    string `json:"label"`
	Exported bool   `json:"exported"`
	Internal bool   `json:"internal"`
}

// ruleListing renders the rules for --json, honouring --all the same way the
// text listing does.
func ruleListing(rules []cfg_acc.Rule) []ruleJSON {
	out := make([]ruleJSON, 0, len(rules))
	for _, r := range rules {
		if !flagRuleListAll && r.Exported {
			continue
		}
		out = append(out, ruleJSON{
			Sender:   r.Sender,
			Subject:  r.Subject,
			List:     r.List,
			Label:    r.Label,
			Exported: r.Exported,
			Internal: r.Internal,
		})
	}
	return out
}
