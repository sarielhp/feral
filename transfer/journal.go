package transfer

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/fileformat"
)

// JournalFile is the journal's name in the source account's cache. cache/meta
// and outlookids look for it by this name.
const JournalFile = "splice_journal.json"

// JournalFormat is the journal's own file format. Format 1 had one source
// folder for the whole file and keyed entries by message ID alone, so a run
// over another folder of the same account recovered the first run's entries
// against the wrong folder. Format 2 records the source folder in each entry
// and keys by (folder, ID). Format 3 records proof of delivery. Entries
// from earlier builds require a fresh verification before removal.
const JournalFormat = 3

// Entry is a message confirmed on the destination and not yet removed from
// its source.
type Entry struct {
	SourceFolder string `json:"source_folder"`
	SourceID     string `json:"source_id"`
	DestID       string `json:"dest_id"`
	DestFolder   string `json:"dest_folder"`
	// Hash is the SHA-256 of the bytes that were uploaded. A source whose IDs
	// can change under it -- an mbox file, where a duplicate Message-ID's -N
	// suffix depends on what precedes it -- removes a message only if it still
	// hashes to this, so recovery never deletes a copy that was not uploaded.
	Hash string `json:"hash,omitempty"`
	// Older writers accepted ambiguous header matches. Never replay those removals.
	Verified bool `json:"verified,omitempty"`
}

func entryKey(folder, id string) string { return folder + "\n" + id }

// Journal is the crash record of a move between accounts: an entry is written
// once a message is confirmed on the destination, and dropped once it is gone
// from the source. An entry left behind is a removal an interrupted run never
// made, which Recover finishes.
type Journal struct {
	mu      sync.Mutex
	path    string
	Format  int              `json:"format"`
	Entries map[string]Entry `json:"entries"`
}

// journalFile is the shape on disk across formats: format 1 kept the source
// folder once, at the top.
type journalFile struct {
	Format       int              `json:"format,omitempty"`
	SourceFolder string           `json:"source_folder,omitempty"`
	Entries      map[string]Entry `json:"entries"`
}

// OpenJournal loads the journal in the account's cache, or starts an empty
// one. A damaged journal is an error, never an empty one: an empty journal
// would forget removals that are owed.
func OpenJournal(acct cachedir.Account) (*Journal, error) {
	fp := filepath.Join(acct.Path(), JournalFile)
	j := &Journal{path: fp, Format: JournalFormat, Entries: make(map[string]Entry)}
	release, err := dirlock.GuardFile(fp)
	if release != nil {
		defer release()
	}
	if err != nil {
		return nil, fmt.Errorf("lock splice journal %q: %w", fp, err)
	}
	entries, err := readJournalEntries(fp)
	if err != nil {
		return nil, err
	}
	j.Entries = entries
	return j, nil
}

// readJournalEntries reads the journal file at fp as the entries map it
// records, or an empty map when there is no file yet. The caller holds the
// file lock when it means to act on the answer.
func readJournalEntries(fp string) (map[string]Entry, error) {
	entries := make(map[string]Entry)
	data, err := os.ReadFile(fp)
	if errors.Is(err, os.ErrNotExist) {
		return entries, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read splice journal %q: %w", fp, err)
	}
	var onDisk journalFile
	if err := json.Unmarshal(data, &onDisk); err != nil {
		return nil, fmt.Errorf("failed to parse existing splice journal %q: %w", fp, err)
	}
	if err := fileformat.CheckAt(fp, onDisk.Format, JournalFormat); err != nil {
		return nil, err
	}
	for key, e := range onDisk.Entries {
		if onDisk.Format < 3 {
			e.Verified = false
		}
		if onDisk.Format < 2 {
			// Format 1: keyed by source ID, one folder for all.
			e.SourceFolder = onDisk.SourceFolder
			if e.SourceID == "" {
				e.SourceID = key
			}
		}
		entries[entryKey(e.SourceFolder, e.SourceID)] = e
	}
	return entries, nil
}

// RecordUpload records that e's message is confirmed on the destination.
// It is one read-modify-write under the file lock, re-reading the file
// first: two journals over one account (two processes, or two movers) must
// not lose each other's entries by overwriting the file with the snapshot
// each took when it was opened.
func (j *Journal) RecordUpload(e Entry) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	release, err := dirlock.GuardFile(j.path)
	if release != nil {
		defer release()
	}
	if err != nil {
		return err
	}
	entries, err := readJournalEntries(j.path)
	if err != nil {
		return err
	}
	e.Verified = true
	entries[entryKey(e.SourceFolder, e.SourceID)] = e
	j.Entries = entries
	return j.save()
}

// RecordDeleted drops the entry for id in folder once it is gone from the
// source, and removes the file when nothing is left.
func (j *Journal) RecordDeleted(folder, id string) error {
	return j.RecordDeletedBatch(folder, []string{id})
}

// RecordDeletedBatch drops every id in folder once gone from the source, and
// removes the file when nothing is left. Like RecordUpload it re-reads the
// file under the lock before applying the change.
func (j *Journal) RecordDeletedBatch(folder string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	release, err := dirlock.GuardFile(j.path)
	if release != nil {
		defer release()
	}
	if err != nil {
		return err
	}
	entries, err := readJournalEntries(j.path)
	if err != nil {
		return err
	}
	for _, id := range ids {
		delete(entries, entryKey(folder, id))
	}
	j.Entries = entries
	if len(entries) == 0 {
		return j.removeFile()
	}
	return j.save()
}

// Pending is every entry still owed a removal, in a stable order.
func (j *Journal) Pending() []Entry {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]Entry, 0, len(j.Entries))
	for _, e := range j.Entries {
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(a.SourceFolder, b.SourceFolder), cmp.Compare(a.SourceID, b.SourceID))
	})
	return out
}

func (j *Journal) save() error {
	j.Format = JournalFormat
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return dirlock.AtomicWrite(j.path, data, 0o600)
}

// Close removes the journal file if nothing is owed. It re-reads the file
// under the lock first, so closing one journal cannot remove another
// writer's entries recorded since this one was opened.
func (j *Journal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	release, err := dirlock.GuardFile(j.path)
	if release != nil {
		defer release()
	}
	if err != nil {
		return err
	}
	entries, err := readJournalEntries(j.path)
	if err != nil {
		return err
	}
	j.Entries = entries
	if len(entries) > 0 {
		return nil
	}
	return j.removeFile()
}

// removeFile deletes the journal file; one already gone is not an error.
func (j *Journal) removeFile() error {
	if err := os.Remove(j.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
