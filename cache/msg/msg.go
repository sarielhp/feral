package msg

import (
	"errors"
	"fmt"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/message_info"
)

// Info is what the cache knows about a message: its date, the evidence the
// last scan recorded, and the user's override. Whether it is spam is derived
// from the last two (see verdict.go), never stored.
type Info struct {
	Date     time.Time
	Scanned  bool
	Evidence Evidence
	Override Override
	// Flagged is the server-side star/flag as the cache last learned it:
	// synced from the server on a folder listing, or recorded by
	// SetFlagged after the server accepted a change. Like the override
	// it belongs to the message, not to a folder, so no move clears it.
	Flagged bool
}

type dirCache struct {
	mu     sync.RWMutex
	m      map[string]message_info.Compact
	path   string
	loaded bool
	// loadErr is the last failure to read message_info.bin for a reason
	// other than damage. While it is set the index is not loaded -- not
	// empty -- so readers report it and no writer rewrites the whole index
	// from a map that was never read: that map's records, including the
	// user's overrides, would be destroyed on disk.
	loadErr  error
	entries  int64
	lastMod  time.Time
	lastSize int64
}

// errNotInCache marks a lookup that found no record, as opposed to a load
// failure: Exists answers the first with (false, nil) and must return the
// second.
var errNotInCache = errors.New("not found in message_info")

var dirCaches sync.Map

func getDirCache(downloadDir string) *dirCache {
	if downloadDir != "" {
		downloadDir = filepath.Clean(downloadDir)
	}
	v, _ := dirCaches.LoadOrStore(downloadDir, &dirCache{})
	return v.(*dirCache)
}

func binPath(downloadDir string) string {
	return filepath.Join(downloadDir, "message_info.bin")
}

func isCacheFresh(dc *dirCache, binP string) bool {
	dc.mu.RLock()
	defer dc.mu.RUnlock()
	if !dc.loaded || dc.path != binP || dc.loadErr != nil {
		return false
	}
	fi, err := os.Stat(binP)
	if err == nil {
		return dc.lastMod.Equal(fi.ModTime()) && dc.lastSize == fi.Size()
	}
	return os.IsNotExist(err) && dc.lastSize == 0
}

func ensureLoaded(downloadDir string) error {
	dc := getDirCache(downloadDir)
	binP := binPath(downloadDir)
	if isCacheFresh(dc, binP) {
		return nil
	}

	dc.mu.Lock()
	needRecovery, err := loadDirCacheLocked(dc, downloadDir, binP)
	dc.mu.Unlock()
	if err != nil {
		return err
	}
	if !needRecovery {
		return nil
	}

	// Acquire dirlock before dc.mu so lock ordering is strictly dirlock -> dc.mu.
	defer guard(downloadDir)()
	dc.mu.Lock()
	defer dc.mu.Unlock()
	return recoverDamagedDirCacheLocked(dc, downloadDir, binP)
}

func resetEmptyCacheLocked(dc *dirCache, binP string) {
	dc.m = make(map[string]message_info.Compact)
	dc.path = binP
	dc.loaded = true
	dc.loadErr = nil
	dc.entries = 0
	dc.lastMod = time.Time{}
	dc.lastSize = 0
}

