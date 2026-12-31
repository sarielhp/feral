package mbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

type client struct {
	acc      cfg_acc.AccountConfig
	localCfg *cfg_g.Config
	mboxPath string
	dispName string
}

// NewClient returns a MailClient backed by the mbox file at mboxPath, using acc
// for account metadata and localCfg for cache and display settings.
func NewClient(acc cfg_acc.AccountConfig, localCfg *cfg_g.Config, mboxPath string) mailclient.MailClient {
	disp := acc.DisplayName
	if disp == "" {
		disp = acc.Name
	}
	return &client{
		acc:      acc,
		localCfg: localCfg,
		mboxPath: mboxPath,
		dispName: disp,
	}
}

func (c *client) Validate() error {
	fi, err := os.Stat(c.mboxPath)
	if err != nil {
		return fmt.Errorf("cannot access mbox %q: %w", c.mboxPath, err)
	}
	if fi.IsDir() {
		return fmt.Errorf("%q is a directory, not an mbox file", c.mboxPath)
	}
	return nil
}

func (c *client) BackendType() string {
	return "mbox"
}

// Capabilities declares the file's shape: one folder, which nothing can
// move between, and removal is deleting the message from the file (one
// verified rewrite) rather than moving it to a trash folder the file does
// not have.
func (c *client) Capabilities() mailclient.Capabilities {
	return mailclient.Capabilities{SingleFolder: true, RemoveByDelete: true}
}

func (c *client) Config() *cfg_g.Config {
	return c.localCfg
}

func (c *client) inboxName() string {
	return "INBOX"
}

func (c *client) GetMatchingLabels(prefix string) ([]string, error) {
	if prefix == "" || strings.HasPrefix(strings.ToLower(c.inboxName()), strings.ToLower(prefix)) {
		return []string{c.inboxName()}, nil
	}
	return nil, nil
}

// GetLabelItems is the one INBOX, counted: every message the file holds, and
// as unread those the local read state -- an mbox file keeps none of its own --
// does not mark read. It reads the file through the cache first, as listing a
// server's folders asks the server: the TUI lists folders as it opens, before
// the inbox is loaded, so counting only what was already cached showed INBOX
// (0) beside a header counting 30 unread. An unchanged file costs a stat. A
// file it cannot read leaves the counts out rather than failing the listing
// they decorate; opening the folder reports why.
func (c *client) GetLabelItems() ([]cfg_acc.Item, error) {
	// IsLabel: a folder that holds messages, so the tree keeps its own total.
	inbox := cfg_acc.Item{Name: "INBOX", FullName: "INBOX", IsLabel: true}
	ids, err := IngestMbox(c.mboxPath, c.localCfg.AccountCache, c.dispName)
	if err != nil {
		return []cfg_acc.Item{inbox}, nil
	}
	read := cache.LoadReadState(c.localCfg.AccountCache)
	inbox.MessagesTotal = int64(len(ids))
	for _, id := range ids {
		if !read[id] {
			inbox.MessagesUnread++
		}
	}
	return []cfg_acc.Item{inbox}, nil
}

func (c *client) FetchAndDownloadEmails(_ label.Folder, _ string) ([]email.ID, error) {
	return IngestMbox(c.mboxPath, c.localCfg.AccountCache, c.dispName)
}

func (c *client) latestInboxIDs(limit int) ([]email.ID, error) {
	ids, err := IngestMbox(c.mboxPath, c.localCfg.AccountCache, c.dispName)
	if err != nil {
		return nil, err
	}
	// Mbox files store oldest messages first; newest-first means reversing from the tail.
	n := len(ids)
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]email.ID, n)
	for i := range n {
		out[i] = ids[len(ids)-1-i]
	}
	return out, nil
}

func (c *client) FetchLatestAccountEmails(limit int) ([]cfg_acc.MessageFolderRef, error) {
	ids, err := c.latestInboxIDs(limit)
	if err != nil {
		return nil, err
	}
	refs := make([]cfg_acc.MessageFolderRef, len(ids))
	for i, id := range ids {
		refs[i] = cfg_acc.MessageFolderRef{MessageID: id, Folder: "INBOX"}
	}
	return refs, nil
}

// LatestInboxIDs is the INBOX index, newest first.
func (c *client) LatestInboxIDs(ctx context.Context, limit int) ([]email.ID, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.latestInboxIDs(limit)
}

func (c *client) GetRawMessageContext(ctx context.Context, msgID email.ID) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return msg.Read(c.localCfg.AccountCache, msgID)
}

func (c *client) GetRawMessage(msgID email.ID) ([]byte, error) {
	return c.GetRawMessageContext(context.Background(), msgID)
}

