package outlook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"strings"

	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	myme "github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

type graphRule struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Sequence    int    `json:"sequence"`
	IsEnabled   bool   `json:"isEnabled"`
	Conditions  struct {
		SenderContains  []string `json:"senderContains,omitempty"`
		SubjectContains []string `json:"subjectContains,omitempty"`
	} `json:"conditions"`
	Actions struct {
		MoveToFolder string `json:"moveToFolder,omitempty"`
	} `json:"actions"`
}

func (c *client) CheckAndApplyRules(messageIDs []myme.ID, source label.Folder, _ string) ([]myme.ID, error) {
	if len(messageIDs) == 0 {
		return messageIDs, nil
	}
	if err := c.init(); err != nil {
		return nil, err
	}

	var remainingIDs []myme.ID
	dec := new(mime.WordDecoder)

	for _, id := range messageIDs {
		data, rErr := msg.Read(c.config.AccountCache, id)
		if rErr != nil {
			remainingIDs = append(remainingIDs, id)
			continue
		}

		localEmail, errParse := mail.ReadMessage(bytes.NewReader(data))
		if errParse != nil {
			remainingIDs = append(remainingIDs, id)
			continue
		}

		fromHeader := localEmail.Header.Get("From")
		sender := myme.ParseEmailAddress(fromHeader)
		subject := myme.DecodeHeader(dec, localEmail.Header.Get("Subject"))
		listID := myme.ParseListID(localEmail.Header.Get("List-Id"))

		if matchedRule := cfg_acc.MatchRules(c.config.Rules, cfg_acc.RuleInput{Sender: sender, Subject: subject, ListID: listID}); matchedRule != nil {
			if c.config.Verbose {
				c.rep.Infof("Outlook Rule match: moving %s to %q\n", id, matchedRule.Label)
			}
			errMove := c.MoveEmail([]myme.ID{id}, source, label.FromServer(matchedRule.Label))
			if errMove != nil {
				remainingIDs = append(remainingIDs, id)
			}
		} else {
			remainingIDs = append(remainingIDs, id)
		}
	}

	return remainingIDs, nil
}

func (c *client) GetFilters() (mailclient.FilterListing, error) {
	listing := mailclient.FilterListing{Title: "REMOTE OUTLOOK FILTERS"}

	if err := c.init(); err != nil {
		return listing, err
	}

	resp, err := c.client.Get("https://graph.microsoft.com/v1.0/me/mailFolders/inbox/messagerules")
	if err != nil {
		return listing, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return listing, fmt.Errorf("list filters failed: status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	var res struct {
		Value []graphRule `json:"value"`
	}
	if err := decodeJSONBody(resp.Body, &res); err != nil {
		return listing, err
	}

	for _, r := range res.Value {
		status := "disabled"
		if r.IsEnabled {
			status = "enabled"
		}
		var conds []string
		if len(r.Conditions.SenderContains) > 0 {
			conds = append(conds, "From: "+strings.Join(r.Conditions.SenderContains, ", "))
		}
		if len(r.Conditions.SubjectContains) > 0 {
			conds = append(conds, "Subject: "+strings.Join(r.Conditions.SubjectContains, ", "))
		}
		match := strings.Join(conds, " AND ")
		if match == "" {
			match = "No conditions"
		}
		listing.Filters = append(listing.Filters, mailclient.Filter{
			ID:          r.DisplayName,
			RemoteID:    r.ID,
			Status:      status,
			Match:       match,
			Action:      "Move to folder ID " + r.Actions.MoveToFolder,
			Sender:      strings.Join(r.Conditions.SenderContains, ", "),
			Subject:     strings.Join(r.Conditions.SubjectContains, ", "),
			TargetLabel: r.Actions.MoveToFolder,
		})
	}
	return listing, nil
}

func (c *client) ExportRules() error {
	if err := c.init(); err != nil {
		return err
	}

	resp, err := c.client.Get("https://graph.microsoft.com/v1.0/me/mailFolders/inbox/messagerules")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b := readErrorBody(resp.Body)
		return fmt.Errorf("fetching rules failed: status %d: %s", resp.StatusCode, b)
	}

	var res struct {
		Value []graphRule `json:"value"`
	}
	if decodeErr := decodeJSONBody(resp.Body, &res); decodeErr != nil {
		return fmt.Errorf("decoding rules failed: %w", decodeErr)
	}

	plan, err := c.ruleExportPlan()
	if err != nil {
		return err
	}
	if len(plan) == 0 {
		return nil
	}
	var retire []graphRule
	for _, old := range res.Value {
		if !strings.HasPrefix(old.DisplayName, "mail_cli_rule_") {
			continue
		}
		if old.ID == "" {
			return fmt.Errorf("managed Outlook rule %q is missing its ID", old.DisplayName)
		}
		retire = append(retire, old)
		report.Or(c.rep).Infof("Existing rule %q (%s) would be retired after successful replacement.\n", old.DisplayName, old.ID)
	}
	if len(retire) > 0 && !c.config.ForceLearn {
		return fmt.Errorf("replacing %d managed Outlook rules requires explicit --force", len(retire))
	}
	if err := c.stageRules(plan, res.Value); err != nil {
		return err
	}
	if err := c.deleteExistingMailCliRules(retire); err != nil {
		return err
	}

	c.rep.Successf("Successfully exported local rules to Outlook.\n")
	return nil
}