// statOrMigrateLocked stats binP, running the pre-bin migration first when
// there is no bin at all: a cache holding only message_index.json and its
// bodies is exactly the layout migrateOldCache exists for, and must migrate
// rather than load as empty. A nil FileInfo with a nil error means no bin
// exists and the migration produced none (no old cache, or none with bodies).
func statOrMigrateLocked(downloadDir, binP string) (os.FileInfo, error) {
	fi, err := os.Stat(binP)
	if err == nil {
		return fi, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	migrateOldCache(downloadDir, binP)
	fi, err = os.Stat(binP)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return fi, nil
}

// loadDirCacheLocked reads binP into dc when needed. It returns true when
// message_info.bin appears damaged and needs locked recovery outside dc.mu.
// A failure to read it for any other reason is kept in dc.loadErr and
// returned: the cache is left unloaded (a previously loaded map stays, marked
// stale by loadErr), never reset to an empty one, because a writer acting on
// an empty map would rewrite the index and destroy every record in it.
func loadDirCacheLocked(dc *dirCache, downloadDir, binP string) (bool, error) {
	fi, err := statOrMigrateLocked(downloadDir, binP)
	if err != nil {
		dc.loadErr = fmt.Errorf("stat message_info %s: %w", binP, err)
		return false, dc.loadErr
	}
	if fi == nil {
		resetEmptyCacheLocked(dc, binP)
		return false, nil
	}

	if dc.loaded && dc.loadErr == nil && dc.path == binP && dc.lastMod.Equal(fi.ModTime()) && dc.lastSize == fi.Size() {
		return false, nil
	}

	m, err := message_info.ReadFromFile(binP)
	if errors.Is(err, message_info.ErrDamaged) {
		return true, nil
	}
	if err != nil {
		slog.Error("Failed to read message_info", slog.String("path", binP), slog.Any("error", err))
		dc.loadErr = fmt.Errorf("reading message_info %s: %w", binP, err)
		return false, dc.loadErr
	}
	dc.loadErr = nil
	if len(m) == 0 && !dc.loaded {
		migrateOldCache(downloadDir, binP)
		if m2, err2 := message_info.ReadFromFile(binP); err2 == nil {
			m = m2
			if fi2, statErr := os.Stat(binP); statErr == nil {
				fi = fi2
			}
		}
	}
	applyLoadedMapLocked(dc, binP, m, fi)
	return false, nil
}

func applyLoadedMapLocked(dc *dirCache, binP string, m map[string]message_info.Compact, fi os.FileInfo) {
	dc.m = m
	dc.path = binP
	dc.loaded = true
	dc.loadErr = nil
	if fi != nil {
		dc.lastMod = fi.ModTime()
		dc.lastSize = fi.Size()
	}
	dc.entries = int64(len(m))
}

// syncDirCacheLocked loads or recovers binP while caller holds both guard and dc.mu.
// The error it returns is the load failure kept in dc.loadErr: a caller that
// would act on the loaded map must not proceed past it.
func syncDirCacheLocked(dc *dirCache, downloadDir string) error {
	binP := binPath(downloadDir)
	needRecovery, err := loadDirCacheLocked(dc, downloadDir, binP)
	if err != nil {
		return err
	}
	if needRecovery {
		return recoverDamagedDirCacheLocked(dc, downloadDir, binP)
	}
	return nil
}

// recoverDamagedMessageInfo re-reads binP under the cross-process directory
// lock and, if it is still damaged there, rewrites it from every record that
// can still be read.
func recoverDamagedMessageInfo(downloadDir, binP string) (map[string]message_info.Compact, error) {
	defer guard(downloadDir)()

	m, err := message_info.ReadFromFile(binP)
	if !errors.Is(err, message_info.ErrDamaged) {
		return m, err
	}

	if m, err = message_info.Salvage(binP); err != nil {
		return nil, err
	}
	slog.Error("message_info damaged; rewriting it from the records that can be read",
		slog.String("path", binP), slog.Int("recordsSalvaged", len(m)))
	if rwErr := message_info.RewriteFile(binP, m); rwErr != nil {
		// The salvaged map is not a clean index while the garbage is still
		// on disk: a record appended after it would be unreachable on the
		// next read and lost at the next compaction. Return the failure so
		// the caller keeps the load error and the next load retries the
		// recovery before anything appends.
		return nil, fmt.Errorf("rewriting damaged message_info %s: %w", binP, rwErr)
	}
	return m, nil
}

// recoverDamagedDirCacheLocked re-reads binP under the cross-process directory
// lock and, if it is still damaged there, rewrites it from every record that
// can still be read. Caller must hold guard(downloadDir) and dc.mu.
func recoverDamagedDirCacheLocked(dc *dirCache, downloadDir, binP string) error {
	fi, statErr := os.Stat(binP)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			resetEmptyCacheLocked(dc, binP)
			return nil
		}
		dc.loadErr = fmt.Errorf("stat message_info %s: %w", binP, statErr)
		return dc.loadErr
	}
	m, err := recoverDamagedMessageInfo(downloadDir, binP)
	if err != nil {
		slog.Error("Failed to read message_info", slog.String("path", binP), slog.Any("error", err))
		dc.loadErr = fmt.Errorf("reading message_info %s: %w", binP, err)
		return dc.loadErr
	}
	if fi2, sErr := os.Stat(binP); sErr == nil {
		fi = fi2
	}
	applyLoadedMapLocked(dc, binP, m, fi)
	return nil
}

