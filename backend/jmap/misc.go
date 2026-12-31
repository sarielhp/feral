package jmap

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/backend/spamlearn"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/spam"
	"github.com/sarielhp/feral/train"

	"git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail/mailbox"
)

func (c *client) GetLabelItems() ([]cfg_acc.Item, error) {
	if err := c.init(); err != nil {
		return nil, err
	}

	req := &jmap.Request{}
	req.Invoke(&mailbox.Get{
		Account: c.accID,
	})
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	// A method-level error lists no mailbox: an empty listing here is
	// persisted by the caller as the folder list, denying folders the
	// server holds.
	if err := methodOutcomeError(resp, "Mailbox/get", (*mailbox.GetResponse)(nil)); err != nil {
		return nil, err
	}

	var mbs []*mailbox.Mailbox
	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*mailbox.GetResponse); ok {
			mbs = r.List
		}
	}

	getFullPath := mailboxFullPath(mbs)

	var items []cfg_acc.Item
	for _, mb := range mbs {
		items = append(items, cfg_acc.Item{
			Name:           mb.Name,
			FullName:       getFullPath(mb),
			MessagesTotal:  int64(mb.TotalEmails),
			MessagesUnread: int64(mb.UnreadEmails),
			IsLabel:        true,
			Role:           string(mb.Role),
		})
	}

	return items, nil
}

// mailboxFullPath resolves each mailbox's full path by walking ParentID links.
// A mailbox whose parent is not in mbs keeps its own name.
func mailboxFullPath(mbs []*mailbox.Mailbox) func(*mailbox.Mailbox) string {
	byID := make(map[jmap.ID]*mailbox.Mailbox, len(mbs))
	for _, mb := range mbs {
		byID[mb.ID] = mb
	}
	var fullPath func(mb *mailbox.Mailbox, seen map[jmap.ID]bool) string
	fullPath = func(mb *mailbox.Mailbox, seen map[jmap.ID]bool) string {
		if mb.ParentID == "" || seen[mb.ID] {
			return mb.Name
		}
		parent, exists := byID[mb.ParentID]
		if !exists || seen[parent.ID] {
			return mb.Name
		}
		seen[mb.ID] = true
		return fullPath(parent, seen) + "/" + mb.Name
	}
	return func(mb *mailbox.Mailbox) string {
		return fullPath(mb, make(map[jmap.ID]bool))
	}
}

func (c *client) RenameLabel(oldFolder label.Folder, newFolder label.Folder) error {
	oldName := oldFolder.String()
	newName := newFolder.String()
	if err := label.ValidateNewName(newName); err != nil {
		return err
	}
	if err := c.init(); err != nil {
		return err
	}

	mbID, err := c.getMailboxID(oldName)
	if err != nil {
		return err
	}

	parts := strings.Split(newName, "/")
	localName := parts[len(parts)-1]

	var parentID jmap.ID
	if len(parts) > 1 {
		parentPath := strings.Join(parts[:len(parts)-1], "/")
		parentID, err = c.createMailboxPath(parentPath)
		if err != nil {
			return err
		}
	}

	req := &jmap.Request{}
	patch := jmap.Patch{
		"name": localName,
	}
	if len(parts) > 1 {
		patch["parentId"] = string(parentID)
	} else {
		patch["parentId"] = nil
	}

	req.Invoke(&mailbox.Set{
		Account: c.accID,
		Update: map[jmap.ID]jmap.Patch{
			mbID: patch,
		},
	})

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	// A method-level error refuses the rename as a whole; the success line
	// below may only print once the server is known to have answered.
	if err := methodOutcomeError(resp, "Mailbox/set", (*mailbox.SetResponse)(nil)); err != nil {
		return err
	}

	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*mailbox.SetResponse); ok {
			if errSet := r.NotUpdated[mbID]; errSet != nil {
				return fmt.Errorf("failed to rename JMAP mailbox: %s", safeStr(errSet.Description))
			}
			if _, ok := r.Updated[mbID]; !ok {
				return fmt.Errorf("server did not confirm rename of mailbox %s", mbID)
			}
		}
	}

	c.rep.Successf("Successfully renamed JMAP mailbox %q to %q.\n", oldName, newName)
	return c.loadMailboxes()
}

