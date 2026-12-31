package mailclient

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// CheckingMailClient decorates a MailClient with the local label cache and the
// folder-index bookkeeping that has to follow a move.
//
// It embeds MailClient for the calls it has nothing to add to. Unlike
// ReadOnlyMailClient, silence is the safe default here: a method added to the
// interface and not handled below simply reaches the backend uncached, which is
// correct if slower. The one thing to watch is a new *mutating* method that
// ought to invalidate or reindex something -- MoveEmail and MoveToInbox are the
// existing examples -- because that will pass through unnoticed.
type CheckingMailClient struct {
	MailClient

	Delegate MailClient
	AccName  string
	Store    cache.Store
}

// NewCheckingMailClient wires the embedded MailClient and the Delegate to the
// same client. Building the struct literally is a mistake: leaving the embedded
// field nil makes every unhandled method panic on first use.
func NewCheckingMailClient(delegate MailClient, accName string, store cache.Store) *CheckingMailClient {
	return &CheckingMailClient{
		MailClient: delegate,
		Delegate:   delegate,
		AccName:    accName,
		Store:      store,
	}
}

// GetCacheStore returns the store the client was built with, substituting a
// no-op store when it is nil so callers never need a nil check.
func (c *CheckingMailClient) GetCacheStore() cache.Store {
	if c.Store == nil {
		return &cache.NoOpCacheStore{}
	}
	return c.Store
}

// Validate delegates to the backend, but first rejects a received_folder of
// "inbox" -- or repairs it on disk when FixConfig is set and the account is not
// read-only.
func (c *CheckingMailClient) Validate() error {
	if err := c.fixReceivedFolder(); err != nil {
		return err
	}
	return c.Delegate.Validate()
}

// fixReceivedFolder checks if received_folder is incorrectly set to "inbox"
// and auto-fixes it when FixConfig is enabled.
func (c *CheckingMailClient) fixReceivedFolder() error {
	config := c.Config()
	if config == nil {
		return nil
	}
	if !strings.EqualFold(config.ReceivedFolder, "inbox") {
		return nil
	}
	if config.FixConfig {
		// --read-only forbids server mutations and any local write that would
		// record something which did not happen. It does not forbid caching:
		// downloaded bodies, read state and folder indexes are all written
		// normally under --read-only, because they are facts the server
		// reported and are re-derivable by deleting the cache and running
		// again. Without them --read-only could not show a message at all.
		//
		// The config file is the other kind of write. It holds the user's
		// intent rather than an observation, so rewriting it under a flag whose
		// promise is "change nothing" is a change the user did not ask for.
		// This runs from Validate(), so a read-oriented command could reach it.
		if config.ReadOnly {
			slog.Info("[READ-ONLY] Skipped received_folder auto-fix")
			return nil
		}
		resolved, err := cfg_g.Resolve(config)
		if err != nil {
			return fmt.Errorf("failed to resolve account config for fixing: %w", err)
		}
		_, appropriate, ok := cfg_acc.FolderDefaults(resolved.Account.Type)
		if !ok {
			appropriate = "received"
		}
		resolved.Account.ReceivedFolder = appropriate
		if err := cfg_g.SaveConfigFile(resolved.Path, resolved.File); err != nil {
			return fmt.Errorf("failed to save config file after fix: %w", err)
		}
		config.ReceivedFolder = appropriate
		slog.Info("Automatically fixed received_folder in config", slog.String("account", resolved.Account.Name), slog.String("fixed_to", appropriate))
		return nil
	}
	accName := c.AccName
	if accName == "" && config.SelectedAccount != "" {
		accName = string(config.SelectedAccount)
	}
	if accName != "" {
		return fmt.Errorf("received_folder cannot be inbox for account %q; run 'feral config check --fix' to repair it automatically, or edit received_folder in config.json", accName)
	}
	return fmt.Errorf("received_folder cannot be inbox; run 'feral config check --fix' to repair it automatically, or edit received_folder in config.json")
}

