package gmail

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/sarielhp/feral/backend/spamlearn"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"

	"github.com/sarielhp/feral/cache/msgstore"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"

	gmailapi "google.golang.org/api/gmail/v1"
)

// client implements the MailClient interface using the Gmail REST API wrapper.
type client struct {
	spamlearn.Snapshot
	config  *Config
	account AccountConfig
	rep     report.Reporter

	srvMu sync.Mutex
	srv   *gmailapi.Service
}

// NewClient builds a client that reports progress through rep. A nil rep
// discards, which suits a caller that has nowhere to show it.
func NewClient(acc AccountConfig, config *Config, rep report.Reporter) mailclient.MailClient {
	return &client{config: config, account: acc, rep: report.Or(rep)}
}

func (c *client) service(ctx context.Context) (*gmailapi.Service, error) {
	c.srvMu.Lock()
	defer c.srvMu.Unlock()
	if c.srv != nil {
		return c.srv, nil
	}
	srv, err := GetGmailServiceContext(ctx, c.rep, c.config)
	if err != nil {
		return nil, err
	}
	c.srv = srv
	return srv, nil
}

func (c *client) Validate() error {
	if err := cfg_g.ValidateAccountParams(c.account); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), msgstore.DefaultFetchTimeout)
	defer cancel()
	srv, err := GetGmailServiceContext(ctx, c.rep, c.config)
	if err != nil {
		return err
	}
	if _, err := srv.Users.Labels.List("me").Context(ctx).Do(); err != nil {
		return err
	}
	return nil
}

func (c *client) GetMatchingLabels(prefix string) ([]string, error) {
	return GetMatchingLabels(c.rep, c.config, prefix)
}

func (c *client) FetchAndDownloadEmails(folder label.Folder, cacheSubdir string) ([]email.ID, error) {
	folderName := folder.String()
	return fetchAndDownloadEmailsREST(c.rep, c.config, folderName, cacheSubdir)
}

func (c *client) FetchLatestAccountEmails(limit int) ([]cfg_acc.MessageFolderRef, error) {
	return fetchLatestAccountEmailsREST(c.rep, c.config, limit)
}

func (c *client) LatestInboxIDs(ctx context.Context, limit int) ([]email.ID, error) {
	srv, err := c.service(ctx)
	if err != nil {
		return nil, err
	}
	res, err := srv.Users.Messages.List("me").LabelIds("INBOX").MaxResults(int64(limit)).
		Fields("messages/id").Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("list inbox: %w", err)
	}
	ids := make([]email.ID, 0, len(res.Messages))
	for _, m := range res.Messages {
		ids = append(ids, email.ID(m.Id))
	}
	return ids, nil
}

func (c *client) CheckAndApplyRules(messageIDs []email.ID, source label.Folder, cacheSubdir string) ([]email.ID, error) {
	sourceLabelName := source.String()
	return checkAndApplyRulesREST(c.rep, messageIDs, c.config, sourceLabelName, cacheSubdir)
}

func (c *client) ReportSpam(messageIDs []email.ID, source label.Folder) error {
	sourceLabelName := source.String()
	return reportSpamToGmailREST(c.rep, messageIDs, c.config, sourceLabelName)
}

func (c *client) MoveToInbox(messageIDs []email.ID, source label.Folder) error {
	sourceLabelName := source.String()
	return moveToInboxGmailREST(c.rep, messageIDs, c.config, sourceLabelName)
}

func (c *client) MoveEmail(messageIDs []email.ID, source label.Folder, dest label.Folder) error {
	sourceLabelName := source.String()
	destLabelName := dest.String()
	return moveEmailGmailREST(c.rep, messageIDs, c.config, sourceLabelName, destLabelName)
}

func (c *client) CopyEmail(messageIDs []email.ID, source label.Folder, dest label.Folder) error {
	sourceLabelName := source.String()
	destLabelName := dest.String()
	return copyEmailGmailREST(c.rep, c.config, messageIDs, sourceLabelName, destLabelName)
}

func (c *client) MoveAllSpam(dest label.Folder) error {
	destLabel := dest.String()
	return moveAllSpamInGmailREST(c.rep, c.config, destLabel)
}

func (c *client) DeleteAllSpam() error {
	return deleteAllSpamInGmailREST(c.rep, c.config)
}

func (c *client) ShowPoliticalSpam(autoBlacklist bool) error {
	return showPoliticalSpamInGmailREST(c.rep, c.config, autoBlacklist)
}

func (c *client) GetLabelItems() ([]item, error) {
	return getLabelItemsGmailREST(c.rep, c.config)
}

func (c *client) MarkAsRead(messageIDs []email.ID) error {
	return setReadGmailREST(c.rep, c.config, messageIDs, true)
}

