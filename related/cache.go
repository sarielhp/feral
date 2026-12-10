package related

import (
	"context"
	"errors"
	"io"
	"net/mail"
	"os"
	"sort"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

// CacheReader reads an account's local cache: every message the cache
// holds, under the folder its index places it in. It downloads nothing
// and writes only what CachedEmailRecipient already writes for a cached read,
// so it serves under --read-only and for mbox accounts alike.
type CacheReader struct {
	Account cachedir.Account
}

// NewCacheReader is the Reader over one account's cache.
func NewCacheReader(account cachedir.Account) CacheReader {
	return CacheReader{Account: account}
}

// CachedMessages returns each cached message once. A message indexed
// under several folders appears under the first in sorted index order;
// a cached body no folder index holds appears with an empty folder.
func (r CacheReader) CachedMessages(ctx context.Context) ([]CachedMessage, error) {
	ids, folderByID, err := r.allIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CachedMessage, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if m, ok := r.fullMessage(id, folderByID[id]); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// allIDs is every ID the cache holds -- indexed under a folder or stored
// as a body -- sorted, with the folder index's first folder per ID.
func (r CacheReader) allIDs(ctx context.Context) ([]email.ID, map[email.ID]string, error) {
	if r.Account.IsZero() {
		return nil, nil, ErrNoCache
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	folderByID, err := r.folderByID()
	if err != nil {
		return nil, nil, err
	}
	ids := make(map[email.ID]bool, len(folderByID))
	for id := range folderByID {
		ids[id] = true
	}
	msg.ForEachID(r.Account, func(id email.ID) bool {
		ids[id] = true
		return false
	})
	sorted := make([]email.ID, 0, len(ids))
	for id := range ids {
		sorted = append(sorted, id)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return sorted, folderByID, nil
}

// fullMessage is id's cached message in full: the parsed summary (parsing
// and storing one when the cache holds only the body) plus its raw Bcc
// header. ok is false when the cache holds no readable body for id.
func (r CacheReader) fullMessage(id email.ID, folder string) (CachedMessage, bool) {
	// Recipient-aware: a summary written before Email carried ToRaw
	// would be accepted as-is by CachedEmail, dropping an own-sent
	// message's recipients from the sender fallback that judges it.
	em, err := msg.CachedEmailRecipient(r.Account, id)
	if err != nil || em == nil {
		return CachedMessage{}, false // an indexed body the cache no longer holds cannot join a thread
	}
	return CachedMessage{Email: *em, Folder: folder, Bcc: bccHeader(r.Account, id)}, true
}

// folderByID maps each indexed message ID to its folder's server name:
// the folder folderindex.Folders lists, resolved through the cache's
// cached folder list when it knows the folder, else the decoded name
// (lower-cased, as the sanitizer wrote it). The first folder in Folders'
// order wins for an ID in several folders.
func (r CacheReader) folderByID() (map[email.ID]string, error) {
	byID := make(map[email.ID]string)
	folders, err := folderindex.Folders(r.Account)
	if err != nil {
		return nil, err
	}
	names := ServerFolderNames(r.Account)
	for _, decoded := range folders {
		folder := decoded
		if name := folderindex.ServerName(names, decoded); name != "" {
			folder = name
		}
		ids, err := folderindex.IDs(r.Account, folder)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for _, id := range ids {
			if _, held := byID[id]; !held {
				byID[id] = folder
			}
		}
	}
	return byID, nil
}

// ServerFolderNames is the server's folder names from the cache's
// cached folder list, read through cache.DiskCacheStore -- the reader
// the backends write behind and the TUI reads. An absent or unreadable
// list names nothing, and folders fall back to their decoded form.
// Exported for the TUI's Flagged view, which resolves index folders
// exactly as folderByID does.
func ServerFolderNames(account cachedir.Account) []string {
	items, err := (&cache.DiskCacheStore{Dir: account}).GetLabelItems()
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(items))
	for _, item := range items {
		if item.FullName != "" {
			names = append(names, item.FullName)
		}
	}
	return names
}

// bccHeader is id's raw Bcc header, read from the cached body alone: the
// summary CachedEmail returns carries no Bcc, and the header is read
// with net/mail only to lift the raw value out -- address parsing stays
// with email.ParseAddresses. "" when the message cannot be read.
func bccHeader(account cachedir.Account, id email.ID) string {
	var bcc string
	_ = msg.WithReader(account, id, func(rd io.Reader) error {
		m, err := mail.ReadMessage(rd)
		if err == nil {
			bcc = m.Header.Get("Bcc")
		}
		return nil
	})
	return bcc
}