// legacyCacheFiles are the top-level files of the pre-message_info.bin
// layout that migrateOldCache supersedes and that no current code reads from
// an account cache: folder_index.json, replaced by the indexes/ directory,
// and an account-cache trained_message_ids.json, replaced by the ledger
// beside the configuration (train.MessageIDPath). The list is closed: a new
// legacy name is added here, deliberately, never by sweeping a pattern.
var legacyCacheFiles = []string{"folder_index.json", "trained_message_ids.json"}

func migrateOldCache(downloadDir, binP string) {
	oldIndex := filepath.Join(downloadDir, "message_index.json")
	if _, err := os.Stat(oldIndex); os.IsNotExist(err) {
		return
	}
	slog.Info("Migrating old cache to message_info.bin", slog.String("downloadDir", downloadDir))

	if err := os.MkdirAll(filepath.Dir(binP), 0700); err != nil {
		slog.Warn("failed to create migration directory", slog.Any("error", err))
	}

	entries := make(map[string]message_info.Compact)
	var entryCount int

	walkFn := func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || filepath.Ext(info.Name()) != ".eml" {
			return nil
		}
		id := info.Name()[:len(info.Name())-4]
		if id == "" {
			return nil
		}
		date, ok := dateFromPath(path)
		if !ok {
			return nil
		}
		entries[id] = message_info.Compact{Date: date}
		entryCount++
		return nil
	}

	if err := filepath.Walk(filepath.Join(downloadDir, "messages"), walkFn); err != nil {
		slog.Warn("failed to walk messages directory during migration", slog.Any("error", err))
	}

	if entryCount > 0 {
		if err := message_info.RewriteFile(binP, entries); err != nil {
			slog.Error("Failed to write migrated message_info", slog.Any("error", err))
			return
		}
	}

	// Only what this migration supersedes goes: the old index and the old
	// classifications, plus the closed list below. Never a sweep of *.json --
	// current files live in this same directory (cache_meta.json,
	// replied_cache.json, the trained_uids ledgers, splice_journal.json and
	// the rest), and a migration that never read them must not delete them.
	os.Remove(filepath.Join(downloadDir, "message_index.json"))
	os.RemoveAll(filepath.Join(downloadDir, "classifications"))
	for _, name := range legacyCacheFiles {
		os.Remove(filepath.Join(downloadDir, name))
	}

	slog.Info("Migration complete", slog.Int("entries", entryCount))
}

func lookupPath(downloadDir string, id email.ID) (string, error) {
	info, err := getCompactErr(downloadDir, id)
	if err != nil {
		return "", err
	}
	if info == nil {
		return "", fmt.Errorf("message %s %w", id, errNotInCache)
	}
	y := info.Date / 10000
	m := (info.Date / 100) % 100
	d := info.Date % 100
	datePath := fmt.Sprintf("%04d/%02d/%02d", y, m, d)
	return filepath.Join(downloadDir, "messages", datePath, string(id)+".eml"), nil
}

func getCompact(downloadDir string, id email.ID) *message_info.Compact {
	c, _ := getCompactErr(downloadDir, id)
	return c
}

// getCompactErr is getCompact with the load failure kept: a nil record with
// a nil error is a genuine miss, a non-nil error is an index that could not
// be read, and the caller must not treat the second as the first.
func getCompactErr(downloadDir string, id email.ID) (*message_info.Compact, error) {
	if err := ensureLoaded(downloadDir); err != nil {
		return nil, err
	}
	dc := getDirCache(downloadDir)
	dc.mu.RLock()
	defer dc.mu.RUnlock()
	if c, ok := dc.m[string(id)]; ok {
		return &c, nil
	}
	return nil, nil
}

func modifyCompact(downloadDir string, id email.ID, edit func(old *message_info.Compact) (message_info.Compact, bool, error)) error {
	defer guard(downloadDir)()
	dc := getDirCache(downloadDir)
	dc.mu.Lock()
	defer dc.mu.Unlock()
	if err := syncDirCacheLocked(dc, downloadDir); err != nil {
		return err
	}

	var oldPtr *message_info.Compact
	if c, ok := dc.m[string(id)]; ok {
		oldCopy := c
		oldPtr = &oldCopy
	}
	updated, write, err := edit(oldPtr)
	if err != nil || !write {
		return err
	}
	return writeCompactLocked(dc, downloadDir, id, updated)
}