// FetchAndDownloadEmails delegates the fetch and clears the folder's cached
// index when the backend reports it empty.
//
// Fetching is not gated on the cache store. It used to be: a store that does
// not write to disk made IsInactive() true and every fetch below returned
// (nil, nil) -- indistinguishable from an empty folder, with no error anywhere.
// A non-selected account got such a store, so reaching one rendered every folder
// empty and reported success. "Do not write to disk" and "do not talk to the
// server" are different instructions, and only the first was ever asked for.
func (c *CheckingMailClient) FetchAndDownloadEmails(folder label.Folder, cacheSubdir string) ([]email.ID, error) {
	ids, err := c.Delegate.FetchAndDownloadEmails(folder, cacheSubdir)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		if config := c.Config(); config != nil {
			if err := folderindex.ReplaceAll(config.AccountCache, folder.String(), nil); err != nil {
				slog.Error("CheckingMailClient.FetchAndDownloadEmails: ReplaceAll failed", slog.String("folder", folder.String()), slog.Any("error", err))
			}
		}
	}
	return ids, nil
}

// FetchLatestAccountEmails delegates to the backend; an account-wide listing
// needs no cache reconciliation.
func (c *CheckingMailClient) FetchLatestAccountEmails(limit int) ([]cfg_acc.MessageFolderRef, error) {
	return c.Delegate.FetchLatestAccountEmails(limit)
}

// LatestInboxIDs delegates to the backend; a listing of IDs changes nothing
// in the cache.
func (c *CheckingMailClient) LatestInboxIDs(ctx context.Context, limit int) ([]email.ID, error) {
	return c.Delegate.LatestInboxIDs(ctx, limit)
}

// InboxMessageBefore delegates to the backend; it reads one message header
// and changes nothing in the cache.
func (c *CheckingMailClient) InboxMessageBefore(ctx context.Context, cutoff time.Time) (InboxEntry, bool, error) {
	return c.Delegate.InboxMessageBefore(ctx, cutoff)
}

// ConversationCandidates and RecentWith reach the backend through the
// embedded MailClient, like SearchEmails: asking the server for thread
// candidates changes nothing in the cache (the caller prefetches the
// bodies, through the accessor below).

// CheckAndApplyRules delegates unchanged; the decorator adds no cache
// reconciliation for the rules a backend applies.
func (c *CheckingMailClient) CheckAndApplyRules(messageIDs []email.ID, source label.Folder, cacheSubdir string) ([]email.ID, error) {
	kept, err := c.Delegate.CheckAndApplyRules(messageIDs, source, cacheSubdir)
	if err == nil {
		c.unlistRuled(messageIDs, kept, source)
	}
	return kept, err
}

// unlistRuled takes the messages the rules filed elsewhere off source's index,
// which went on listing them there. Where each went only its rule knows; that
// folder lists them when it is next opened.
func (c *CheckingMailClient) unlistRuled(asked, kept []email.ID, source label.Folder) {
	cfg := c.reindexConfig()
	if cfg == nil || slices.ContainsFunc(cfg.Rules, func(r cfg_acc.Rule) bool { return strings.EqualFold(r.Label, source.String()) }) {
		return
	}
	left := make(map[email.ID]bool, len(kept))
	for _, id := range kept {
		left[id] = true
	}
	filed := slices.DeleteFunc(slices.Clone(asked), func(id email.ID) bool { return left[id] })
	if len(filed) == 0 {
		return
	}
	if err := folderindex.RemoveBatch(cfg.AccountCache, source.String(), filed); err != nil {
		slog.Warn("cache reindex after rules failed", slog.Int("count", len(filed)), slog.Any("error", err))
	}
}

