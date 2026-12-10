// Package followup records "remind me if no reply by ..." on mail the
// user sent, and lets a watcher say when nobody answered.
//
// A reminder is a record in <download_dir>/followups.json naming the sent
// message (its server ID and its Message-ID header), when it was sent and
// when the user wants chasing. Nothing on the server says a reminder is
// owed, so the record is the whole feature: a damaged file is an error
// and never an empty list, and a file a newer build wrote is refused
// rather than misread. What closes a reminder is a reply in the thread
// (package related): the checker removes it silently then. What a
// reminder that finds no reply does -- surface the sent message once, in
// a saved "Awaiting reply" view -- is the watcher's, not the record's.
//
// Nothing here reads the clock: every caller passes now.
package followup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/fileformat"
)

// FileName is the record's name in the download directory, beside
// snooze.json.
const FileName = "followups.json"

// AwaitingView is the saved result set surfaced reminders collect in: the
// virtual mailbox, in the account's cache, that holds the sent messages
// still waiting for a reply.
const AwaitingView = "Awaiting reply"

// Entry is one follow-up reminder on one sent message.
type Entry struct {
	Account string   `json:"account"`
	ID      email.ID `json:"id"`
	// MessageID is the sent message's Message-ID header: the name a
	// reply's References or In-Reply-To carries, which is how the thread
	// is found even when the server ID is among the candidates.
	MessageID email.HeaderID `json:"message_id,omitempty"`
	Subject   string         `json:"subject,omitempty"`
	// Sent is the sent message's Date; a reply counts only after it.
	Sent time.Time `json:"sent"`
	// Due is when the user wants to be reminded if nobody has replied.
	Due time.Time `json:"due"`
	// Created is when the reminder was recorded.
	Created time.Time `json:"created"`
	// Surfaced is set once the watcher has reported this reminder
	// unanswered, so it is reported once, not on every poll.
	Surfaced bool `json:"surfaced,omitempty"`
}

// IsDue reports whether the reminder's time has come.
func (e Entry) IsDue(now time.Time) bool { return !now.Before(e.Due) }

// Matches reports whether ref -- a message ID as the user typed it, full or
// short -- names the entry's message.
func (e Entry) Matches(ref string) bool { return email.IDMatches(e.ID, ref) }

func (e Entry) same(account string, id email.ID) bool {
	return strings.EqualFold(e.Account, account) && e.ID == id
}

// File is followups.json.
type File struct {
	Format  int     `json:"format,omitempty"` // see fileformat; absent means 1
	Entries []Entry `json:"entries"`
}

// Path names the record beneath a download directory.
func Path(downloadDir string) string { return filepath.Join(downloadDir, FileName) }

// Load reads the record. A missing file is an empty one; a file that does
// not parse, or that a newer build wrote, is an error.
func Load(downloadDir string) (*File, error) {
	data, err := readRecord(downloadDir)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return &File{}, nil
	}
	f := &File{}
	if err := json.Unmarshal(data, f); err != nil {
		return nil, fmt.Errorf("parse %s: %w (follow-up reminders are listed there; repair it rather than delete it)", Path(downloadDir), err)
	}
	if err := fileformat.Check(Path(downloadDir), f.Format); err != nil {
		return nil, err
	}
	return f, nil
}

// readRecord is Load's file read: the record's bytes, or nil (with no
// error) when there is no record yet.
func readRecord(downloadDir string) ([]byte, error) {
	if downloadDir == "" {
		return nil, errors.New("followup: no download directory configured")
	}
	data, err := os.ReadFile(Path(downloadDir))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("read %s: %w", Path(downloadDir), err)
	default:
		return data, nil
	}
}

// save writes the record atomically, entries in the order they come due.
func (f *File) save(downloadDir string) error {
	f.Format = fileformat.Current
	slices.SortStableFunc(f.Entries, func(a, b Entry) int { return a.Due.Compare(b.Due) })
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(f); err != nil {
		return fmt.Errorf("encode follow-up record: %w", err)
	}
	if err := dirlock.AtomicWrite(Path(downloadDir), buf.Bytes(), 0o600); err != nil {
		return fmt.Errorf("write follow-up record: %w", err)
	}
	return nil
}

// update is a read-modify-write of the record under its lock. The lock is
// held for the file alone, never across a request to a server. change
// reports whether it changed anything; nothing is written when it did not.
func update(downloadDir string, change func(f *File) bool) (err error) {
	// Deferred before the error check: a failed GuardFile still holds
	// its in-process mutex (dirlock degrades rather than fails), and
	// returning without releasing it hung every later writer.
	release, err := dirlock.GuardFile(Path(downloadDir))
	defer release()
	if err != nil {
		return err
	}
	var f *File
	if f, err = Load(downloadDir); err == nil && change(f) {
		err = f.save(downloadDir)
	}
	return err
}

// Put records e, replacing the account's reminder for the same message.
func Put(downloadDir string, e Entry) error {
	return update(downloadDir, func(f *File) bool {
		for i, old := range f.Entries {
			if old.same(e.Account, e.ID) {
				f.Entries[i] = e
				return true
			}
		}
		f.Entries = append(f.Entries, e)
		return true
	})
}