func writeCompactLocked(dc *dirCache, downloadDir string, id email.ID, info message_info.Compact) error {
	p := binPath(downloadDir)
	if err := message_info.AppendToFile(p, string(id), info); err != nil {
		return fmt.Errorf("append message_info: %w", err)
	}
	dc.m[string(id)] = info
	dc.entries++
	if fi, err := os.Stat(p); err == nil {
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

func setCompact(downloadDir string, id email.ID, info message_info.Compact) error {
	return modifyCompact(downloadDir, id, func(_ *message_info.Compact) (message_info.Compact, bool, error) {
		return info, true, nil
	})
}

// guard acquires the cross-process cache lock. A failure is tolerated: the
// per-directory mutex still applies within this process.
func guard(downloadDir string) func() {
	release, err := dirlock.Guard(downloadDir)
	if err != nil {
		slog.Debug("cache lock unavailable, continuing with in-process lock only",
			slog.String("dir", downloadDir), slog.Any("error", err))
	}
	return release
}

// compactMapLocked requires the caller to hold dc.mu.
func compactMapLocked(downloadDir string, dc *dirCache) error {
	if dc.loadErr != nil {
		return dc.loadErr
	}
	p := binPath(downloadDir)
	if err := message_info.RewriteFile(p, dc.m); err != nil {
		return fmt.Errorf("compact message_info: %w", err)
	}
	dc.entries = int64(len(dc.m))
	if fi, err := os.Stat(p); err == nil {
		dc.lastMod = fi.ModTime()
		dc.lastSize = fi.Size()
	}
	slog.Info("Compacted message_info", slog.Int64("entries", dc.entries))
	return nil
}

// Read returns the cached body of msgID. It errors when the message has no
// cache entry or its file cannot be read.
func Read(account cachedir.Account, msgID email.ID) ([]byte, error) {
	downloadDir := account.Path()
	p, err := lookupPath(downloadDir, msgID)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// WithReader opens a cached message for streaming read. The file is closed
// when fn returns.
func WithReader(account cachedir.Account, msgID email.ID, fn func(io.Reader) error) error {
	downloadDir := account.Path()
	p, err := lookupPath(downloadDir, msgID)
	if err != nil {
		return err
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	return fn(f)
}

// Exists reports whether msgID has a cached body. A message with no cache entry
// reports false with no error; a stat failure other than "not exist" is
// returned.
func Exists(account cachedir.Account, msgID email.ID) (bool, error) {
	downloadDir := account.Path()
	p, err := lookupPath(downloadDir, msgID)
	if err != nil {
		if errors.Is(err, errNotInCache) {
			return false, nil
		}
		return false, err
	}
	_, err = os.Stat(p)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// restored is the record for a message whose body is being stored: a new
// one, or -- when the message is already indexed -- the old one with the new
// date. Storing a body again, as a re-download does, says nothing about the
// message: it used to reset the record and so dropped the user's override and
// the scan's evidence along with it.
func restored(old *message_info.Compact, date uint32) message_info.Compact {
	if old == nil {
		return message_info.Compact{Date: date}
	}
	c := *old
	c.Date = date
	return c
}

// Store writes a message body to the cache under the cache lock and records its
// received date, preserving the classification already indexed for it. Any
// cached parsed summary is dropped, since the body it described has been
// replaced.
func Store(account cachedir.Account, msgID email.ID, rawBytes []byte, receivedDate time.Time) error {
	downloadDir := account.Path()
	dateVal := uint32(receivedDate.Year()*10000 + int(receivedDate.Month())*100 + receivedDate.Day())
	dateDir := fmt.Sprintf("%04d/%02d/%02d", receivedDate.Year(), int(receivedDate.Month()), receivedDate.Day())
	dirPath := filepath.Join(downloadDir, "messages", dateDir)

	defer guard(downloadDir)()
	// Fail before writing the body when the index cannot be loaded: the
	// record that would name it can only be appended to a readable index,
	// and a body with no record is an orphan no listing shows.
	if err := ensureLoaded(downloadDir); err != nil {
		return err
	}
	if err := os.MkdirAll(dirPath, 0700); err != nil {
		return err
	}
	emlPath := filepath.Join(dirPath, string(msgID)+".eml")
	if err := dirlock.AtomicWrite(emlPath, rawBytes, 0600); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(dirPath, string(msgID)+".summary.json"))

	var staleDate uint32
	if err := modifyCompact(downloadDir, msgID, func(old *message_info.Compact) (message_info.Compact, bool, error) {
		if old != nil && old.Date != 0 && old.Date != dateVal {
			staleDate = old.Date
		}
		return restored(old, dateVal), true, nil
	}); err != nil {
		return err
	}
	if staleDate != 0 {
		y, m, d := staleDate/10000, (staleDate/100)%100, staleDate%100
		_ = os.Remove(filepath.Join(downloadDir, "messages", fmt.Sprintf("%04d/%02d/%02d", y, m, d), string(msgID)+".eml"))
	}
	return nil
}

func deleteCachedArtifacts(base string) bool {
	if base == "" {
		return false
	}
	emlPath := base + ".eml"
	removed := false
	if err := os.Remove(emlPath); err == nil {
		removed = true
	} else if !os.IsNotExist(err) {
		slog.Warn("failed to remove cached message", slog.String("path", emlPath), slog.Any("error", err))
	}
	_ = os.Remove(base + ".summary.json")
	_ = os.Remove(base + ".llm_summary.md")
	_ = os.Remove(base + ".llm_summary")
	return removed
}

// Delete removes msgID's cached body, its summaries and its index record. It is
// a no-op when nothing is cached.
func Delete(account cachedir.Account, msgID email.ID) error {
	_, err := DeleteBatch(account, []email.ID{msgID})
	return err
}

// DeleteBatch removes cached messages and their auxiliary summaries, updating message_info.
// It returns the number of successfully removed cached messages.
func DeleteBatch(account cachedir.Account, msgIDs []email.ID) (int, error) {
	downloadDir := account.Path()
	if downloadDir == "" || len(msgIDs) == 0 {
		return 0, nil
	}

	defer guard(downloadDir)()
	dc := getDirCache(downloadDir)
	dc.mu.Lock()
	defer dc.mu.Unlock()
	if err := syncDirCacheLocked(dc, downloadDir); err != nil {
		return 0, err
	}

	var deletedCount int
	changed := false
	for _, id := range msgIDs {
		c, ok := dc.m[string(id)]
		if ok {
			delete(dc.m, string(id))
			changed = true
		}
		var base string
		if ok {
			y := c.Date / 10000
			m := (c.Date / 100) % 100
			d := c.Date % 100
			datePath := fmt.Sprintf("%04d/%02d/%02d", y, m, d)
			base = filepath.Join(downloadDir, "messages", datePath, string(id))
		} else {
			base = filepath.Join(downloadDir, string(id))
		}
		if deleteCachedArtifacts(base) {
			deletedCount++
		}
	}
	if changed {
		if err := compactMapLocked(downloadDir, dc); err != nil {
			dc.loaded = false
			return deletedCount, err
		}
	}
	return deletedCount, nil
}

// StoreBatch batches message body writes and amortizes directory creation,
// directory locking, and message_info.bin append/compaction operations.
type StoreBatch struct {
	downloadDir string
	releaseLock func()
	dirsCreated map[string]bool
	entries     []message_info.Entry
	closed      bool
}

// NewStoreBatch initializes a bulk cache writer that acquires the cache lock
// and batches metadata index updates across multiple stored messages. It
// fails before any body is written when the message index cannot be loaded,
// as Store does: a body with no record is an orphan no listing shows.
func NewStoreBatch(account cachedir.Account) (*StoreBatch, error) {
	downloadDir := account.Path()
	if downloadDir == "" {
		return nil, errors.New("downloadDir cannot be empty")
	}
	release := guard(downloadDir)
	if err := ensureLoaded(downloadDir); err != nil {
		release()
		return nil, err
	}
	return &StoreBatch{
		downloadDir: downloadDir,
		releaseLock: release,
		dirsCreated: make(map[string]bool),
	}, nil
}

// Store atomically writes a message body to disk and buffers its metadata entry.
func (b *StoreBatch) Store(msgID email.ID, rawBytes []byte, receivedDate time.Time) error {
	if b.closed {
		return errors.New("store batch is closed")
	}
	dateVal := uint32(receivedDate.Year()*10000 + int(receivedDate.Month())*100 + receivedDate.Day())
	dateDir := fmt.Sprintf("%04d/%02d/%02d", receivedDate.Year(), int(receivedDate.Month()), receivedDate.Day())
	dirPath := filepath.Join(b.downloadDir, "messages", dateDir)
	if !b.dirsCreated[dirPath] {
		if err := os.MkdirAll(dirPath, 0700); err != nil {
			return err
		}
		b.dirsCreated[dirPath] = true
	}
	// A unique CreateTemp-based name (M6), not a fixed emlPath+".tmp": Store
	// can write to this same emlPath from a concurrent goroutine or process,
	// and two writers sharing one fixed temp name would interleave into a
	// truncated or mixed body.
	emlPath := filepath.Join(dirPath, string(msgID)+".eml")
	if err := dirlock.AtomicWrite(emlPath, rawBytes, 0600); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(dirPath, string(msgID)+".summary.json"))
	b.entries = append(b.entries, message_info.Entry{
		ID:      string(msgID),
		Compact: message_info.Compact{Date: dateVal},
	})
	return nil
}

// Close flushes all buffered metadata entries to message_info.bin, updates the
// in-memory directory cache, and releases the directory lock.
func (b *StoreBatch) Close() error {
	if b.closed {
		return nil
	}
	b.closed = true
	defer b.releaseLock()

	if len(b.entries) == 0 {
		return nil
	}

	dc := getDirCache(b.downloadDir)
	dc.mu.Lock()
	defer dc.mu.Unlock()
	if err := syncDirCacheLocked(dc, b.downloadDir); err != nil {
		return err
	}

	for i, e := range b.entries {
		if old, ok := dc.m[e.ID]; ok {
			b.entries[i].Compact = restored(&old, e.Compact.Date)
		}
	}
	p := binPath(b.downloadDir)
	if err := message_info.AppendBatchToFile(p, b.entries); err != nil {
		return fmt.Errorf("append message_info batch: %w", err)
	}

	for _, e := range b.entries {
		dc.m[e.ID] = e.Compact
		dc.entries++
	}
	if fi, err := os.Stat(p); err == nil {
		dc.lastMod = fi.ModTime()
		dc.lastSize = fi.Size()
	}

	ratio := float64(dc.entries-int64(len(dc.m))) / float64(dc.entries)
	if dc.entries > 1000 && ratio > 0.25 {
		if err := compactMapLocked(b.downloadDir, dc); err != nil {
			slog.Error("Failed to compact message_info in batch", slog.Any("error", err))
		}
	}
	return nil
}

func summaryPath(downloadDir string, msgID email.ID) (string, error) {
	emlPath, err := lookupPath(downloadDir, msgID)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(emlPath, ".eml") + ".llm_summary.md", nil
}

// HasSummary reports whether msgID has a cached LLM summary, accepting the
// legacy file name without the ".md" suffix too.
func HasSummary(account cachedir.Account, msgID email.ID) bool {
	downloadDir := account.Path()
	p, err := summaryPath(downloadDir, msgID)
	if err != nil {
		return false
	}
	if _, statErr := os.Stat(p); statErr == nil {
		return true
	}
	// Fallback to legacy path without .md
	legacy := strings.TrimSuffix(p, ".md")
	_, err = os.Stat(legacy)
	return err == nil
}

// ReadSummary returns msgID's cached LLM summary, falling back to the legacy
// file name. It errors when neither exists.
func ReadSummary(account cachedir.Account, msgID email.ID) (string, error) {
	downloadDir := account.Path()
	p, err := summaryPath(downloadDir, msgID)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(p)
	if err == nil {
		return string(data), nil
	}
	// Fallback to legacy .llm_summary
	legacy := strings.TrimSuffix(p, ".md")
	dataLegacy, errLegacy := os.ReadFile(legacy)
	if errLegacy != nil {
		return "", err
	}
	return string(dataLegacy), nil
}

// StoreSummary writes msgID's LLM summary into the cache, creating the
// directory if needed.
func StoreSummary(account cachedir.Account, msgID email.ID, summary string) error {
	downloadDir := account.Path()
	p, err := summaryPath(downloadDir, msgID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	return dirlock.AtomicWrite(p, []byte(summary), 0600)
}

func parsedSummaryPath(downloadDir string, msgID email.ID) (string, error) {
	emlPath, err := lookupPath(downloadDir, msgID)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(emlPath, ".eml") + ".summary.json", nil
}

// ReadParsedSummary reads cached parsed summary bytes for the message if present.
func ReadParsedSummary(account cachedir.Account, msgID email.ID) ([]byte, error) {
	downloadDir := account.Path()
	p, err := parsedSummaryPath(downloadDir, msgID)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// StoreParsedSummary writes cached parsed summary bytes atomically for the message.
func StoreParsedSummary(account cachedir.Account, msgID email.ID, data []byte) error {
	downloadDir := account.Path()
	p, err := parsedSummaryPath(downloadDir, msgID)
	if err != nil {
		return err
	}
	return dirlock.AtomicWrite(p, data, 0600)
}

func infoFromCompact(c message_info.Compact) *Info {
	y := c.Date / 10000
	m := (c.Date / 100) % 100
	d := c.Date % 100
	return &Info{
		Date:     time.Date(int(y), time.Month(m), int(d), 0, 0, 0, 0, time.UTC),
		Scanned:  c.Flags&message_info.FlagScanned != 0,
		Evidence: Evidence{Checks: Checks(c.Checks), BogoScore: c.BogoScore, Stamp: c.Stamp},
		Override: Override(c.Override),
		Flagged:  c.Flags&message_info.FlagFlagged != 0,
	}
}

func parsedSummaryPathFromCompact(downloadDir string, msgID email.ID, c message_info.Compact) string {
	y := c.Date / 10000
	m := (c.Date / 100) % 100
	d := c.Date % 100
	datePath := fmt.Sprintf("%04d/%02d/%02d", y, m, d)
	return filepath.Join(downloadDir, "messages", datePath, string(msgID)+".summary.json")
}

// ReadParsedSummaryAndInfo reads cached parsed summary bytes and metadata Info
// from a single index snapshot without redundant disk stats.
func ReadParsedSummaryAndInfo(account cachedir.Account, msgID email.ID) ([]byte, *Info, error) {
	downloadDir := account.Path()
	c, err := getCompactErr(downloadDir, msgID)
	if err != nil {
		return nil, nil, err
	}
	if c == nil {
		return nil, nil, fmt.Errorf("message %s not in cache", msgID)
	}
	p := parsedSummaryPathFromCompact(downloadDir, msgID, *c)
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, nil, err
	}
	return data, infoFromCompact(*c), nil
}

// GetInfo returns msgID's classification from the index. It errors when the
// message is not in the cache.
func GetInfo(account cachedir.Account, msgID email.ID) (*Info, error) {
	downloadDir := account.Path()
	c, err := getCompactErr(downloadDir, msgID)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, fmt.Errorf("message %s not in cache", msgID)
	}
	return infoFromCompact(*c), nil
}

// ForEachID calls fn for every cached message ID until fn returns true. The
// order is unspecified.
func ForEachID(account cachedir.Account, fn func(id email.ID) bool) {
	downloadDir := account.Path()
	ensureLoaded(downloadDir)
	dc := getDirCache(downloadDir)
	dc.mu.RLock()
	defer dc.mu.RUnlock()
	for id := range dc.m {
		if fn(email.ID(id)) {
			return
		}
	}
}

// ForgetAllEvidence drops every message's scan evidence, keeping the user's
// overrides, so the next scan judges each message afresh.
func ForgetAllEvidence(account cachedir.Account) error {
	downloadDir := account.Path()
	defer guard(downloadDir)()
	dc := getDirCache(downloadDir)
	dc.mu.Lock()
	defer dc.mu.Unlock()
	if err := syncDirCacheLocked(dc, downloadDir); err != nil {
		return err
	}

	next := make(map[string]message_info.Compact, len(dc.m))
	for id, c := range dc.m {
		next[id] = c.WithoutEvidence()
	}

	p := binPath(downloadDir)
	if err := message_info.RewriteFile(p, next); err != nil {
		return err
	}
	dc.m = next
	dc.entries = int64(len(next))
	if fi, sErr := os.Stat(p); sErr == nil {
		dc.lastMod = fi.ModTime()
		dc.lastSize = fi.Size()
	}
	return nil
}