func (c *client) deleteExistingMailCliRules(rules []graphRule) error {
	for _, r := range rules {
		if !strings.HasPrefix(r.DisplayName, "mail_cli_rule_") {
			continue
		}
		endpoint := fmt.Sprintf("https://graph.microsoft.com/v1.0/me/mailFolders/inbox/messagerules/%s", url.PathEscape(r.ID))
		req, err := http.NewRequest(http.MethodDelete, endpoint, nil)
		if err != nil {
			return err
		}
		dResp, dErr := c.client.Do(req)
		if dErr != nil {
			return fmt.Errorf("deleting rule %s failed: %w", r.ID, dErr)
		}
		if dResp.StatusCode != http.StatusNoContent && dResp.StatusCode != http.StatusOK {
			b := readErrorBody(dResp.Body)
			_ = dResp.Body.Close()
			return fmt.Errorf("deleting rule %s failed: status %d: %s", r.ID, dResp.StatusCode, b)
		}
		_ = dResp.Body.Close()
	}
	return nil
}

func (c *client) exportSingleRule(rule cfg_acc.Rule, index int) error {
	if strings.TrimSpace(rule.List) != "" {
		return nil // a list rule is applied by feral, never posted to Graph
	}
	prepared, err := c.planRule(rule, index)
	if err != nil {
		return err
	}
	_, err = c.postRule(prepared)
	return err
}

func (c *client) ruleExportPlan() ([]plannedRule, error) {
	var plan []plannedRule
	reportedListRule := false
	for i, rule := range c.config.Rules {
		if strings.TrimSpace(rule.List) != "" {
			if !reportedListRule {
				c.rep.Warnf("Note: list rules are applied by feral, not exported to the server\n")
				reportedListRule = true
			}
			continue
		}
		if rule.Internal || (rule.Sender == "" && rule.Subject == "") {
			continue
		}
		prepared, err := c.planRule(rule, i)
		if err != nil {
			return nil, err
		}
		plan = append(plan, prepared)
	}

	return plan, nil
}

type plannedRule struct {
	index int
	body  []byte
}

func (c *client) planRule(rule cfg_acc.Rule, index int) (plannedRule, error) {
	if strings.TrimSpace(rule.Label) == "" {
		return plannedRule{}, fmt.Errorf("rule %d has no destination", index+1)
	}
	destFolderID, err := c.folderIDCreating(label.FromServer(rule.Label))
	if err != nil {
		return plannedRule{}, fmt.Errorf("destination folder %q for rule %d: %w", rule.Label, index+1, err)
	}
	if destFolderID == "" {
		return plannedRule{}, fmt.Errorf("destination folder %q for rule %d not found", rule.Label, index+1)
	}

	payload := map[string]interface{}{
		"displayName": fmt.Sprintf("mail_cli_rule_%d", index+1),
		"sequence":    index + 1,
		"isEnabled":   true,
		"actions": map[string]interface{}{
			"moveToFolder": destFolderID,
		},
	}

	conditions := make(map[string]interface{})
	if rule.Sender != "" {
		conditions["senderContains"] = []string{rule.Sender}
	}
	if rule.Subject != "" {
		conditions["subjectContains"] = []string{rule.Subject}
	}
	payload["conditions"] = conditions

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return plannedRule{}, fmt.Errorf("failed to marshal rule %d: %w", index+1, err)
	}

	return plannedRule{index: index, body: bodyBytes}, nil
}

// stageRules only rolls back IDs returned by this run. An ambiguous POST
// cannot safely be undone by a name lookup, since prior rules use those names.
func (c *client) stageRules(plan []plannedRule, existing []graphRule) error {
	known := make(map[string]bool)
	for _, r := range existing {
		known[r.ID] = true
	}
	var staged []graphRule
	for _, r := range plan {
		id, err := c.postRule(r)
		if err == nil && known[id] {
			err = fmt.Errorf("server reused Outlook rule ID %q", id)
		}
		if err != nil {
			rollback := c.deleteExistingMailCliRules(staged)
			if rollback != nil {
				return fmt.Errorf("%w (undoing newly created rules also failed: %v)", err, rollback)
			}
			return err
		}
		known[id] = true
		staged = append(staged, graphRule{ID: id, DisplayName: fmt.Sprintf("mail_cli_rule_%d", r.index+1)})
	}
	return nil
}

func (c *client) postRule(rule plannedRule) (string, error) {
	index, bodyBytes := rule.index, rule.body
	cResp, cErr := c.client.Post("https://graph.microsoft.com/v1.0/me/mailFolders/inbox/messagerules", "application/json", bytes.NewReader(bodyBytes))
	if cErr != nil {
		return "", fmt.Errorf("failed to export rule %d: %w", index+1, cErr)
	}
	defer cResp.Body.Close()
	what := fmt.Sprintf("failed to export rule %d", index+1)
	if cResp.StatusCode != http.StatusCreated && cResp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: status %d: %s", what, cResp.StatusCode, readErrorBody(cResp.Body))
	}
	var created graphRule
	if err := decodeGraphAnswer(cResp, what, &created); err != nil {
		return "", err
	}
	if created.ID == "" || created.ID == "." || created.ID == ".." {
		return "", fmt.Errorf("%s: missing created rule ID", what)
	}
	return created.ID, nil
}

func (c *client) DeleteFilter(id string) error {
	if err := c.init(); err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodDelete, "https://graph.microsoft.com/v1.0/me/mailFolders/inbox/messagerules/"+id, nil)
	if err != nil {
		return err
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return graphActionAnswer(resp, fmt.Sprintf("failed to delete Outlook rule %s", id))
}
