// Package draft is the local copy of every message being composed: one
// draft.eml per compose session under <root>/YYYY/MM/DD/N. It knows nothing
// about servers. The compose screen writes here on every edit and uploads to
// the account's Drafts folder separately, so a crash, a lost connection or a
// read-only session still leaves the text on disk.
package draft

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/localdir"
)

// FileName is the one file in a draft directory.
const FileName = "draft.eml"

// Root is where drafts live for a download directory: <downloadDir>/drafts.
// With no download directory it falls back to ~/.cache/feral/drafts, which
// is what the compose screen always used before -- derived from $HOME, so the
// test suite wrote hundreds of drafts into the developer's real cache.
func Root(downloadDir string) string {
	return localdir.Path(downloadDir, "drafts")
}

// Store is a drafts directory.
type Store struct {
	Root string
}

// Entry is one saved draft. ID is the path below the root without the file
// name ("2026/09/30/125"), which is how the drafts command names it.
type Entry struct {
	ID      string
	Path    string
	ModTime time.Time
	Size    int64
}

// Create allocates the next numbered directory for the day and writes raw
// into it, returning the file's path. The directory is claimed with an
// exclusive mkdir: two sessions reading the same highest number used to
// pick the same N, and the second write replaced the first session's draft.
func (s Store) Create(now time.Time, raw []byte) (string, error) {
	if cfg_g.LocalWritesForbidden() {
		return "", cfg_g.ErrLocalWriteForbidden
	}
	release, err := dirlock.Guard(s.Root)
	defer release()
	if err != nil {
		return "", err
	}
	dayDir := filepath.Join(s.Root,
		fmt.Sprintf("%d", now.Year()),
		fmt.Sprintf("%02d", now.Month()),
		fmt.Sprintf("%02d", now.Day()),
	)
	if mkdirErr := os.MkdirAll(dayDir, 0700); mkdirErr != nil {
		return "", mkdirErr
	}
	// Retain the high-water mark even after the day's last draft is deleted.
	counter := filepath.Join(s.Root, ".sequence", now.Format("20060102"))
	next := nextCounter(dayDir)
	data, err := os.ReadFile(counter)
	if err == nil {
		last, parseErr := strconv.Atoi(string(data))
		if parseErr != nil || last <= 0 || last+1 <= last {
			return "", fmt.Errorf("invalid draft counter %s", counter)
		}
		next = max(next, last+1)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	dir, err := claimDir(dayDir, next)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, FileName)
	if err := dirlock.AtomicWrite(counter, []byte(filepath.Base(dir)), 0600); err != nil {
		_ = os.Remove(dir)
		return "", err
	}
	if err := dirlock.AtomicWrite(path, raw, 0600); err != nil {
		_ = os.Remove(dir)
		return "", err
	}
	return path, nil
}

// claimDir creates dayDir/N for the first free N at or after start.
func claimDir(dayDir string, start int) (string, error) {
	for n := start; n < start+10000; n++ {
		dir := filepath.Join(dayDir, strconv.Itoa(n))
		err := os.Mkdir(dir, 0700)
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("no free draft slot under %s", dayDir)
}

// Revision identifies the bytes an editor actually opened or saved.
type Revision [sha256.Size]byte

// Version returns a draft's optimistic concurrency token.
func Version(raw []byte) Revision { return sha256.Sum256(raw) }

// ErrChanged means another editor changed or removed the draft.
var ErrChanged = errors.New("draft changed or was removed, reopen it before saving")

// lockRoot uses the same lock for allocation, rewrite and removal.
func lockRoot(path string) string {
	dir := filepath.Dir(path)
	for range 4 {
		if !isDigits(filepath.Base(dir)) {
			return filepath.Dir(path)
		}
		dir = filepath.Dir(dir)
	}
	return dir
}

// Write replaces an existing file atomically. Editors use Rewrite to
// require the revision they opened.
func Write(path string, raw []byte) error {
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return Rewrite(path, raw, Version(current))
}

// Rewrite checks the revision under the same lock as the replacement.
func Rewrite(path string, raw []byte, expected Revision) error {
	if cfg_g.LocalWritesForbidden() {
		return cfg_g.ErrLocalWriteForbidden
	}
	release, err := dirlock.Guard(lockRoot(path))
	defer release()
	if err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ErrChanged
	}
	if err != nil {
		return err
	}
	if Version(current) != expected {
		return ErrChanged
	}
	return dirlock.AtomicWrite(path, raw, 0600)
}

