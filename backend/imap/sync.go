package imap

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// mintEntries turns metadata fetched under one selection into entries
// carrying minted IDs.
func mintEntries(folder string, uidValidity uint32, metas []messageMeta) ([]latestEntry, error) {
	entries := make([]latestEntry, 0, len(metas))
	for _, meta := range metas {
		id, err := mintID(folder, uidValidity, meta.uid)
		if err != nil {
			return nil, err
		}
		entries = append(entries, latestEntry{id: id, folder: folder, uid: meta.uid, internal: meta.internal, seen: meta.seen})
	}
	return entries, nil
}

// folderMetas examines folder and fetches metadata for every message
// in it, under the selection's UIDVALIDITY.
func folderMetas(conn *imapclient.Client, folder string) ([]messageMeta, uint32, error) {
	data, err := selectFolder(conn, folder)
	if err != nil {
		return nil, 0, err
	}
	uids, err := uidSearch(conn, &goimap.SearchCriteria{})
	if err != nil {
		return nil, 0, err
	}
	metas, err := fetchMeta(conn, uids, false)
	if err != nil {
		return nil, 0, err
	}
	return metas, data.UIDValidity, nil
}

// FetchAndDownloadEmails syncs one folder: metadata for the whole
// folder (newest first, bounded by the configured limit), the server's
// \Seen flags as read state, bodies through the read-through store,
// and the folder index replaced -- but only once the listing succeeded,
// so a failed sync keeps the index it had.
func (c *client) FetchAndDownloadEmails(folder label.Folder, _ string) ([]email.ID, error) {
	folderName := folder.String()
	var metas []messageMeta
	var validity uint32
	err := c.locked(context.Background(), func(_ context.Context, conn *imapclient.Client) error {
		var err error
		metas, validity, err = folderMetas(conn, folderName)
		return err
	})
	if err != nil {
		return nil, err
	}

	entries, err := mintEntries(folderName, validity, metas)
	if err != nil {
		return nil, err
	}
	sortNewestFirst(entries)
	if limit := c.folderLimit(); len(entries) > limit {
		entries = entries[:limit]
	}

	cacheDir := c.cacheDir()
	if len(entries) == 0 {
		if err := folderindex.ReplaceAll(cacheDir, folderName, nil); err != nil {
			return nil, err
		}
		return nil, nil
	}

	if !cacheDir.IsZero() {
		if err := cache.UpdateReadState(cacheDir, func(state map[email.ID]bool) {
			for _, entry := range entries {
				state[entry.id] = entry.seen
			}
		}); err != nil {
			return nil, fmt.Errorf("sync read state for %q: %w", folderName, err)
		}
	}

	ids := entriesToIDs(entries)
	if err := c.newMessageStore().Prefetch(ids); err != nil {
		slog.Warn("some messages in folder could not be downloaded",
			slog.String("folder", folderName), slog.Any("error", err))
	}
	if err := folderindex.ReplaceAll(cacheDir, folderName, ids); err != nil {
		slog.Error("failed to save folder index", slog.String("folder", folderName), slog.Any("error", err))
	}
	return ids, nil
}

// LatestInboxIDs is one UID SEARCH of the inbox: IDs only, newest
// first by UID (arrival order), truncated to limit when it is positive.
func (c *client) LatestInboxIDs(ctx context.Context, limit int) ([]email.ID, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var entries []latestEntry
	err := c.locked(ctx, func(_ context.Context, conn *imapclient.Client) error {
		data, err := selectFolder(conn, inboxName)
		if err != nil {
			return err
		}
		uids, err := uidSearch(conn, &goimap.SearchCriteria{})
		if err != nil {
			return err
		}
		metas := tailMetas(uids, limit)
		entries, err = mintEntries(inboxName, data.UIDValidity, metas)
		return err
	})
	if err != nil {
		return nil, err
	}
	// Minted from UIDs alone, the entries sort by UID descending.
	slices.SortFunc(entries, func(a, b latestEntry) int {
		if a.uid == b.uid {
			return 0
		}
		if a.uid > b.uid {
			return -1
		}
		return 1
	})
	return entriesToIDs(entries), nil
}

// tailMetas keeps the newest limit UIDs (the tail of the ascending
// search result) as bare metadata stubs. A non-positive limit keeps
// every UID.
func tailMetas(uids []goimap.UID, limit int) []messageMeta {
	if limit > 0 && len(uids) > limit {
		uids = uids[len(uids)-limit:]
	}
	metas := make([]messageMeta, len(uids))
	for i, uid := range uids {
		metas[i] = messageMeta{uid: uid}
	}
	return metas
}

// folderLatest returns the newest entries of one folder by internal
// date, considering only its highest UIDs as candidates: UIDs increase
// with arrival, so a folder's newest mail is at its tail and fetching
// metadata for the whole folder to rank the account's latest few would
// cost a full-folder fetch per folder.
func (c *client) folderLatest(folder string, limit int) ([]latestEntry, error) {
	var entries []latestEntry
	err := c.locked(context.Background(), func(_ context.Context, conn *imapclient.Client) error {
		data, err := selectFolder(conn, folder)
		if err != nil {
			return err
		}
		uids, err := uidSearch(conn, &goimap.SearchCriteria{})
		if err != nil {
			return err
		}
		candidates := tailUIDs(uids, limit)
		metas, err := fetchMeta(conn, candidates, false)
		if err != nil {
			return err
		}
		entries, err = mintEntries(folder, data.UIDValidity, metas)
		return err
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

func tailUIDs(uids []goimap.UID, limit int) []goimap.UID {
	if limit > 0 && len(uids) > limit {
		return uids[len(uids)-limit:]
	}
	return uids
}

// FetchLatestAccountEmails gathers each folder's newest messages and
// ranks them across the account by internal date, newest first. A
// folder that cannot be examined is skipped with a warning: one bad
// folder should not hide the rest of the account's recent mail.
func (c *client) FetchLatestAccountEmails(limit int) ([]cfg_acc.MessageFolderRef, error) {
	if limit <= 0 {
		limit = defaultFolderLimit
	}
	folders, err := c.listedFolders(context.Background())
	if err != nil {
		return nil, err
	}
	entries, err := collectEntries(folders, "latest mail", func(folder string) ([]latestEntry, error) {
		return c.folderLatest(folder, limit)
	})
	if err != nil {
		return nil, err
	}
	sortNewestFirst(entries)
	if len(entries) > limit {
		entries = entries[:limit]
	}
	ids := entriesToIDs(entries)
	if !c.cacheDir().IsZero() {
		if err := c.newMessageStore().Prefetch(ids); err != nil {
			slog.Warn("some recent messages could not be downloaded", slog.Any("error", err))
		}
	}
	refs := make([]cfg_acc.MessageFolderRef, len(entries))
	for i, entry := range entries {
		refs[i] = cfg_acc.MessageFolderRef{MessageID: entry.id, Folder: entry.folder}
	}
	return refs, nil
}