// SetFlagged delegates the flag change, then records it in the cache
// index for exactly the IDs the server accepted -- all of them on
// success, the ones a PartialMoveError does not name after a partial
// failure, and none after any other failure. Recording a flag the
// server refused would show a star that is not there.
//
// The cache write goes through reindexConfig, the gate every
// reconciliation shares: under --read-only the delegate (the read-only
// decorator, inside this one) refused the change, so AcceptedIDs is
// already empty, and the gate keeps a hand-built stack honest too.
func (c *CheckingMailClient) SetFlagged(messageIDs []email.ID, flagged bool) error {
	messageIDs = email.DedupeIDs(messageIDs)
	err := c.Delegate.SetFlagged(messageIDs, flagged)
	accepted := AcceptedIDs(messageIDs, err)
	if len(accepted) == 0 {
		return err
	}
	cfg := c.reindexConfig()
	if cfg == nil {
		return err
	}
	byID := make(map[email.ID]bool, len(accepted))
	for _, id := range accepted {
		byID[id] = flagged
	}
	if cerr := msg.SetFlaggedBatch(cfg.AccountCache, byID); cerr != nil {
		slog.Warn("cache flag update after server accepted a flag change failed",
			slog.Int("count", len(accepted)), slog.Bool("flagged", flagged), slog.Any("error", cerr))
	}
	return err
}

// MoveToInbox delegates the move, then reconciles the local folder index,
// including for messages the backend moved before it failed.
func (c *CheckingMailClient) MoveToInbox(messageIDs []email.ID, source label.Folder) error {
	messageIDs = email.DedupeIDs(messageIDs)
	dest := c.Delegate.InboxFolder()
	if err := c.Delegate.MoveToInbox(messageIDs, source); err != nil {
		c.reindexMoved(movedDespite(messageIDs, err), source, dest)
		return err
	}
	c.reindexMoved(messageIDs, source, dest)
	return nil
}

// MoveEmail reconciles whatever moved, including when the batch partly failed.
//
// A backend that can say which messages it refused returns a
// *PartialMoveError, and the rest are on the server's new side of the move: not
// reconciling them leaves them listed in a folder they have left. The error is
// still returned -- the operation did not fully succeed -- but the cache now
// describes what the server actually did.
func (c *CheckingMailClient) MoveEmail(messageIDs []email.ID, source, dest label.Folder) error {
	messageIDs = email.DedupeIDs(messageIDs)
	if err := c.Delegate.MoveEmail(messageIDs, source, dest); err != nil {
		c.reindexMoved(movedDespite(messageIDs, err), source, dest)
		return err
	}
	c.reindexMoved(messageIDs, source, dest)
	return nil
}

// DeleteMessages deletes on the server and then drops the messages from every
// folder's index, so no listing keeps offering what is gone. A delete is
// permanent on every backend -- Gmail's batchDelete and JMAP's destroy remove
// the message from all its labels and mailboxes -- and dropping it from the
// named folder alone left it listed under every other label it had.
func (c *CheckingMailClient) DeleteMessages(messageIDs []email.ID, folder label.Folder) error {
	messageIDs = email.DedupeIDs(messageIDs)
	return c.reconcileDeletion(messageIDs, c.Delegate.DeleteMessages(messageIDs, folder))
}
func (c *CheckingMailClient) reconcileDeletion(messageIDs []email.ID, err error) error {
	var deleted []email.ID
	if err != nil {
		deleted = movedDespite(messageIDs, err)
	} else {
		deleted = messageIDs
	}
	cfg := c.Config()
	if len(deleted) > 0 && cfg != nil && !cfg.AccountCache.IsZero() && !cfg.ReadOnly && !Refuses(c.Delegate) {
		if rmErr := folderindex.PurgeIDs(cfg.AccountCache, deleted); rmErr != nil {
			slog.Warn("cache reindex after delete failed", slog.Int("count", len(deleted)), slog.Any("error", rmErr))
		}
	}
	return err
}

// CopyEmail reconciles copied messages into the destination folder index,
// unless the backend's copies have IDs of their own (CopyIndexer).
func (c *CheckingMailClient) CopyEmail(messageIDs []email.ID, source, dest label.Folder) error {
	messageIDs = email.DedupeIDs(messageIDs)
	if IndexesCopies(c.Delegate) {
		return c.Delegate.CopyEmail(messageIDs, source, dest)
	}
	if err := c.Delegate.CopyEmail(messageIDs, source, dest); err != nil {
		c.reindexCopied(movedDespite(messageIDs, err), dest)
		return err
	}
	c.reindexCopied(messageIDs, dest)
	return nil
}