func (c *client) MarkAsUnread(messageIDs []email.ID) error {
	return setReadGmailREST(c.rep, c.config, messageIDs, false)
}

func (c *client) SetFlagged(messageIDs []email.ID, flagged bool) error {
	return setFlaggedGmailREST(c.rep, c.config, messageIDs, flagged)
}

func (c *client) RenameLabel(oldFolder label.Folder, newFolder label.Folder) error {
	oldName := oldFolder.String()
	newName := newFolder.String()
	return renameGmailLabelREST(c.rep, c.config, oldName, newName)
}

func (c *client) FixLabels() error {
	return fixGmailLabelsREST(c.rep, c.config)
}

func (c *client) DeleteLabel(folder label.Folder) error {
	name := folder.String()
	return deleteGmailLabelREST(c.rep, c.config, name)
}

func (c *client) ExportRules() error {
	return exportRulesToGmailREST(c.rep, c.config)
}

func (c *client) GetFilters() (mailclient.FilterListing, error) {
	return gmailFilters(c.rep, c.config)
}

func (c *client) DeleteFilter(id string) error {
	return deleteGmailFilterREST(c.rep, c.config, id)
}

func (c *client) Config() *Config {
	return c.config
}

func (c *client) RewriteRuleLabelCasing(label string) string {
	return rewriteRuleLabelCasing(c.rep, c.config, label)
}

func (c *client) inboxName() string {
	return "INBOX"
}

func (c *client) BackendType() string { return "gmail" }

// Capabilities declares Gmail's system labels, which the API names without
// a listing: Archive is no label at all (archiving removes INBOX, and a
// label named Archive is honoured when one exists), SPAM is where
// ReportSpam files, and SENT and DRAFT are the labels' own names. The
// authored spellings are every name the backend resolves for Sent and
// Drafts -- the API's SENT and DRAFT/DRAFTS beside the IMAP spellings a
// cached index or a typed reference can carry.
func (c *client) Capabilities() mailclient.Capabilities {
	return mailclient.Capabilities{
		AuthoredFolderNames: slices.Clone(gmailAuthoredFolderNames),
	}
}

// gmailAuthoredFolderNames is every spelling the backend resolves for
// Sent and Drafts, built once; Capabilities clones it so a caller cannot
// mutate the shared slice through the returned struct.
var gmailAuthoredFolderNames = []string{
	"Sent", "Sent Mail", "Draft", "Drafts",
	"[Gmail]/Sent", "[Gmail]/Sent Mail", "[Gmail]/Draft", "[Gmail]/Drafts",
	"[Google Mail]/Sent", "[Google Mail]/Sent Mail", "[Google Mail]/Draft", "[Google Mail]/Drafts",
}

// GetMatchingLabels fetches Gmail labels matching a prefix.
func GetMatchingLabels(rep report.Reporter, config *Config, prefix string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), msgstore.DefaultFetchTimeout)
	defer cancel()
	srv, err := GetGmailServiceContext(ctx, rep, config)
	if err != nil {
		return nil, err
	}

	labelsRes, err := executeGmailOpWithRetry(ctx, "list labels", func() (*gmailapi.ListLabelsResponse, error) {
		return srv.Users.Labels.List("me").Context(ctx).Do()
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list Gmail labels: %w", err)
	}

	var matched []string
	prefixLower := strings.ToLower(prefix)
	for _, l := range labelsRes.Labels {
		if strings.HasPrefix(strings.ToLower(l.Name), prefixLower) {
			matched = append(matched, l.Name)
		}
	}

	if len(matched) == 0 {
		if id, ok := systemLabelID(prefix); ok {
			matched = append(matched, id)
		}
	}

	sort.Strings(matched)
	return matched, nil
}

// InboxFolder is the account's inbox, as the server names it.
func (c *client) InboxFolder() label.Folder {
	return label.FromServer(c.inboxName())
}

// SystemFolder is the label Gmail keeps for role, by its ID. Gmail has no
// archive of its own; feral files under a label called Archive.
func (c *client) SystemFolder(role label.Role) (label.Folder, error) {
	switch role {
	case label.RoleInbox:
		return c.InboxFolder(), nil
	case label.RoleArchive:
		return label.FromServer("Archive"), nil
	case label.RoleDrafts:
		return label.FromServer("DRAFT"), nil
	case label.RoleSent:
		return label.FromServer("SENT"), nil
	case label.RoleSpam:
		return label.FromServer("SPAM"), nil
	case label.RoleTrash:
		return label.FromServer("TRASH"), nil
	}
	return label.Folder{}, label.NoSystemFolder(role)
}