func (c *client) FixLabels() error {
	c.rep.Infof("JMAP mailboxes hierarchy is managed automatically by the JMAP server.\n")
	return nil
}

func (c *client) DeleteLabel(folder label.Folder) error {
	name := folder.String()
	if err := c.init(); err != nil {
		return err
	}

	mbID, err := c.getMailboxID(name)
	if err != nil {
		return err
	}

	req := &jmap.Request{}
	req.Invoke(&mailbox.Set{
		Account: c.accID,
		Destroy: []jmap.ID{mbID},
	})

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	// A method-level error refuses the deletion as a whole; the success
	// line below may only print once the server is known to have answered.
	if err := methodOutcomeError(resp, "Mailbox/set", (*mailbox.SetResponse)(nil)); err != nil {
		return err
	}

	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*mailbox.SetResponse); ok {
			if errSet := r.NotDestroyed[mbID]; errSet != nil {
				return fmt.Errorf("failed to delete JMAP mailbox: %s", safeStr(errSet.Description))
			}
			if !slices.Contains(r.Destroyed, mbID) {
				return fmt.Errorf("server did not confirm deletion of mailbox %s", mbID)
			}
		}
	}

	c.rep.Successf("Successfully deleted JMAP mailbox %q.\n", name)
	return c.loadMailboxes()
}

func selectJMAPRulesToExport(rep report.Reporter, rules []cfg_acc.Rule, forceLearn bool, accountName string) []cfg_acc.Rule {
	var rulesToExport []cfg_acc.Rule
	reportedListRule := false
	for _, rule := range rules {
		if strings.TrimSpace(rule.List) != "" {
			if !reportedListRule {
				rep.Warnf("Note: list rules are applied by feral, not exported to the server\n")
				reportedListRule = true
			}
			continue
		}
		if rule.Internal {
			continue
		}
		if forceLearn || !rule.Exported {
			rulesToExport = append(rulesToExport, rule)
		}
	}
	switch {
	case forceLearn:
		rep.Infof("Force mode: will export all rules (server-side filters not supported by this JMAP server).\n")
	case len(rulesToExport) == 0:
		rep.Infof("All rules for account %s are already exported.\n", accountName)
	default:
		rep.Infof("Exporting %d unexported rule(s)...\n", len(rulesToExport))
	}
	return rulesToExport
}

func markRulesExported(rules []cfg_acc.Rule) {
	for i := range rules {
		if strings.TrimSpace(rules[i].List) != "" {
			rules[i].Exported = false
			continue
		}
		if !rules[i].Internal {
			rules[i].Exported = true
		}
	}
}

func (c *client) ExportRules() error {
	if err := c.init(); err != nil {
		return err
	}

	resolved, err := cfg_g.Resolve(c.config)
	if err != nil {
		return err
	}

	if len(resolved.Account.Rules) == 0 {
		c.rep.Warnf("No rules found to export for account %s.\n", resolved.Account.Name)
		return nil
	}

	rulesToExport := selectJMAPRulesToExport(c.rep, resolved.Account.Rules, c.config.ForceLearn, resolved.Account.Name)
	if len(rulesToExport) == 0 {
		return nil
	}

	c.rep.Warnf("Note: Server-side filter creation is not supported by this JMAP server.\n")
	c.rep.Warnf("Rules will be marked as exported locally in config.\n\n")
	for _, r := range rulesToExport {
		c.rep.Printf("  - %s -> %s\n", cfg_g.RuleDesc(r), r.Label)
	}

	markRulesExported(resolved.Account.Rules)
	if err := cfg_g.SaveConfigFile(resolved.Path, resolved.File); err != nil {
		return err
	}
	markRulesExported(c.config.Rules)

	c.rep.Successf("Marked %d rule(s) as exported locally for account %s.\n", len(rulesToExport), resolved.Account.Name)
	return nil
}

