package folderindex

import (
	"bufio"
	"encoding/json"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/email"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cfg_g"
)

// A JMAP server can host both Foo and foo. Never reuse a folded v1
// index, whose contents could belong to either folder. Server listings
// rebuild these derived files on demand. Virtual views keep their keys.
const exactPrefix = "~j~"

func exactIndexes(dir string) bool {
	if dir == "" {
		return false
	}
	m, ok, err := meta.Read(cachedir.At(dir))
	return err == nil && ok && m.IDScheme == meta.SchemeJMAP && m.Version >= 2
}

func diskKey(dir, folder string) string {
	if !strings.HasPrefix(folder, "virtual/") && exactIndexes(dir) {
		return exactPrefix + cachedir.SanitizeExact(folder)
	}
	return Key(folder)
}

func idsPath(downloadDir, folder string) string {
	return filepath.Join(downloadDir, "indexes", diskKey(downloadDir, folder)+".json")
}

func deltasPath(downloadDir, folder string) string {
	return filepath.Join(downloadDir, "indexes", diskKey(downloadDir, folder)+".deltas.jsonl")
}

func readDeltas(path string) ([]email.ID, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var deltas []email.ID
	scanner := bufio.NewScanner(bufio.NewReaderSize(f, 64*1024))
	for scanner.Scan() {
		var id email.ID
		if err := json.Unmarshal(scanner.Bytes(), &id); err == nil && id != "" {
			deltas = append(deltas, id)
		}
	}
	return deltas, scanner.Err()
}

// IDs returns the message IDs indexed under folder, unioning the base index
// with the IDs appended since its last rewrite and dropping duplicates. It
// returns os.ErrNotExist when the folder has neither file.
func IDs(account cachedir.Account, folder string) ([]email.ID, error) {
	downloadDir := account.Path()
	if downloadDir == "" {
		return nil, os.ErrNotExist
	}
	defer guard(downloadDir)()
	return readIDsLocked(downloadDir, folder)
}

// Key is a folder's cache index key: lower-cased and escaped the way the
// index files are named. Two spellings of one folder have one key.
func Key(folder string) string { return cfg_g.SanitizeLabelForCache(folder) }

// SameFolder reports whether a and b name one folder, as the index keys
// them ("INBOX" and "Inbox" are one).
func SameFolder(a, b string) bool { return Key(a) == Key(b) }