// ReportSpam delegates, then reindexes what moved from source to the spam
// folder, including the part of a batch the server accepted when another
// message was refused. Outlook's ReportSpam calls its own MoveEmail
// internally, inside the backend where this decorator cannot see it; that
// is fine once the decorator reindexes here.
func (c *CheckingMailClient) ReportSpam(messageIDs []email.ID, source label.Folder) error {
	messageIDs = email.DedupeIDs(messageIDs)
	dest, err := c.SystemFolder(label.RoleSpam)
	if err != nil {
		return err
	}
	if err := c.Delegate.ReportSpam(messageIDs, source); err != nil {
		c.reindexMoved(movedDespite(messageIDs, err), source, dest)
		return err
	}
	c.reindexMoved(messageIDs, source, dest)
	return nil
}

// MoveAllSpam moves the whole spam folder to dest on the server. It never
// lists a folder: listing Spam (and downloading its bodies) just to empty
// it, or again after a failure, costs thousands of requests on a large
// folder for messages about to leave it. It reads only the spam index
// before the call; on success it moves those IDs to the destination index,
// and on error only the IDs a PartialMoveError names as moved. It then
// forgets the spam index -- and, on error, the destination index too, since
// some unknown part may have arrived there -- so the next open of either
// folder lists it afresh. When IDs change on move, the old IDs name nothing
// at the destination, so they are dropped from Spam and the destination is
// forgotten on success as well rather than listed to learn the new IDs.
//
// A message the server held in Spam that the spam index did not know is not
// reconciled: it may be missing from the destination index, or stay listed
// in another folder's index, until that folder is next listed.
func (c *CheckingMailClient) MoveAllSpam(dest label.Folder) error {
	spam, err := c.SystemFolder(label.RoleSpam)
	if err != nil {
		return err
	}
	before := c.indexedIDs(spam)
	err = c.Delegate.MoveAllSpam(dest)
	cfg := c.reindexConfig()
	if cfg == nil {
		return err
	}
	moved := before
	if err != nil {
		moved = movedDespite(before, err)
	}
	idsChangeOnMove := c.Capabilities().IDsChangeOnMove
	if idsChangeOnMove {
		c.removeFromIndex(cfg, spam, moved)
	} else {
		c.reindexMoved(moved, spam, dest)
	}
	forgetFolderIndex(cfg, spam)
	if dest != spam && (err != nil || idsChangeOnMove) {
		forgetFolderIndex(cfg, dest)
	}
	return err
}

// DeleteAllSpam permanently deletes the spam folder's contents on the
// server. Like MoveAllSpam it never lists a folder: it reads only the spam
// index before the call, purges those IDs from every folder index on
// success (or only the IDs a PartialMoveError names as deleted on error),
// then forgets the spam index so its next open lists it afresh.
//
// A message the server held in Spam that the spam index did not know is not
// purged: it may stay listed in another folder's index until that folder is
// next listed.
func (c *CheckingMailClient) DeleteAllSpam() error {
	spam, err := c.SystemFolder(label.RoleSpam)
	if err != nil {
		return err
	}
	before := c.indexedIDs(spam)
	err = c.Delegate.DeleteAllSpam()
	cfg := c.reindexConfig()
	if cfg == nil {
		return err
	}
	deleted := before
	if err != nil {
		deleted = movedDespite(before, err)
	}
	c.purgeFromIndexes(cfg, deleted)
	forgetFolderIndex(cfg, spam)
	return err
}

// removeFromIndex drops ids from folder's index, logging a failure rather
// than failing the operation that already happened on the server.
func (c *CheckingMailClient) removeFromIndex(cfg *cfg_g.Config, folder label.Folder, ids []email.ID) {
	if len(ids) == 0 {
		return
	}
	if err := folderindex.RemoveBatch(cfg.AccountCache, folder.String(), ids); err != nil {
		slog.Warn("cache reindex after bulk spam move failed",
			slog.Int("count", len(ids)), slog.String("from", folder.String()), slog.Any("error", err))
	}
}