// GetFilters reports the local routing rules. JMAP has no server-side filters
// at all, so the note explains what the user is actually looking at.
func (c *client) GetFilters() (mailclient.FilterListing, error) {
	resolved, err := cfg_g.Resolve(c.config)
	if err != nil {
		return mailclient.FilterListing{}, err
	}

	listing := mailclient.FilterListing{
		Title: "SERVER FILTERS FOR ACCOUNT: " + strings.ToUpper(resolved.Account.Name),
		Note: "JMAP servers (including FastMail) do not support server-side\n" +
			"  mail filters. The following are local routing rules.",
	}

	for _, rule := range resolved.Account.Rules {
		status := "unexported"
		if rule.Exported {
			status = "exported"
		}
		// A rule may match on sender, on subject, or on both. Showing only the
		// sender left a subject rule with a blank identifier.
		var match []string
		if rule.Sender != "" {
			match = append(match, "From: "+rule.Sender)
		}
		if rule.Subject != "" {
			match = append(match, "Subject: "+rule.Subject)
		}
		if rule.List != "" {
			match = append(match, "List: "+rule.List)
		}
		id := rule.Sender
		if id == "" {
			id = rule.Subject
		}
		if id == "" && rule.List != "" {
			id = "list " + rule.List
		}
		if id == "" {
			id = "(no criteria)"
		}
		listing.Filters = append(listing.Filters, mailclient.Filter{
			ID:     id,
			Status: status,
			Match:  strings.Join(match, " AND "),
			Action: rule.Label,
		})
	}
	return listing, nil
}

func (c *client) DeleteFilter(_ string) error {
	return fmt.Errorf("JMAP does not support server-side filters")
}

func (c *client) LearnSpam() error {
	c.ResetTraining()
	if err := c.init(); err != nil {
		return err
	}

	spamFolder, err := c.spamFolder()
	if err != nil {
		return err
	}

	ids, err := c.fetchFolder(label.FromServer(spamFolder), -1)
	if err != nil {
		return err
	}

	if len(ids) == 0 {
		c.rep.Infof("JMAP Spam folder is empty.\n")
		return nil
	}

	total := len(ids)

	if err := app.RunPreFlightCheck(); err != nil {
		return err
	}

	trainedUidsPath := train.SpamUIDPath(c.config.AccountCache)
	trainedUids := make(map[string]bool)
	if !c.config.ForceLearn {
		// A ledger that will not parse stops the run: carrying on would
		// retrain every message in the mailbox and skew the corpus.
		ledger, lErr := train.Open(trainedUidsPath)
		if lErr != nil {
			return fmt.Errorf("%w; delete the file to start the trained-spam record over", lErr)
		}
		for _, id := range ledger.IDs() {
			trainedUids[id] = true
		}
	}

	successCount := 0
	alreadyLearnedCount := 0
	ignoredCount := 0

	for i, id := range ids {
		if trainedUids[string(id)] {
			alreadyLearnedCount++
			continue
		}

		data, rErr := msg.Read(c.config.AccountCache, id)
		if rErr != nil {
			ignoredCount++
			continue
		}
		emailBytes := data

		errRun := spam.TrainSpam(emailBytes)
		if errRun == nil {
			successCount++
			trainedUids[string(id)] = true
			_ = msg.ForgetEvidence(c.config.AccountCache, id)
		} else if c.config.Verbose {
			c.rep.Warnf("    Bogofilter training failed for ID %s: %v\n", id, errRun)
		}

		c.rep.Progress(i+1, total, "Training classifier")
	}

	spamlearn.RecordTrained(trainedUidsPath, trainedUids)

	c.rep.Successf("%s\n", app.TrainingSummary("spam message(s)", successCount, alreadyLearnedCount, ignoredCount))
	return c.FinishTraining(ids, trainedUids, 0)
}