// Remove drops the account's reminder for id, if there is one.
func Remove(downloadDir, account string, id email.ID) error {
	return update(downloadDir, func(f *File) bool {
		return drop(f, func(e Entry) bool { return e.same(account, id) })
	})
}

// RemoveIfDue drops the account's reminder for id only if its Due matches
// due, so a reminder re-recorded to a later time is not deleted by a
// checker that decided on the old one.
func RemoveIfDue(downloadDir, account string, id email.ID, due time.Time) error {
	return update(downloadDir, func(f *File) bool {
		return drop(f, func(e Entry) bool { return e.same(account, id) && e.Due.Equal(due) })
	})
}

// drop removes every entry gone names, and reports whether any went.
func drop(f *File, gone func(Entry) bool) bool {
	kept := f.Entries[:0]
	for _, e := range f.Entries {
		if !gone(e) {
			kept = append(kept, e)
		}
	}
	changed := len(kept) != len(f.Entries)
	f.Entries = kept
	return changed
}

// MarkSurfaced flags the account's reminder for id as reported, so the
// watcher does not report it again next poll.
func MarkSurfaced(downloadDir, account string, id email.ID) error {
	_, err := markSurfaced(downloadDir, account, id, time.Time{}, false)
	return err
}

// MarkSurfacedIfDue is MarkSurfaced guarded on the Due the caller
// checked, for a checker that decided on a snapshot: it flags the
// reminder only if the record still holds that Due, so a reminder
// re-recorded to a later time while the check ran is not surfaced
// early. It reports whether the record holds the reminder at that Due
// now surfaced.
func MarkSurfacedIfDue(downloadDir, account string, id email.ID, due time.Time) (bool, error) {
	return markSurfaced(downloadDir, account, id, due, true)
}

func markSurfaced(downloadDir, account string, id email.ID, due time.Time, guardDue bool) (bool, error) {
	surfaced := false
	err := update(downloadDir, func(f *File) bool {
		for i := range f.Entries {
			e := &f.Entries[i]
			if !e.same(account, id) || (guardDue && !e.Due.Equal(due)) {
				continue
			}
			surfaced = true
			if e.Surfaced {
				return false
			}
			e.Surfaced = true
			return true
		}
		return false
	})
	return surfaced, err
}

// Relabel renames an account in the record, for `account rename`. It is
// idempotent: a rerun after a crash finds nothing left to rename.
func Relabel(downloadDir, from, to string) error {
	if downloadDir == "" || from == to {
		return nil
	}
	if _, err := os.Stat(Path(downloadDir)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	release, err := dirlock.GuardFile(Path(downloadDir))
	defer release()
	if err != nil {
		return err
	}
	f, err := Load(downloadDir)
	if err != nil {
		return err
	}
	changed := false
	for i := range f.Entries {
		if entry := &f.Entries[i]; strings.EqualFold(entry.Account, from) && entry.Account != to {
			entry.Account, changed = to, true
		}
	}
	if !changed {
		return nil
	}
	return f.save(downloadDir)
}

// Rekey renames one account's message IDs in the record through
// rename, for the Outlook immutable-ID migration: the record lives
// in the download directory, outside the account cache the migration
// rebuilds, so it is renamed under this record's own lock beside the
// cache swap. An entry rename does not map is dropped, as the
// migration drops every other store's untranslated IDs -- the server
// no longer holds that message under any ID the new cache knows.
func Rekey(downloadDir, account string, rename func(email.ID) (email.ID, bool)) error {
	return update(downloadDir, func(f *File) bool {
		changed := false
		kept := f.Entries[:0]
		for _, e := range f.Entries {
			if !strings.EqualFold(e.Account, account) {
				kept = append(kept, e)
				continue
			}
			newID, mapped := rename(e.ID)
			if !mapped {
				changed = true
				continue
			}
			if newID != e.ID {
				e.ID, changed = newID, true
			}
			kept = append(kept, e)
		}
		f.Entries = kept
		return changed
	})
}

// Select returns the entries each ref names, and the refs that name none.
// A ref matching several entries -- a short ID shared across accounts --
// selects them all; the caller says which it acted on. Refs are looked
// up by the two spellings IDMatches accepts -- the full ID and its
// short ID, both case-folded -- through one index over the entries.
func Select(entries []Entry, refs []string) (matched []Entry, unknown []string) {
	byRef := map[string][]int{}
	for i, e := range entries {
		for _, key := range []string{string(e.ID), string(email.ComputeShortID(e.ID))} {
			folded := strings.ToLower(key)
			byRef[folded] = append(byRef[folded], i)
		}
	}
	seen := map[int]bool{}
	for _, ref := range refs {
		hits := byRef[strings.ToLower(strings.TrimSpace(ref))]
		if len(hits) == 0 {
			unknown = append(unknown, ref)
			continue
		}
		for _, i := range hits {
			if !seen[i] {
				seen[i] = true
				matched = append(matched, entries[i])
			}
		}
	}
	return matched, unknown
}