// purgeFromIndexes drops ids from every folder index, logging a failure
// rather than failing the operation that already happened on the server.
func (c *CheckingMailClient) purgeFromIndexes(cfg *cfg_g.Config, ids []email.ID) {
	if len(ids) == 0 {
		return
	}
	if err := folderindex.PurgeIDs(cfg.AccountCache, ids); err != nil {
		slog.Warn("cache purge after spam delete failed", slog.Int("count", len(ids)), slog.Any("error", err))
	}
}

// forgetFolderIndex drops folder's index after a bulk spam operation, so
// its next open lists it afresh instead of trusting an index the operation
// has just emptied (or partly emptied) without listing. Logging a failure
// rather than failing the operation that already happened on the server.
func forgetFolderIndex(cfg *cfg_g.Config, folder label.Folder) {
	if err := folderindex.Forget(cfg.AccountCache, folder.String()); err != nil {
		slog.Warn("forgetting folder index after bulk spam operation",
			slog.String("folder", folder.String()), slog.Any("error", err))
	}
}

// reindexConfig is the gate every cache reconciliation shares: a config
// with a cache to write, neither read-only nor a dry run, over a delegate
// that does not refuse changes. The read-only decorator sits *inside* this
// one, so under --read-only (or a read-only account such as OpenMbox) the
// delegate returned nil having changed nothing on the server; reconciling
// would record a change that never happened. Nil means do not reindex.
func (c *CheckingMailClient) reindexConfig() *cfg_g.Config {
	cfg := c.Config()
	if cfg == nil || cfg.AccountCache.IsZero() || cfg.ReadOnly || Refuses(c.Delegate) {
		return nil
	}
	return cfg
}

func (c *CheckingMailClient) reindexCopied(messageIDs []email.ID, to label.Folder) {
	if len(messageIDs) == 0 {
		return
	}
	cfg := c.reindexConfig()
	if cfg == nil {
		return
	}
	if err := folderindex.AppendBatch(cfg.AccountCache, to.String(), messageIDs); err != nil {
		slog.Warn("cache reindex after copy failed",
			slog.Int("count", len(messageIDs)), slog.String("to", to.String()), slog.Any("error", err))
	}
}

// reindexMoved brings the local folder index in line with a move that the
// server has already accepted. A message's spam evidence and the user's
// override belong to the message, not the folder, so a move leaves both alone.
//
// This lives here, in the decorator that owns the Store, because it was
// previously open-coded at eight call sites in five different shapes -- and
// cli/splice.go omitted it entirely, leaving the index listing messages that
// had been moved away.
//
// Cache maintenance never fails the operation: the server move already
// happened, so reporting failure would misdescribe what occurred.
func (c *CheckingMailClient) reindexMoved(messageIDs []email.ID, from, to label.Folder) {
	if from == to || len(messageIDs) == 0 {
		return
	}
	cfg := c.reindexConfig()
	if cfg == nil {
		return
	}
	if c.Capabilities().IDsChangeOnMove {
		// The server renamed these messages in the move, so the old IDs
		// name nothing anywhere: drop them from the source and never add
		// them to the destination. The destination's new IDs are the
		// server's to tell, so forget its index rather than listing (and
		// downloading) the whole folder on every move; it lists afresh
		// when next opened.
		if err := folderindex.RemoveBatch(cfg.AccountCache, from.String(), messageIDs); err != nil {
			slog.Warn("cache reindex after move failed",
				slog.Int("count", len(messageIDs)), slog.String("from", from.String()), slog.Any("error", err))
		}
		if err := folderindex.Forget(cfg.AccountCache, to.String()); err != nil {
			slog.Warn("cache reindex after move failed",
				slog.Int("count", len(messageIDs)), slog.String("to", to.String()), slog.Any("error", err))
		}
		return
	}
	if err := folderindex.MoveBatch(cfg.AccountCache, messageIDs, from.String(), to.String()); err != nil {
		slog.Warn("cache reindex after move failed",
			slog.Int("count", len(messageIDs)), slog.String("from", from.String()),
			slog.String("to", to.String()), slog.Any("error", err))
	}
}

