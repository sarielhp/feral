package transfer

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// Confirmation polls the destination this many times, doubling the delay
// between attempts, before it gives up. Variables so a test can shorten them.
var (
	MaxConfirmRetries = 5
	ConfirmRetryDelay = 2 * time.Second
)

// Same reports whether two parsed messages are the same message. A
// Message-ID on both sides is authoritative: if they disagree the answer is
// no. Subject and a non-zero Date decide only when at least one side lacks a
// Message-ID.
func Same(src, dest *email.Email) bool {
	if src == nil || dest == nil {
		return false
	}
	if src.MessageID != "" && dest.MessageID != "" {
		return src.MessageID.Same(dest.MessageID)
	}
	return src.Subject != "" && dest.Subject == src.Subject && !src.EmailDate.IsZero() && src.EmailDate.Equal(dest.EmailDate)
}

// IdentityIndex indexes the identity of messages without reference to any
// folder: each Message-ID, plus the Subject+Date fallback for messages that
// lack one. mbox deduplication and the destination check of a transfer both
// match on exactly these, so the matching core lives here once.
type IdentityIndex struct {
	messageIDs            map[email.HeaderID]struct{}
	subjectDatesWithID    map[string]struct{}
	subjectDatesWithoutID map[string]struct{}
}

// NewIdentityIndex returns an empty index sized for capacity messages.
func NewIdentityIndex(capacity int) *IdentityIndex {
	return &IdentityIndex{
		messageIDs:            make(map[email.HeaderID]struct{}, capacity),
		subjectDatesWithID:    make(map[string]struct{}, capacity),
		subjectDatesWithoutID: make(map[string]struct{}, capacity),
	}
}

// Add records em's identity.
func (idx *IdentityIndex) Add(em *email.Email) {
	if em == nil {
		return
	}
	if em.MessageID != "" {
		idx.messageIDs[em.MessageID.Folded()] = struct{}{}
	}
	if em.Subject != "" && !em.EmailDate.IsZero() {
		k := subjectDateKey(em)
		if em.MessageID != "" {
			idx.subjectDatesWithID[k] = struct{}{}
			return
		}
		idx.subjectDatesWithoutID[k] = struct{}{}
	}
}

// Contains reports whether a message the index holds is the same message as
// em, by the rules of Same.
func (idx *IdentityIndex) Contains(em *email.Email) bool {
	if idx == nil || em == nil {
		return false
	}
	if em.MessageID != "" {
		if _, ok := idx.messageIDs[em.MessageID.Folded()]; ok {
			return true
		}
		if em.Subject != "" && !em.EmailDate.IsZero() {
			_, ok := idx.subjectDatesWithoutID[subjectDateKey(em)]
			return ok
		}
		return false
	}
	if em.Subject != "" && !em.EmailDate.IsZero() {
		k := subjectDateKey(em)
		if _, ok := idx.subjectDatesWithoutID[k]; ok {
			return true
		}
		_, ok := idx.subjectDatesWithID[k]
		return ok
	}
	return false
}

// subjectDateKey is the fallback identity of a message without a Message-ID:
// its subject together with its send time.
func subjectDateKey(em *email.Email) string {
	return fmt.Sprintf("%s|%d", em.Subject, em.EmailDate.Unix())
}

// FolderIndex is an IdentityIndex plus the server and cache IDs seen in one
// destination folder.
type FolderIndex struct {
	ids      map[email.ID]bool
	contents map[string]email.ID
	// complete reports whether this index was built from a successful
	// listing of the folder. An index created only to record uploads made
	// before any successful listing is incomplete: its absence of a
	// message proves nothing, so the next lookup lists the folder again
	// and merges what was recorded meanwhile.
	complete bool
	*IdentityIndex
}

// NewFolderIndex returns an empty folder index sized for size messages.
func NewFolderIndex(size int) *FolderIndex {
	return &FolderIndex{
		ids:           make(map[email.ID]bool, size),
		contents:      make(map[string]email.ID, size),
		IdentityIndex: NewIdentityIndex(size),
	}
}