func readIDsLocked(downloadDir, folder string) ([]email.ID, error) {
	p := idsPath(downloadDir, folder)
	data, err := os.ReadFile(p)
	var ids []email.ID
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		if uErr := json.Unmarshal(data, &ids); uErr != nil {
			return nil, uErr
		}
		ids = distinct(ids)
	}

	deltas, dErr := readDeltas(deltasPath(downloadDir, folder))
	if dErr != nil {
		return nil, dErr
	}
	if err != nil && len(deltas) == 0 {
		return nil, os.ErrNotExist
	}
	if len(deltas) == 0 {
		return ids, nil
	}

	seen := make(map[email.ID]bool, len(ids)+len(deltas))
	for _, id := range ids {
		seen[id] = true
	}
	for _, id := range deltas {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// ReplaceAll replaces folder's whole index with msgIDs, discarding any pending
// deltas, and is a no-op when the account has no cache directory.
func ReplaceAll(account cachedir.Account, folder string, msgIDs []email.ID) error {
	downloadDir := account.Path()
	if downloadDir == "" {
		return nil
	}
	defer guard(downloadDir)()
	return replaceAllLocked(downloadDir, folder, msgIDs)
}

// replaceAllLocked writes each ID once, in its first position: a folder
// lists a message once, and a batch or a paged listing that names one twice
// -- an append to a folder with no index yet writes its batch here -- used to
// list it twice.
func replaceAllLocked(downloadDir, folder string, msgIDs []email.ID) error {
	if downloadDir == "" {
		return nil
	}
	data, err := json.Marshal(distinct(msgIDs))
	if err != nil {
		return err
	}
	if err := dirlock.AtomicWrite(idsPath(downloadDir, folder), data, 0600); err != nil {
		return err
	}
	if err := os.Remove(deltasPath(downloadDir, folder)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func withBatch(account cachedir.Account, msgIDs []email.ID, fn func(downloadDir string) error) error {
	downloadDir := account.Path()
	if downloadDir == "" || len(msgIDs) == 0 {
		return nil
	}
	defer guard(downloadDir)()
	return fn(downloadDir)
}

// AppendBatch appends new message IDs to a folder's index without rewriting existing entries.
func AppendBatch(account cachedir.Account, folder string, msgIDs []email.ID) error {
	return withBatch(account, msgIDs, func(downloadDir string) error {
		return appendBatchLocked(downloadDir, folder, msgIDs)
	})
}

func appendBatchLocked(downloadDir, folder string, msgIDs []email.ID) error {
	p := idsPath(downloadDir, folder)
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return replaceAllLocked(downloadDir, folder, msgIDs)
	}

	dp := deltasPath(downloadDir, folder)
	f, err := os.OpenFile(dp, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()

	enc := json.NewEncoder(f)
	for _, id := range msgIDs {
		if err := enc.Encode(id); err != nil {
			return err
		}
	}
	return f.Sync()
}

// Add records msgID under folder. Safe against concurrent callers in this
// process and against other feral processes sharing downloadDir.
func Add(account cachedir.Account, folder string, msgID email.ID) error {
	downloadDir := account.Path()
	if downloadDir == "" {
		return nil
	}
	defer guard(downloadDir)()
	return addLocked(downloadDir, folder, msgID)
}

// Remove drops msgID from folder.
func Remove(account cachedir.Account, folder string, msgID email.ID) error {
	downloadDir := account.Path()
	if downloadDir == "" {
		return nil
	}
	defer guard(downloadDir)()
	return removeBatchLocked(downloadDir, folder, []email.ID{msgID})
}

// RemoveBatch drops every ID in msgIDs from folder in a single index update.
func RemoveBatch(account cachedir.Account, folder string, msgIDs []email.ID) error {
	return withBatch(account, msgIDs, func(downloadDir string) error {
		return removeBatchLocked(downloadDir, folder, msgIDs)
	})
}

// Move relocates msgID from one folder index to another. The whole operation is
// held under one guard, so a concurrent reader never observes the message in
// neither folder.

// MoveBatch relocates multiple message IDs between folders in a single disk read/write cycle.
// MoveBatch is the only mover.
//
// There used to be a single-ID Move(downloadDir, msgID, fromFolder, toFolder)
// beside it: four adjacent string parameters with the ID in a different
// position from Add and Remove, which put it third. Nothing but care stopped a
// caller swapping the ID and the folder, and the compiler could not tell. The
// []string here distinguishes the ID argument by type, which care does not have
// to. A single move is MoveBatch(dir, []string{id}, from, to).
//
// Two spellings of one folder ("INBOX" and "Inbox") share an index file, so
// a move between them is no move; compared as strings, it found the messages
// already in the destination and then removed them from the source -- the
// same file -- and they vanished from the index.
func MoveBatch(account cachedir.Account, msgIDs []email.ID, fromFolder, toFolder string) error {
	downloadDir := account.Path()
	sameIndex := diskKey(downloadDir, fromFolder) == diskKey(downloadDir, toFolder)
	if downloadDir == "" || sameIndex || len(msgIDs) == 0 {
		return nil
	}
	defer guard(downloadDir)()

	fromIDs, err := readIDsLocked(downloadDir, fromFolder)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	toIDs, err := readIDsLocked(downloadDir, toFolder)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	existingTo := make(map[email.ID]bool, len(toIDs)+len(msgIDs))
	for _, id := range toIDs {
		existingTo[id] = true
	}
	added := false
	for _, id := range msgIDs {
		if !existingTo[id] {
			toIDs = append(toIDs, id)
			existingTo[id] = true
			added = true
		}
	}

	moveSet := make(map[email.ID]bool, len(msgIDs))
	for _, id := range msgIDs {
		moveSet[id] = true
	}
	var filteredFrom []email.ID
	removed := false
	for _, id := range fromIDs {
		if moveSet[id] {
			removed = true
		} else {
			filteredFrom = append(filteredFrom, id)
		}
	}

	if added {
		if err := replaceAllLocked(downloadDir, toFolder, toIDs); err != nil {
			return err
		}
	}
	if len(fromIDs) > 0 && removed {
		if err := replaceAllLocked(downloadDir, fromFolder, filteredFrom); err != nil {
			return err
		}
	}
	return nil
}

// PurgeIDs removes the specified message IDs from all folder indexes,
// including any pending ".deltas.jsonl" entries appended since the folder's
// last full rewrite. Cleaning only the base ".json" file is not enough:
// IDs() unions the base with the deltas file on every read, so an ID purged
// there alone reappears the moment anything reads the folder again.
func PurgeIDs(account cachedir.Account, msgIDs []email.ID) error {
	downloadDir := account.Path()
	if downloadDir == "" || len(msgIDs) == 0 {
		return nil
	}
	defer guard(downloadDir)()

	idxDir := filepath.Join(downloadDir, "indexes")
	entries, err := os.ReadDir(idxDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	purgeSet := make(map[email.ID]bool, len(msgIDs))
	for _, id := range msgIDs {
		purgeSet[id] = true
	}

	// A folder index is split across "<key>.json" and an optional
	// "<key>.deltas.jsonl", both keyed by the folder's already-sanitized
	// name. Collect each key once so both halves purge together.
	keys := make(map[string]bool)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch {
		case strings.HasSuffix(e.Name(), ".deltas.jsonl"):
			keys[strings.TrimSuffix(e.Name(), ".deltas.jsonl")] = true
		case strings.HasSuffix(e.Name(), ".json"):
			keys[strings.TrimSuffix(e.Name(), ".json")] = true
		}
	}

	// One folder's malformed index must not abort every other folder's
	// purge (a regression the H5 rewrite itself introduced: the old
	// per-file loop silently skipped a bad file and kept going, which this
	// restores, now with a log line instead of full silence). cache prune's
	// caller only warns on PurgeIDs' own error rather than treating it as
	// fatal, on the same reasoning -- one folder's problem should cost that
	// folder's purge, not everyone else's.
	for key := range keys {
		if err := purgeIndexKey(idxDir, key, purgeSet); err != nil {
			slog.Warn("failed to purge folder index", slog.String("key", key), slog.Any("error", err))
		}
	}
	return nil
}

// purgeIndexKey removes purgeSet's IDs from one folder's base-plus-deltas
// index pair, keyed directly by its on-disk (already-sanitized) name so it
// does not risk re-sanitizing an already-escaped name (cfg_g.SanitizeLabelForCache
// is not its own inverse). It always folds a present deltas file back into
// the base and removes it, even when nothing in this folder was purged,
// since leaving it would let the very entries just read straight back in on
// the next append.
func purgeIndexKey(idxDir, key string, purgeSet map[email.ID]bool) error {
	basePath := filepath.Join(idxDir, key+".json")
	deltaPath := filepath.Join(idxDir, key+".deltas.jsonl")

	var ids []email.ID
	if data, err := os.ReadFile(basePath); err == nil {
		if uErr := json.Unmarshal(data, &ids); uErr != nil {
			return uErr
		}
		ids = distinct(ids)
	} else if !os.IsNotExist(err) {
		return err
	}

	deltas, dErr := readDeltas(deltaPath)
	if dErr != nil {
		return dErr
	}
	hadDeltas := len(deltas) > 0
	if hadDeltas {
		seen := make(map[email.ID]bool, len(ids)+len(deltas))
		for _, id := range ids {
			seen[id] = true
		}
		for _, id := range deltas {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}

	var filtered []email.ID
	removed := false
	for _, id := range ids {
		if purgeSet[id] {
			removed = true
		} else {
			filtered = append(filtered, id)
		}
	}
	if !removed && !hadDeltas {
		return nil
	}

	newData, err := json.Marshal(filtered)
	if err != nil {
		return err
	}
	if err := dirlock.AtomicWrite(basePath, newData, 0600); err != nil {
		return err
	}
	if hadDeltas {
		if err := os.Remove(deltaPath); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// Forget removes folder's index -- its base and deltas files and those of
// its "name/" children -- under the cache lock. A folder the server no
// longer holds (deleted, or renamed away) must not keep listing messages:
// the next listing of the new name rebuilds what belongs there. Forgetting
// a folder with no index, or an account with no cache, is not an error.
func Forget(account cachedir.Account, folder string) error {
	downloadDir := account.Path()
	if downloadDir == "" {
		return nil
	}
	defer guard(downloadDir)()

	idxDir := filepath.Join(downloadDir, "indexes")
	entries, err := os.ReadDir(idxDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	base := diskKey(downloadDir, folder)
	var firstErr error
	remove := func(name string) {
		if rmErr := os.Remove(filepath.Join(idxDir, name)); rmErr != nil && !os.IsNotExist(rmErr) && firstErr == nil {
			firstErr = rmErr
		}
	}
	remove(base + ".json")
	remove(base + ".deltas.jsonl")
	prefix := base + "~2f~"
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		key := strings.TrimSuffix(strings.TrimSuffix(e.Name(), ".deltas.jsonl"), ".json")
		if key == e.Name() || !strings.HasPrefix(key, prefix) {
			continue
		}
		remove(e.Name())
	}
	return firstErr
}

// guard acquires the cache lock, returning the release function. A lock failure
// is logged and tolerated: the in-process mutex is still held, so this degrades
// to the previous behavior rather than failing the user's command.
// distinct is ids without repeats, in order; ids itself when it has none.
func distinct(ids []email.ID) []email.ID {
	seen := make(map[email.ID]bool, len(ids))
	out := ids[:0:0]
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) == len(ids) {
		return ids
	}
	return out
}

func guard(downloadDir string) func() {
	release, err := dirlock.Guard(downloadDir)
	if err != nil {
		slog.Debug("cache lock unavailable, continuing with in-process lock only",
			slog.String("dir", downloadDir), slog.Any("error", err))
	}
	return release
}

func addLocked(downloadDir, folder string, msgID email.ID) error {
	ids, err := readIDsLocked(downloadDir, folder)
	if err != nil {
		if os.IsNotExist(err) {
			return replaceAllLocked(downloadDir, folder, []email.ID{msgID})
		}
		return err
	}
	for _, id := range ids {
		if id == msgID {
			return nil
		}
	}
	return replaceAllLocked(downloadDir, folder, append(ids, msgID))
}

func removeBatchLocked(downloadDir, folder string, msgIDs []email.ID) error {
	ids, err := readIDsLocked(downloadDir, folder)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	drop := make(map[email.ID]bool, len(msgIDs))
	for _, id := range msgIDs {
		drop[id] = true
	}
	filtered := make([]email.ID, 0, len(ids))
	removed := false
	for _, id := range ids {
		if drop[id] {
			removed = true
			continue
		}
		filtered = append(filtered, id)
	}
	if !removed {
		return nil
	}
	return replaceAllLocked(downloadDir, folder, filtered)
}

// ServerName is the server's spelling of the folder whose index key is key --
// the lowercased, escaped form FindKeyForID returns -- chosen from folders, the
// server's folder list; key may also be a folder name in any case. A move must
// name its source as the server spells it: an escaped key such as
// "lists~2f~foo" names no folder on any backend. "" when none matches.
func ServerName(folders []string, key string) string {
	if key == "" {
		return ""
	}
	if strings.HasPrefix(key, exactPrefix) {
		return decodeIndexKey(strings.TrimPrefix(key, exactPrefix))
	}
	for _, f := range folders {
		if f == key {
			return f
		}
	}
	for _, f := range folders {
		if cfg_g.SanitizeLabelForCache(f) == key || strings.EqualFold(f, key) {
			return f
		}
	}
	return ""
}

// FolderLister is a client that can list the server's folders, as every
// mailclient.MailClient can.
type FolderLister interface {
	GetMatchingLabels(prefix string) ([]string, error)
}

// SourceName is the folder named by key -- an index key as FindKeyForID
// returns it, or a folder name -- as the server spells it, asked of client
// when it can list folders. It falls back to key itself when it cannot, or
// when no folder matches, which is what every caller passed before: right for
// a plain name such as "inbox", which the backends match in any case.
func SourceName(client any, key string) string {
	lister, ok := client.(FolderLister)
	if !ok || key == "" {
		return key
	}
	folders, err := lister.GetMatchingLabels("")
	if err != nil {
		return key
	}
	if name := ServerName(folders, key); name != "" {
		return name
	}
	return key
}

// FindKeyForID searches all non-virtual folder indexes (including pending deltas)
// and returns the sanitized index key holding targetID, or "" when none matches.
func FindKeyForID(account cachedir.Account, targetID email.ID) string {
	downloadDir := account.Path()
	if downloadDir == "" || targetID == "" {
		return ""
	}
	defer guard(downloadDir)()

	idxDir := filepath.Join(downloadDir, "indexes")
	entries, err := os.ReadDir(idxDir)
	if err != nil {
		return ""
	}
	exact := exactIndexes(downloadDir)
	seenKeys := make(map[string]bool)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		key := strings.TrimSuffix(strings.TrimSuffix(e.Name(), ".deltas.jsonl"), ".json")
		if strings.HasPrefix(key, exactPrefix) != exact {
			continue
		}
		if key == e.Name() || seenKeys[key] || strings.HasPrefix(key, "virtual~2f~") {
			continue
		}
		seenKeys[key] = true
		if keyHasID(idxDir, key, targetID) {
			return key
		}
	}
	return ""
}

func keyHasID(idxDir, key string, targetID email.ID) bool {
	if data, err := os.ReadFile(filepath.Join(idxDir, key+".json")); err == nil {
		var ids []email.ID
		if json.Unmarshal(data, &ids) == nil {
			for _, id := range ids {
				if id == targetID {
					return true
				}
			}
		}
	}
	deltas, err := readDeltas(filepath.Join(idxDir, key+".deltas.jsonl"))
	if err != nil {
		return false
	}
	for _, id := range deltas {
		if id == targetID {
			return true
		}
	}
	return false
}

// Folders lists the folders the account has an index for, each decoded
// from its index key: case is lost, because the sanitizer lower-cases, so
// a caller that needs the server's spelling resolves the name it gets
// here (ServerName over the cached folder list). A folder held only in a
// deltas file counts, as does one in a base file alone; the base and
// deltas halves of one folder list it once. Virtual result sets are
// excluded, as FindKeyForID excludes them: they are named results, not
// server folders. The order is the order keys first appear in the
// indexes directory. An account with no indexes directory has no folders
// and no error; an account with no cache at all reports os.ErrNotExist,
// as IDs does.
func Folders(account cachedir.Account) ([]string, error) {
	downloadDir := account.Path()
	if downloadDir == "" {
		return nil, os.ErrNotExist
	}
	defer guard(downloadDir)()
	entries, err := os.ReadDir(filepath.Join(downloadDir, "indexes"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	exact := exactIndexes(downloadDir)
	var folders []string
	seen := make(map[string]bool)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		key, ok := indexKey(e.Name())
		if strings.HasPrefix(key, exactPrefix) != exact {
			continue
		}
		if !ok || key == "" || seen[key] || strings.HasPrefix(key, "virtual~2f~") {
			continue
		}
		seen[key] = true
		folders = append(folders, decodeIndexKey(strings.TrimPrefix(key, exactPrefix)))
	}
	return folders, nil
}

// indexKey is the folder index key a file in the indexes directory
// belongs to, from its base or deltas name.
func indexKey(name string) (string, bool) {
	for _, suffix := range []string{".deltas.jsonl", ".json"} {
		if strings.HasSuffix(name, suffix) {
			return strings.TrimSuffix(name, suffix), true
		}
	}
	return "", false
}

// decodeIndexKey turns an index key back into the folder name it came
// from: "~<hex>~" escapes become their runes again. Case is lost -- the
// sanitizer lower-cases -- and a malformed escape stays as written.
func decodeIndexKey(key string) string {
	var sb strings.Builder
	for i := 0; i < len(key); i++ {
		if key[i] != '~' {
			sb.WriteByte(key[i])
			continue
		}
		end := strings.IndexByte(key[i+1:], '~')
		if end < 0 {
			sb.WriteByte(key[i])
			continue
		}
		code, err := strconv.ParseInt(key[i+1:i+1+end], 16, 32)
		if err != nil {
			sb.WriteByte(key[i])
			continue
		}
		sb.WriteRune(rune(code))
		i += end + 1
	}
	return sb.String()
}

// HasStructure reports whether the account's cache already holds an indexes
// directory, which is what a populated folder index leaves behind.
func HasStructure(account cachedir.Account) bool {
	downloadDir := account.Path()
	if downloadDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(downloadDir, "indexes"))
	return err == nil
}