// indexedIDs is folder's index as it stands, or nil when there is none or
// no cache to read it from.
func (c *CheckingMailClient) indexedIDs(folder label.Folder) []email.ID {
	cfg := c.Config()
	if cfg == nil || cfg.AccountCache.IsZero() {
		return nil
	}
	ids, err := folderindex.IDs(cfg.AccountCache, folder.String())
	if err != nil {
		return nil
	}
	return ids
}

// EnsureLabelExists is likewise ungated. Skipping it for a non-selected account
// meant the TUI's compose flow uploaded a draft to a "Drafts" folder it had just
// decided not to create. Under --read-only the ReadOnlyMailClient, which sits
// inside this decorator, still simulates it.
func (c *CheckingMailClient) EnsureLabelExists(name label.Folder) error {
	return c.forgetLabelsAfter(c.Delegate.EnsureLabelExists(name))
}

// RenameLabel renames and forgets the cached listing. Every folder change
// (create, rename, delete, repair) drops it: kept for up to a day, it made
// `label create X` then `label rm %X` answer "no label matches", the lookup
// reading a listing taken before X existed.
//
// On success it also forgets the old folder's index (and its children's)
// and records the old index's IDs under the new name, so the new name lists
// what the server holds there without waiting for a fresh listing. A failed
// or read-only (simulated) rename changes no index, and a case-only rename
// shares one index file with the old spelling, so it is left intact.
func (c *CheckingMailClient) RenameLabel(oldName, newName label.Folder) error {
	return c.changeName(oldName, newName, c.Delegate.RenameLabel)
}

// LabelMerger explicitly opts into combining user labels on supporting accounts.
type LabelMerger interface {
	MergeLabel(oldName, newName label.Folder) error
}

// MergeLabel combines labels only on a writable backend that supports it.
func (c *CheckingMailClient) MergeLabel(oldName, newName label.Folder) error {
	if Refuses(c) {
		return ErrReadOnlyOperationBlocked
	}
	d, ok := c.Delegate.(LabelMerger)
	if !ok {
		return fmt.Errorf("this account cannot merge labels")
	}
	return c.changeName(oldName, newName, d.MergeLabel)
}

func (c *CheckingMailClient) changeName(oldName, newName label.Folder, change func(label.Folder, label.Folder) error) error {
	sameIndex := folderindex.SameFolder(oldName.String(), newName.String())
	if c.BackendType() == "jmap" {
		sameIndex = oldName == newName
	}
	cfg := c.reindexConfig()
	var oldIDs []email.ID
	if cfg != nil && !sameIndex {
		oldIDs = c.indexedIDs(oldName)
	}
	err := change(oldName, newName)
	if err == nil && cfg != nil && !sameIndex {
		c.forgetRenamedIndex(cfg, oldName, newName, oldIDs)
	}
	return c.forgetLabelsAfter(err)
}

// forgetRenamedIndex drops oldName's index after a successful rename and
// records oldIDs under newName.
func (c *CheckingMailClient) forgetRenamedIndex(cfg *cfg_g.Config, oldName, newName label.Folder, oldIDs []email.ID) {
	if err := folderindex.Forget(cfg.AccountCache, oldName.String()); err != nil {
		slog.Warn("forgetting renamed folder index failed", slog.String("folder", oldName.String()), slog.Any("error", err))
		return
	}
	if len(oldIDs) == 0 {
		return
	}
	if err := folderindex.AppendBatch(cfg.AccountCache, newName.String(), oldIDs); err != nil {
		slog.Warn("indexing renamed folder failed", slog.String("folder", newName.String()), slog.Any("error", err))
	}
}

// DeleteLabel deletes and forgets the cached listing; see RenameLabel. On
// success it also forgets the deleted folder's index (and its children's):
// the server holds no such folder, so no index may list messages under it,
// while the same messages under their other folders stay listed there. A
// failed or read-only delete leaves every index intact.
func (c *CheckingMailClient) DeleteLabel(name label.Folder) error {
	err := c.Delegate.DeleteLabel(name)
	if err == nil {
		if cfg := c.reindexConfig(); cfg != nil {
			if ferr := folderindex.Forget(cfg.AccountCache, name.String()); ferr != nil {
				slog.Warn("forgetting deleted folder index failed", slog.String("folder", name.String()), slog.Any("error", ferr))
			}
		}
	}
	return c.forgetLabelsAfter(err)
}