// Add records a message by its source ID, its ID on the destination, and its
// identity. Either ID may be empty.
func (idx *FolderIndex) Add(msgID, serverID email.ID, em *email.Email) {
	if msgID != "" {
		idx.ids[msgID] = true
	}
	if serverID != "" {
		idx.ids[serverID] = true
	}
	idx.IdentityIndex.Add(em)
}

// Contains reports whether msgID, or a message the same as srcEmail, is in the
// folder.
func (idx *FolderIndex) Contains(msgID email.ID, srcEmail *email.Email) bool {
	if idx == nil {
		return false
	}
	if msgID != "" && idx.ids[msgID] {
		return true
	}
	return idx.IdentityIndex.Contains(srcEmail)
}

// cacheSubdir is the cache subdirectory a destination folder is listed into.
func cacheSubdir(folder label.Folder) string {
	if sub := cachedir.SanitizeName(folder.String()); sub != "" {
		return sub
	}
	return folder.String()
}

// BuildFolderIndex lists destFolder on the destination and indexes what is in
// it. A listing that fails gives an empty index, so the caller uploads rather
// than wrongly skipping.
func BuildFolderIndex(destClient mailclient.Reader, destFolder label.Folder) *FolderIndex {
	idx, _ := buildFolderIndex(destClient, destFolder)
	return idx
}

// buildFolderIndex is BuildFolderIndex plus whether the listing succeeded:
// a failed listing's empty index must not be cached as the folder's index
// for the rest of the run, or a message the server already holds there is
// uploaded a second time once listing works again.
func buildFolderIndex(destClient mailclient.Reader, destFolder label.Folder) (*FolderIndex, bool) {
	targetIDs, err := destClient.FetchAndDownloadEmails(destFolder, cacheSubdir(destFolder))
	if err != nil {
		slog.Warn("transfer: failed to fetch destination folder", slog.String("folder", destFolder.String()), slog.Any("error", err))
		return NewFolderIndex(0), false
	}

	idx := NewFolderIndex(len(targetIDs))
	destDir := destClient.Config().AccountCache
	for _, eID := range targetIDs {
		idx.ids[eID] = true
		rawBytes, err := msg.Read(destDir, eID)
		if err != nil {
			slog.Warn("transfer: read error for cached email", slog.String("msgID", string(eID)), slog.Any("error", err))
			continue
		}
		if destEmail := email.ParseReader(bytes.NewReader(rawBytes), eID, ""); destEmail != nil {
			idx.Add(eID, "", destEmail)
			idx.contents[ContentHash(rawBytes)] = eID
		}
	}
	idx.complete = true
	return idx, true
}

// merge folds other's IDs and identities into idx.
func (idx *FolderIndex) merge(other *FolderIndex) {
	if other == nil {
		return
	}
	for hash, id := range other.contents {
		idx.contents[hash] = id
	}
	for id := range other.ids {
		idx.ids[id] = true
	}
	for k := range other.messageIDs {
		idx.messageIDs[k] = struct{}{}
	}
	for k := range other.subjectDatesWithID {
		idx.subjectDatesWithID[k] = struct{}{}
	}
	for k := range other.subjectDatesWithoutID {
		idx.subjectDatesWithoutID[k] = struct{}{}
	}
}

// FolderCache holds one FolderIndex per destination folder, built on first use.
type FolderCache map[label.Folder]*FolderIndex

// folderCacheKey is the cache key of a destination folder: the folder index
// key its index file is named by, not the spelling it was handed with. Two
// spellings of one folder ("Archive", "archive") are one server folder and
// one index file, so they must share one cached index within a run.
func folderCacheKey(client mailclient.Reader, dest label.Folder) label.Folder {
	if client != nil && client.BackendType() == "jmap" {
		return dest
	}
	return label.FromServer(cfg_g.SanitizeLabelForCache(dest.String()))
}

// For returns the index of dest, creating an empty one if there is none.
func (c FolderCache) For(dest label.Folder) *FolderIndex {
	return c.forClient(nil, dest)
}

