package tui

import (
	"bytes"
	"context"
	"slices"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

// attFinderScopeFor resolves the finder's target on the Update goroutine:
// the open folder of the active account, or every account's inbox when the
// unified inbox is open. The rows are the folder's, for sender and date.
func (m *tuiModel) attFinderScopeFor(whole bool) attFinderScope {
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	name := ""
	var cache cachedir.Account
	if cfg != nil {
		cache = cfg.AccountCache
		name = string(cfg.SelectedAccount)
	}
	if isUnifiedInbox(m.currentF) {
		return attFinderScope{unified: true, whole: whole, name: "All Inboxes",
			rows: slices.Clone(m.emails)}
	}
	return attFinderScope{account: name, cache: cache, folder: m.currentF,
		whole: whole, name: m.currentF, rows: m.attFinderRows()}
}

// attFinderRows is the folder's rows, from the visible list where the search
// has not replaced it. Only sender and date are taken from it.
func (m *tuiModel) attFinderRows() []email.Email {
	if m.fuzzyGlobal || m.savedRawEmails != nil {
		return m.rawEmails
	}
	if len(m.emails) > 0 {
		return m.emails
	}
	return m.rawEmails
}

// attFinderIDs is scope's message set. Folder scope prefers the folder
// index, so messages the folder's list has loaded a page of are still
// scanned whole; with no index naming the folder, the rows on screen are
// the set. Whole-account scope is every folder index's IDs, deduplicated:
// a labeled message is scanned once.
func (m *tuiModel) attFinderIDs(scope attFinderScope) (account string, cache cachedir.Account, ids []email.ID, folders []string) {
	account, cache = scope.account, scope.cache
	if scope.whole {
		return account, cache, attFinderWholeIDs(cache), nil
	}
	folderIDs, err := folderindex.IDs(cache, scope.folder)
	if err == nil && len(folderIDs) > 0 {
		return account, cache, folderIDs, []string{scope.folder}
	}
	// No folder index names this folder: the rows' IDs are what the folder
	// shows, and each of them is already in the cache from listing it.
	seen := map[email.ID]bool{}
	for _, row := range scope.rows {
		if row.ID != "" && !seen[row.ID] {
			seen[row.ID] = true
			ids = append(ids, row.ID)
		}
	}
	return account, cache, ids, []string{scope.folder}
}

func attFinderWholeIDs(cache cachedir.Account) []email.ID {
	if cache.IsZero() {
		return nil
	}
	folders, err := folderindex.Folders(cache)
	if err != nil {
		return nil
	}
	seen := map[email.ID]bool{}
	var ids []email.ID
	for _, folder := range folders {
		ids = appendFolderIDs(ids, seen, folder, cache)
	}
	return ids
}

func appendFolderIDs(ids []email.ID, seen map[email.ID]bool, folder string, cache cachedir.Account) []email.ID {
	folderIDs, err := folderindex.IDs(cache, folder)
	if err != nil {
		return ids
	}
	for _, id := range folderIDs {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// scanAttFinder reads every cached body of the scope once and extracts its
// attachments. It runs on a tea.Cmd goroutine: it reads neither the model
// nor its rows, only the values it was handed. Sender and date come from
// the folder rows where the scan has them (they were already parsed to
// list the folder), and from the body itself otherwise — the one path that
// parses a message already parsed for its attachments, because a
// whole-account scan has no rows for most of its messages. Each message is
// still read and extracted exactly once.
func scanAttFinder(ctx context.Context, scope attFinderScope, account string, cache cachedir.Account, ids []email.ID) attFinderScan {
	known := map[email.ID]email.Email{}
	for _, row := range scope.rows {
		known[row.ID] = row
	}
	scan := attFinderScan{}
	for _, id := range ids {
		if ctx.Err() != nil {
			return attFinderScan{}
		}
		data, err := msg.Read(cache, id)
		if err != nil {
			scan.uncached++
			continue
		}
		scan.appendMessage(id, account, data, known[id])
		if scan.truncated {
			break
		}
	}
	return scan
}

// appendMessage extracts one cached body's attachments onto the scan,
// stopping at the limit.
func (s *attFinderScan) appendMessage(id email.ID, account string, data []byte, row email.Email) {
	var sender, fileDate string
	var date time.Time
	if row.ID != "" {
		sender, fileDate, date = row.FromRaw, row.FormattedDate, row.EmailDate
	} else if parsed := email.ParseReader(bytes.NewReader(data), id, ""); parsed != nil {
		sender, fileDate, date = parsed.FromRaw, parsed.FormattedDate, parsed.EmailDate
	}
	atts, _ := email.ExtractAttachments(data)
	for _, att := range atts {
		if len(s.entries) >= attFinderLimit {
			s.truncated = true
			return
		}
		s.entries = append(s.entries, attFinderEntry{
			msgID: id, account: account, name: att.Filename, typ: att.ContentType,
			size: len(att.Data), sender: sender, date: date, fileDate: fileDate,
		})
	}
}

// scanUnifiedAttFinder is scanAttFinder over every account's inbox.
func scanUnifiedAttFinder(ctx context.Context, accounts []attFinderScope) attFinderScan {
	scan := attFinderScan{}
	for _, scope := range accounts {
		if ctx.Err() != nil {
			return attFinderScan{}
		}
		_, cache, ids, _ := attFinderIDsUnified(scope)
		known := map[email.ID]email.Email{}
		for _, row := range scope.rows {
			known[row.ID] = row
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return attFinderScan{}
			}
			data, err := msg.Read(cache, id)
			if err != nil {
				scan.uncached++
				continue
			}
			scan.appendMessage(id, scope.account, data, known[id])
			if scan.truncated {
				return scan
			}
		}
	}
	return scan
}

// attFinderIDsUnified resolves one account's inbox IDs for a unified scan.
func attFinderIDsUnified(scope attFinderScope) (string, cachedir.Account, []email.ID, []string) {
	if scope.cache.IsZero() {
		return scope.account, scope.cache, nil, nil
	}
	ids, err := folderindex.IDs(scope.cache, "INBOX")
	if err != nil || len(ids) == 0 {
		return scope.account, scope.cache, nil, nil
	}
	return scope.account, scope.cache, ids, []string{"INBOX"}
}