// batchFetch retrieves each ID with fetch, returning the results in input order
// and joining every per-ID error. A cancelled context returns what was fetched
// so far with the cancellation.
func batchFetch[T any](ctx context.Context, msgIDs []email.ID, fetch func(context.Context, email.ID) (T, error)) ([]T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result := make([]T, len(msgIDs))
	var errs []error
	for i, id := range msgIDs {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		value, err := fetch(ctx, id)
		if err != nil {
			errs = append(errs, fmt.Errorf("id %s: %w", id, err))
			continue
		}
		result[i] = value
	}
	return result, errors.Join(errs...)
}

func (c *client) GetRawMessagesBatchContext(ctx context.Context, msgIDs []email.ID) ([][]byte, error) {
	return batchFetch(ctx, msgIDs, c.GetRawMessageContext)
}

func (c *client) GetRawMessagesBatch(msgIDs []email.ID) ([][]byte, error) {
	return c.GetRawMessagesBatchContext(context.Background(), msgIDs)
}

func (c *client) GetMessageSummaryContext(ctx context.Context, msgID email.ID) (*email.Email, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return msg.CachedEmail(c.localCfg.AccountCache, msgID)
}

func (c *client) GetMessageSummary(msgID email.ID) (*email.Email, error) {
	return c.GetMessageSummaryContext(context.Background(), msgID)
}

func (c *client) GetMessageSummariesBatchContext(ctx context.Context, msgIDs []email.ID) ([]*email.Email, error) {
	return batchFetch(ctx, msgIDs, c.GetMessageSummaryContext)
}

func (c *client) GetMessageSummariesBatch(msgIDs []email.ID) ([]*email.Email, error) {
	return c.GetMessageSummariesBatchContext(context.Background(), msgIDs)
}