func (c FolderCache) forClient(client mailclient.Reader, dest label.Folder) *FolderIndex {
	key := folderCacheKey(client, dest)
	if c[key] == nil {
		c[key] = NewFolderIndex(1)
	}
	return c[key]
}

// InDest reports whether a message already exists in the destination folder,
// building that folder's index on first use. An index built from a failed
// listing is never cached: the lookup fails open (the caller uploads rather
// than wrongly skipping), and the next lookup lists the folder again.
func InDest(destClient mailclient.Reader, destFolder label.Folder, msgID email.ID, srcEmail *email.Email, cache FolderCache) bool {
	key := folderCacheKey(destClient, destFolder)
	idx, cached := cache[key]
	if cached && idx != nil && idx.complete {
		return idx.Contains(msgID, srcEmail)
	}
	built, ok := buildFolderIndex(destClient, destFolder)
	if !ok {
		if cached && idx != nil {
			return idx.Contains(msgID, srcEmail)
		}
		return false
	}
	if cached {
		built.merge(idx)
	}
	cache[key] = built
	return built.Contains(msgID, srcEmail)
}

// Confirm verifies that a message exists on the destination by listing the
// folder from the server, not the cache, and matching by ID, Message-ID, or
// Subject+Date. It retries with exponential backoff, for servers that are
// only eventually consistent.
func Confirm(destClient mailclient.Reader, destFolder label.Folder, msgID email.ID, srcEmail *email.Email) (bool, error) {
	sub := cacheSubdir(destFolder)
	delay := ConfirmRetryDelay
	for attempt := 1; attempt <= MaxConfirmRetries; attempt++ {
		targetIDs, err := destClient.FetchAndDownloadEmails(destFolder, sub)
		if err != nil {
			if attempt == MaxConfirmRetries {
				return false, fmt.Errorf("failed to fetch destination folder %q from server after %d attempts: %w", destFolder, attempt, err)
			}
			slog.Debug("transfer: confirm retry after fetch error", slog.Int("attempt", attempt), slog.Any("error", err))
		} else if listed(destClient.Config().AccountCache, targetIDs, msgID, srcEmail) {
			return true, nil
		}
		if attempt < MaxConfirmRetries {
			time.Sleep(delay)
			delay *= 2
		}
	}
	return false, fmt.Errorf("message %s not confirmed on server in destination folder %q after %d attempts", msgID, destFolder, MaxConfirmRetries)
}

// listed reports whether msgID, or a cached message the same as srcEmail, is
// among ids.
func listed(destDir cachedir.Account, ids []email.ID, msgID email.ID, srcEmail *email.Email) bool {
	for _, eID := range ids {
		if msgID != "" && eID == msgID {
			return true
		}
		if srcEmail == nil {
			continue
		}
		rawBytes, err := msg.Read(destDir, eID)
		if err != nil {
			continue
		}
		if Same(srcEmail, email.ParseReader(bytes.NewReader(rawBytes), eID, "")) {
			return true
		}
	}
	return false
}

// SameAccount reports whether two clients act on the same account. It compares
// the backend and the account's cache or name, never the pointers: decorators
// such as CheckingMailClient are built per call around the same backend. The
// backend-name comparison is deliberate and is not a capability branch: the
// name is part of which account this is, so two clients of different backends
// are different accounts (one recreated under another type) however alike
// their declared capabilities are.
func SameAccount(c1, c2 mailclient.Reader) bool {
	if c1 == nil || c2 == nil {
		return false
	}
	if c1.BackendType() != c2.BackendType() {
		return false
	}
	cfg1 := c1.Config()
	cfg2 := c2.Config()
	if cfg1 == nil || cfg2 == nil {
		return false
	}
	if !cfg1.AccountCache.IsZero() && !cfg2.AccountCache.IsZero() {
		return cfg1.AccountCache == cfg2.AccountCache
	}
	if cfg1.SelectedAccount != "" && cfg2.SelectedAccount != "" {
		return strings.EqualFold(string(cfg1.SelectedAccount), string(cfg2.SelectedAccount))
	}
	if cfg1.Username != "" && cfg2.Username != "" {
		return strings.EqualFold(cfg1.Username, cfg2.Username)
	}
	return false
}