// FixLabels repairs and forgets the cached listing; see RenameLabel.
func (c *CheckingMailClient) FixLabels() error {
	return c.forgetLabelsAfter(c.Delegate.FixLabels())
}

// forgetLabelsAfter drops the cached listing after a folder change, whether or
// not it succeeded: a failure part-way may still have changed the tree. The
// change's own error wins over a failure to forget.
func (c *CheckingMailClient) forgetLabelsAfter(changeErr error) error {
	if err := c.GetCacheStore().ForgetLabelItems(); err != nil {
		slog.Warn("forgetting the cached label listing", slog.String("accName", c.AccName), slog.Any("error", err))
	}
	return changeErr
}

const maxLabelCacheAge = 24 * time.Hour

// GetLabelItems delegates, caches a successful listing, and on failure falls
// back to the cached listing when it is younger than 24 hours.
func (c *CheckingMailClient) GetLabelItems() ([]cfg_acc.Item, error) {
	items, err := c.Delegate.GetLabelItems()
	if err == nil {
		slog.Info("GetLabelItems saving cache",
			slog.String("accName", c.AccName),
			slog.Int("items", len(items)))
		if saveErr := c.GetCacheStore().SaveLabelItems(items); saveErr != nil {
			slog.Warn("GetLabelItems: failed to persist cache fallback",
				slog.String("accName", c.AccName), slog.Any("error", saveErr))
		}
		return items, nil
	}

	slog.Warn("GetLabelItems: server fetch failed, checking cache", slog.Any("error", err))

	if age, ageErr := c.GetCacheStore().CachedLabelItemsAge(); ageErr == nil {
		if age > maxLabelCacheAge {
			slog.Warn("GetLabelItems: cache too old, not using fallback", slog.Duration("age", age))
			return nil, fmt.Errorf("label fetch failed and cache is %v old (max %v): %w", age, maxLabelCacheAge, err)
		}
		slog.Info("GetLabelItems: using cached data", slog.Duration("age", age))
	}

	if cachedItems, errRead := c.GetCacheStore().GetLabelItems(); errRead == nil {
		slog.Warn("GetLabelItems: using cached data (server fetch failed)", slog.Any("error", err))
		return cachedItems, nil
	}

	return nil, err
}

// GetMatchingLabels answers from the local cache when it is fresh and holds a
// match, and otherwise asks the backend. A stale cache, or one that predates a
// label just created, would report "no such label"; the backend also owns the
// well-known-name fallbacks (inbox, sent, ...) the cache cannot reproduce.
func (c *CheckingMailClient) GetMatchingLabels(prefix string) ([]string, error) {
	store := c.GetCacheStore()
	if age, err := store.CachedLabelItemsAge(); err == nil && age <= maxLabelCacheAge {
		if matched := matchCachedLabels(store, prefix); len(matched) > 0 {
			return matched, nil
		}
	}
	return c.Delegate.GetMatchingLabels(prefix)
}

// matchCachedLabels lists the cached label names starting with prefix, sorted
// like the backends' answers.
func matchCachedLabels(store cache.Store, prefix string) []string {
	items, err := store.GetLabelItems()
	if err != nil {
		return nil
	}
	var matched []string
	prefixLower := strings.ToLower(prefix)
	for _, item := range items {
		name := item.FullName
		if name == "" {
			name = item.Name
		}
		if strings.HasPrefix(strings.ToLower(name), prefixLower) {
			matched = append(matched, name)
		}
	}
	sort.Strings(matched)
	return matched
}

// BackendType reports the wrapped client's backend type -- "gmail", "jmap",
// "outlook" or "mbox".
func (c *CheckingMailClient) BackendType() string { return c.Delegate.BackendType() }

// Capabilities reports the wrapped client's declared capabilities, through
// the read-only decorator when there is one.
func (c *CheckingMailClient) Capabilities() Capabilities { return c.Delegate.Capabilities() }

// The message accessors delegate: the backend owns the store, so there is one
// cache layer rather than one per decorator.