func (c *client) PrefetchMessagesContext(ctx context.Context, _ []email.ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func (c *client) PrefetchMessages(_ []email.ID) error {
	return nil
}

// SearchEmails matches query, case-insensitively, against each message's
// subject, sender and decoded body text. The body goes through the same
// extractor the viewer uses, so a base64 or quoted-printable body matches on
// what it says rather than on its encoding.
func (c *client) SearchEmails(query string, limit int) ([]email.ID, error) {
	ids, err := IngestMbox(c.mboxPath, c.localCfg.AccountCache, c.dispName)
	if err != nil {
		return nil, err
	}
	// The file holds the oldest message first and the interface promises the
	// newest match first, so the walk starts at the tail: walking from the
	// head returned the oldest matches, and a limit kept the oldest.
	qLower := strings.ToLower(query)
	var matches []email.ID
	for i := len(ids) - 1; i >= 0; i-- {
		if query != "" && !c.messageMatches(ids[i], qLower) {
			continue
		}
		matches = append(matches, ids[i])
		if limit > 0 && len(matches) >= limit {
			break
		}
	}
	return matches, nil
}

// messageMatches reports whether the cached message id contains qLower in its
// subject, sender or body.
func (c *client) messageMatches(id email.ID, qLower string) bool {
	em, err := msg.CachedEmail(c.localCfg.AccountCache, id)
	if err != nil {
		return false
	}
	for _, field := range []string{em.Subject, em.FromEmail, em.FromRaw} {
		if strings.Contains(strings.ToLower(field), qLower) {
			return true
		}
	}
	raw, err := msg.Read(c.localCfg.AccountCache, id)
	if err != nil {
		return false
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	body, err := email.ExtractPlainBodyText(parsed)
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(body), qLower)
}

// LabelWriter stubs
func (c *client) RenameLabel(_ label.Folder, _ label.Folder) error {
	return mailclient.ErrReadOnlyOperationBlocked
}

func (c *client) FixLabels() error {
	return nil
}

func (c *client) DeleteLabel(_ label.Folder) error {
	return mailclient.ErrReadOnlyOperationBlocked
}

func (c *client) EnsureLabelExists(_ label.Folder) error {
	return nil
}

// EmailWriter stubs
func (c *client) MoveEmail(_ []email.ID, _ label.Folder, _ label.Folder) error {
	return mailclient.ErrReadOnlyOperationBlocked
}

func (c *client) CopyEmail(_ []email.ID, _ label.Folder, _ label.Folder) error {
	return mailclient.ErrReadOnlyOperationBlocked
}

func (c *client) MarkAsRead(_ []email.ID) error {
	return nil
}

// MarkAsUnread is a no-op: an mbox file keeps no server-side read state, so the
// local read cache is the only record.
func (c *client) MarkAsUnread(_ []email.ID) error {
	return nil
}

// SetFlagged is not supported: an mbox file has no flags to set, and
// unlike read state there is no local-only record a flag could honestly
// be -- the flag is a server fact every other backend stores there.
func (c *client) SetFlagged(_ []email.ID, _ bool) error {
	return fmt.Errorf("mbox: flagging messages is not supported: %w", errors.ErrUnsupported)
}

func (c *client) MoveToInbox(_ []email.ID, _ label.Folder) error {
	return mailclient.ErrReadOnlyOperationBlocked
}

func (c *client) UploadRawEmail(_ []byte, _ label.Folder) (email.ID, error) {
	return "", mailclient.ErrReadOnlyOperationBlocked
}

// DeleteMessages removes messages from the mbox file itself, in one rewrite
// under the locks mail delivery honors (see rewrite.go). An account is
// read-only unless its config says otherwise, and the read-only decorator
// stops this call before it gets here. A single .eml file is not rewritten.
func (c *client) DeleteMessages(ids []email.ID, folder label.Folder) error {
	return c.deleteMessages(ids, folder, nil)
}

func (c *client) DeleteVerified(ids []email.ID, folder label.Folder, hashes map[email.ID]string) error {
	if len(hashes) == 0 {
		return fmt.Errorf("no upload digests for mbox removal")
	}
	return c.deleteMessages(ids, folder, hashes)
}

func (c *client) deleteMessages(ids []email.ID, folder label.Folder, hashes map[email.ID]string) error {
	if len(ids) == 0 {
		return nil
	}
	if isEmlPath(c.mboxPath) {
		return fmt.Errorf("%s is a single message, not an mbox: %w", c.mboxPath, errors.ErrUnsupported)
	}
	if !strings.EqualFold(folder.String(), c.inboxName()) {
		return fmt.Errorf("mbox %s has no folder %q, only %s", c.mboxPath, folder, c.inboxName())
	}
	return rewriteVerified(c.mboxPath, c.localCfg.AccountCache, ids, hashes)
}

// SpamManager stubs
func (c *client) ReportSpam(_ []email.ID, _ label.Folder) error {
	return mailclient.ErrReadOnlyOperationBlocked
}

func (c *client) MoveAllSpam(_ label.Folder) error {
	return mailclient.ErrReadOnlyOperationBlocked
}

func (c *client) DeleteAllSpam() error {
	return mailclient.ErrReadOnlyOperationBlocked
}

func (c *client) ShowPoliticalSpam(_ bool) error {
	return nil
}

func (c *client) LearnSpam() error {
	return nil
}

// RuleManager stubs
func (c *client) CheckAndApplyRules(ids []email.ID, _ label.Folder, _ string) ([]email.ID, error) {
	// No rules apply on an mbox: every ID remains in the folder, as the
	// read-only decorator reports its input unchanged.
	return ids, nil
}

func (c *client) ExportRules() error {
	return nil
}

func (c *client) GetFilters() (mailclient.FilterListing, error) {
	return mailclient.FilterListing{Title: "Mbox (Local Archive)"}, nil
}

func (c *client) DeleteFilter(_ string) error {
	return fmt.Errorf("mbox archives do not support server-side filters")
}

func (c *client) RewriteRuleLabelCasing(label string) string {
	return label
}

// SendEmail stub
func (c *client) SendEmail(_ []byte) error {
	return mailclient.ErrReadOnlyOperationBlocked
}

// InboxFolder is the account's inbox, as the server names it.
func (c *client) InboxFolder() label.Folder {
	return label.FromServer(c.inboxName())
}

// InboxMessageBefore is unsupported: an mbox view has no arrival times and
// nothing empties its inbox.
func (c *client) InboxMessageBefore(context.Context, time.Time) (mailclient.InboxEntry, bool, error) {
	return mailclient.InboxEntry{}, false, fmt.Errorf("mbox: inbox age: %w", errors.ErrUnsupported)
}

// ConversationCandidates has no server to ask: an mbox account's cache is
// the whole file, so there are no candidates beyond it and no error --
// the caller builds the conversation from the cache alone.
func (c *client) ConversationCandidates(ctx context.Context, _ email.ID) ([]cfg_acc.MessageFolderRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}

// RecentWith likewise: the cache is the whole file. See
// ConversationCandidates.
func (c *client) RecentWith(ctx context.Context, _ string, _ []string, _ time.Time, _ int) ([]cfg_acc.MessageFolderRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}

// SystemFolder is the inbox, the one folder an mbox account has.
func (c *client) SystemFolder(role label.Role) (label.Folder, error) {
	if role == label.RoleInbox {
		return c.InboxFolder(), nil
	}
	return label.Folder{}, label.NoSystemFolder(role)
}
