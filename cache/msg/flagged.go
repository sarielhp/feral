package msg

import (
	"encoding/json"
	"log/slog"
	"os"
	"slices"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/message_info"
)

// FlaggedIDs is every message ID whose index record carries the flag
// bit, sorted. It reads the index only -- no body is opened -- so the
// TUI can count the Flagged view for the folder tree without loading
// every cached message. An ID listed here may hold no cached body yet:
// a batch sync records a flagged stranger whole, and opening the view
// reads it through the client like any other summary.
func FlaggedIDs(account cachedir.Account) []email.ID {
	if account.IsZero() {
		return nil
	}
	downloadDir := account.Path()
	_ = ensureLoaded(downloadDir)
	dc := getDirCache(downloadDir)
	dc.mu.RLock()
	defer dc.mu.RUnlock()
	var out []email.ID
	for id, c := range dc.m {
		if c.Flags&message_info.FlagFlagged != 0 {
			out = append(out, email.ID(id))
		}
	}
	slices.Sort(out)
	return out
}

// SetFlagged records one message's server-side star/flag in the cache
// index. It is the single-id form of SetFlaggedBatch.
func SetFlagged(account cachedir.Account, id email.ID, flagged bool) error {
	return SetFlaggedBatch(account, map[email.ID]bool{id: flagged})
}

// SetFlaggedBatch records the flag state of many messages in the cache
// index, in one locked batch: a backend syncing a folder and the
// caching decorator after the server accepted a flag change are its
// callers. A message with no index record yet gets one only when it is
// flagged -- an unflagged message needs no record to read as unflagged,
// and the body store that later files it restores the record whole,
// flag bit included -- so a sync of a folder of unflagged mail writes
// nothing for the messages it has never seen.
//
// The cached parsed summary, when one exists, is patched to match, so
// the summary on disk carries the flag the index does. A summary that
// does not exist yet needs none: CachedEmail overlays the index bit on
// whatever it parses, which is the authoritative copy either way.
func SetFlaggedBatch(account cachedir.Account, flaggedByID map[email.ID]bool) error {
	if account.IsZero() || len(flaggedByID) == 0 {
		return nil
	}
	downloadDir := account.Path()
	if err := setFlaggedInIndex(downloadDir, flaggedByID); err != nil {
		return err
	}
	for id, flagged := range flaggedByID {
		patchSummaryFlagged(account, id, flagged)
	}
	return nil
}

// setFlaggedInIndex applies flaggedByID to the message index under the
// cache lock, appending one batch of records for the messages whose
// bit actually changes.
func setFlaggedInIndex(downloadDir string, flaggedByID map[email.ID]bool) error {
	release := guard(downloadDir)
	defer release()
	dc := getDirCache(downloadDir)
	dc.mu.Lock()
	defer dc.mu.Unlock()
	if err := syncDirCacheLocked(dc, downloadDir); err != nil {
		return err
	}
	var entries []message_info.Entry
	updated := make(map[string]message_info.Compact)
	for id, flagged := range flaggedByID {
		old, ok := dc.m[string(id)]
		if !ok && !flagged {
			continue
		}
		next := old
		if flagged {
			next.Flags |= message_info.FlagFlagged
		} else {
			next.Flags &^= message_info.FlagFlagged
		}
		if ok && next.Flags == old.Flags {
			continue
		}
		entries = append(entries, message_info.Entry{ID: string(id), Compact: next})
		updated[string(id)] = next
	}
	if len(entries) == 0 {
		return nil
	}
	if err := message_info.AppendBatchToFile(binPath(downloadDir), entries); err != nil {
		return err
	}
	for id, c := range updated {
		dc.m[id] = c
		dc.entries++
	}
	if fi, err := os.Stat(binPath(downloadDir)); err == nil {
		dc.lastMod = fi.ModTime()
		dc.lastSize = fi.Size()
	}
	ratio := float64(dc.entries-int64(len(dc.m))) / float64(dc.entries)
	if dc.entries > 1000 && ratio > 0.25 {
		if err := compactMapLocked(downloadDir, dc); err != nil {
			slog.Error("Failed to compact message_info", slog.Any("error", err))
		}
	}
	return nil
}

// patchSummaryFlagged writes flagged into id's cached parsed summary,
// when it has one. A failure is logged, not returned: the index bit,
// which CachedEmail overlays, is already right.
func patchSummaryFlagged(account cachedir.Account, id email.ID, flagged bool) {
	data, err := ReadParsedSummary(account, id)
	if err != nil {
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return
	}
	value, err := json.Marshal(flagged)
	if err != nil {
		return
	}
	fields["Flagged"] = value
	patched, err := json.Marshal(fields)
	if err != nil {
		return
	}
	if storeErr := StoreParsedSummary(account, id, patched); storeErr != nil {
		slog.Warn("failed to persist flagged state into cached summary", slog.String("id", string(id)), slog.Any("error", storeErr))
	}
}