func nextCounter(dir string) int {
	files, err := os.ReadDir(dir)
	if err != nil {
		return 1
	}
	maxNum := 0
	for _, f := range files {
		if !f.IsDir() {
			continue
		}
		if num, err := strconv.Atoi(f.Name()); err == nil && num > maxNum {
			maxNum = num
		}
	}
	return maxNum + 1
}

// List returns every draft, newest first. A missing root is an empty list;
// a root that is not a directory, or a draft.eml that is one, is damaged
// state and an error. The root is resolved first, as Create and Resolve
// already work through a symlinked root: WalkDir alone would take the link
// itself for a file and return nothing.
func (s Store) List() ([]Entry, error) {
	root, err := filepath.EvalSymlinks(s.Root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	info, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("drafts root %s is not a directory", s.Root)
	}
	var entries []Entry
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if path == root && errors.Is(err, os.ErrNotExist) {
				return filepath.SkipAll
			}
			return err
		}
		if d.Name() != FileName {
			return nil
		}
		if d.IsDir() {
			return fmt.Errorf("draft file %s is a directory", path)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		id := idOf(root, path)
		entries = append(entries, Entry{
			ID:      id,
			Path:    filepath.Join(s.Root, filepath.FromSlash(id), FileName),
			ModTime: info.ModTime(),
			Size:    info.Size(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ModTime.After(entries[j].ModTime) })
	return entries, nil
}

func idOf(root, path string) string {
	rel, err := filepath.Rel(root, filepath.Dir(path))
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

// Resolve maps an ID as List reports it to the draft's path. It refuses an
// ID that would leave the root, and reports a missing draft as an error.
func (s Store) Resolve(id string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(strings.TrimSpace(id)))
	if clean == "." || clean == "" || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid draft id %q", id)
	}
	path := filepath.Join(s.Root, clean, FileName)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("draft %q: %w", id, err)
	}
	return path, nil
}

// Remove deletes a draft file and its directory when nothing else is in it.
// A path that is already gone is not an error.
func Remove(path string) error { return remove(path, nil) }

// RemoveRevision deletes only the copy this session last saw.
func RemoveRevision(path string, expected Revision) error { return remove(path, &expected) }

func remove(path string, expected *Revision) error {
	if path == "" {
		return nil
	}
	if cfg_g.LocalWritesForbidden() {
		return fmt.Errorf("draft %s: %w", path, cfg_g.ErrLocalWriteForbidden)
	}
	release, err := dirlock.Guard(lockRoot(path))
	defer release()
	if err != nil {
		return err
	}
	if expected != nil {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if Version(data) != *expected {
			return ErrChanged
		}
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(path)
	// A temporary file left by an interrupted Write is ours to clear.
	if leftovers, err := filepath.Glob(filepath.Join(parent, "."+FileName+".tmp-*")); err == nil {
		for _, l := range leftovers {
			_ = os.Remove(l)
		}
	}
	removeEmptyDateDirs(parent)
	return nil
}

// removeEmptyDateDirs removes dir -- a draft's numbered directory -- when it
// is empty, then the day, month and year directories above it while they
// are. Discarding the last draft of a day used to leave the day behind.
// Only directories named with digits are removed, so the climb stops at the
// drafts root whatever it is called.
func removeEmptyDateDirs(dir string) {
	for range 4 { // N, DD, MM, YYYY
		if !isDigits(filepath.Base(dir)) {
			return
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
			return
		}
		if os.Remove(dir) != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
