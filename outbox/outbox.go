// Package outbox provides an offline send queue: RFC822 messages spooled to
// disk when offline, when asynchronous queuing is requested, or to be sent at
// a later time.
//
// An entry is two files named by its ID: <id>.json (the Entry) and <id>.eml
// (the message). An entry to be sent now lives in the outbox directory itself
// and is format 1, with no format field, exactly as every earlier build wrote
// it. An entry with a due time (send_after) is format 2 and lives in the
// scheduled subdirectory: builds from before format 2 read only the outbox
// directory's own *.json files and never check a format, so one that found a
// scheduled entry beside the others would send it at once. The subdirectory is
// what keeps them from finding it; the format field is what refuses an entry
// in a format newer still.
//
// A message whose send may have happened -- the server failed or its answer
// was lost at the step that sends -- is held: it moves to the held
// subdirectory, which no flush sends from (older builds never read it
// either), until the user has checked Sent and released it or removed it.
package outbox

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/fileformat"
	"github.com/sarielhp/feral/localdir"
)

var seqCounter uint64

// EntryFormat is the newest entry format this build reads. Format 1 (the field
// absent) is sent by the next flush; format 2 carries a due time.
const EntryFormat = 2

// formatScheduled is the format of an entry with a due time.
const formatScheduled = 2

// scheduledSubdir holds the entries with a due time; see the package comment.
const scheduledSubdir = "scheduled"

// heldSubdir holds the entries whose send may have happened; see the package
// comment.
const heldSubdir = "held"

// Entry describes one spooled message in the outbox.
type Entry struct {
	ID        string    `json:"id"`
	Account   string    `json:"account"`
	Sender    string    `json:"sender,omitempty"`
	To        []string  `json:"to"`
	Subject   string    `json:"subject"`
	CreatedAt time.Time `json:"created_at"`
	Attempts  int       `json:"attempts"`
	LastError string    `json:"last_error,omitempty"`
	// Format is the entry's format; zero means 1.
	Format int `json:"format,omitempty"`
	// SendAfter is when the entry becomes due; zero means at once.
	SendAfter time.Time `json:"send_after,omitzero"`
	// Held is set on an entry listed from the held subdirectory: its last
	// send may have happened, so no flush sends it. Where the entry lives
	// says so; it is never stored.
	Held bool `json:"-"`
	// Damaged is set on an entry listed from a file this build could not
	// read -- truncated, unreadable, or naming another entry in its
	// metadata. It is shown under the ID its filename names and refused by
	// every send, never sent; like Held it is never stored.
	Damaged bool `json:"-"`
}

// Due reports whether a flush at now may send the entry.
func (e Entry) Due(now time.Time) bool {
	return e.SendAfter.IsZero() || !now.Before(e.SendAfter)
}

// TooNew reports whether a newer build wrote the entry, in a format this one
// does not read: it is shown, and refused, never sent.
func (e Entry) TooNew() bool { return e.Format > EntryFormat }

// FlushResult summarizes the transmission outcome for one queued entry.
type FlushResult struct {
	ID      string `json:"id"`
	Account string `json:"account"`
	Subject string `json:"subject"`
	Success bool   `json:"success"`
	Err     string `json:"err,omitempty"`
	// Held says the send may have happened and the entry was set aside.
	Held bool `json:"held,omitempty"`
}

// Dir returns the canonical outbox directory path for a download root.
func Dir(downloadDir string) string {
	return localdir.Path(downloadDir, "outbox")
}

func scheduledDir(dir string) string { return filepath.Join(dir, scheduledSubdir) }

func heldDir(dir string) string { return filepath.Join(dir, heldSubdir) }

// homes are the directories an entry may live in.
func homes(dir string) []string { return []string{dir, scheduledDir(dir), heldDir(dir)} }

func sanitizeID(id string) string {
	clean := filepath.Base(id)
	clean = strings.TrimSuffix(clean, ".json")
	clean = strings.TrimSuffix(clean, ".eml")
	return clean
}

// generateID names an entry by time, a per-process sequence and a random
// suffix. Time and sequence alone collided across processes: two sends in the
// same millisecond from two feral processes got the same ID, and the second
// atomic write replaced the first message.
func generateID(now time.Time) string {
	seq := atomic.AddUint64(&seqCounter, 1) % 10000
	var nonce [4]byte
	_, _ = rand.Read(nonce[:])
	return fmt.Sprintf("%s-%04d-%s", now.Format("20060102-150405.000"), seq, hex.EncodeToString(nonce[:]))
}

// reserveID claims a fresh ID by creating its metadata file exclusively, so no
// other writer can take the same name even if the random suffix repeated. An
// ID that names an entry in another of its directories is passed over too,
// since an ID is looked up in all of them.
func reserveID(dir string, others []string, now time.Time) (string, error) {
	for range 8 {
		id := generateID(now)
		taken, err := idTakenIn(others, id)
		if err != nil {
			return "", err
		}
		if taken {
			continue
		}
		f, err := os.OpenFile(filepath.Join(dir, id+".json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return id, f.Close()
	}
	return "", errors.New("could not allocate a unique outbox ID")
}

// idTakenIn reports whether id already names an entry in any of others. A
// stat failure other than "not there" is returned: reserving over an entry
// that could not be looked for would replace it.
func idTakenIn(others []string, id string) (bool, error) {
	for _, o := range others {
		taken, err := exists(filepath.Join(o, id+".json"))
		if err != nil {
			return false, err
		}
		if taken {
			return true, nil
		}
	}
	return false, nil
}

// Enqueue spools an outbound message into the outbox directory, to be sent by
// the next flush.
func Enqueue(dir, account string, to []string, subject string, raw []byte) (*Entry, error) {
	return EnqueueEntry(dir, Entry{Account: account, To: to, Subject: subject}, raw)
}

// EnqueueEntry spools raw with the account, recipients, subject and due time
// taken from e; the rest of e is filled in here. An entry with a due time goes
// to the scheduled subdirectory, in format 2.
func EnqueueEntry(dir string, e Entry, raw []byte) (*Entry, error) {
	home, format := dir, 0
	if !e.SendAfter.IsZero() {
		home, format = scheduledDir(dir), formatScheduled
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, fmt.Errorf("creating outbox directory: %w", err)
	}
	now := time.Now().UTC()
	id, err := reserveID(home, homes(dir), now)
	if err != nil {
		return nil, fmt.Errorf("reserving outbox entry: %w", err)
	}
	entry := &Entry{
		ID:        id,
		Account:   e.Account,
		Sender:    e.Sender,
		To:        e.To,
		Subject:   e.Subject,
		CreatedAt: now,
		Format:    format,
		SendAfter: e.SendAfter,
	}

	emlPath := filepath.Join(home, id+".eml")
	jsonPath := filepath.Join(home, id+".json")
	if err = dirlock.AtomicWrite(emlPath, raw, 0o600); err != nil {
		_ = os.Remove(jsonPath)
		return nil, fmt.Errorf("writing outbox payload: %w", err)
	}
	if err := writeMeta(home, id, *entry); err != nil {
		_ = os.Remove(emlPath)
		_ = os.Remove(jsonPath)
		return nil, fmt.Errorf("writing outbox metadata: %w", err)
	}
	return entry, nil
}

// errUnreadableDir marks a failure to read an outbox directory itself, as
// opposed to one damaged entry in a readable directory: List returns no
// entries for the first, and the entries with the failure for the second.
var errUnreadableDir = errors.New("reading outbox directory")

// List returns all queued entries in the outbox, every directory, ordered
// from oldest to newest, the held ones marked Held. An entry in a format newer
// than this build reads is listed, so it is seen, with TooNew set. An entry
// this build cannot read at all -- truncated, unreadable, or metadata naming
// another entry -- is likewise listed, marked Damaged under the ID its
// filename names, and List returns the failure alongside it: the entry is
// queued mail, and a listing that dropped it silently would strand it where
// a flush or an account rename never sees it. A flush that proceeds on such
// a listing reports the damaged entry as a failure and never sends it.
func List(dir string) ([]Entry, error) {
	var results []Entry
	var damaged []error
	for _, home := range homes(dir) {
		found, err := listIn(home)
		if err != nil {
			if errors.Is(err, errUnreadableDir) {
				return nil, err
			}
			damaged = append(damaged, err)
		}
		for i := range found {
			found[i].Held = home == heldDir(dir)
		}
		results = append(results, found...)
	}
	sort.Slice(results, func(i, j int) bool {
		return results[i].CreatedAt.Before(results[j].CreatedAt)
	})
	return results, errors.Join(damaged...)
}

// listIn reads the entries in one directory. Every *.json file yields an
// entry: a file that does not parse, cannot be read, or whose metadata names
// another entry yields a Damaged one under its filename's ID, and the
// failures are joined into the returned error. Only a file whose format says
// a newer build wrote it is listed without an error, by its ID and format
// alone. Failing to read the directory itself is fatal and marked
// errUnreadableDir.
func listIn(dir string) ([]Entry, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %s: %w", errUnreadableDir, dir, err)
	}
	var results []Entry
	var damaged []error
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		item, readErr := readListed(filepath.Join(dir, f.Name()))
		if readErr != nil {
			damaged = append(damaged, readErr)
		}
		results = append(results, item)
	}
	return results, errors.Join(damaged...)
}

// readListed reads one entry file for listing. An error means the entry is
// Damaged: it is still returned, under the ID its filename names, so the
// queued mail is seen. The one exception is a file in a format newer than
// this build reads, listed by ID and format alone with no error, as it
// always was.
func readListed(path string) (Entry, error) {
	id := sanitizeID(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return Entry{ID: id, Damaged: true}, fmt.Errorf("reading outbox entry %q: %w", id, err)
	}
	var item Entry
	parseErr := json.Unmarshal(data, &item)
	if parseErr != nil {
		var probe struct {
			Format int `json:"format"`
		}
		if json.Unmarshal(data, &probe) == nil && probe.Format > EntryFormat {
			return Entry{ID: id, Format: probe.Format}, nil
		}
		return Entry{ID: id, Damaged: true}, fmt.Errorf("parsing outbox entry %q: %w", id, parseErr)
	}
	if item.ID != id {
		return Entry{ID: id, Damaged: true}, fmt.Errorf("outbox entry %q: metadata id %q does not match its filename", id, item.ID)
	}
	return item, nil
}

// locate returns the directory holding the entry id: the held or scheduled
// subdirectory if it is there, else the outbox directory. A stat failure
// other than "not there" is returned rather than guessed past: falling back
// to the outbox directory would report a held or scheduled entry as absent
// (or read a namesake there) when its directory merely could not be looked
// in.
func locate(dir, id string) (string, error) {
	for _, home := range []string{heldDir(dir), scheduledDir(dir)} {
		there, err := exists(filepath.Join(home, id+".json"))
		if err != nil {
			return "", fmt.Errorf("checking outbox entry %q in %s: %w", id, home, err)
		}
		if there {
			return home, nil
		}
	}
	return dir, nil
}

// exists reports whether path is there. Only os.ErrNotExist means absent;
// any other failure -- permission denied, a loop, a name too long -- is
// returned, never read as absence.
func exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func readMeta(dir, cleanID string) (*Entry, string, error) {
	home, err := locate(dir, cleanID)
	if err != nil {
		return nil, "", err
	}
	jsonPath := filepath.Join(home, cleanID+".json")
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		return nil, "", fmt.Errorf("reading outbox entry %q: %w", cleanID, err)
	}
	var probe struct {
		Format int `json:"format"`
	}
	if json.Unmarshal(data, &probe) == nil {
		if tooNew := fileformat.CheckAt(jsonPath, probe.Format, EntryFormat); tooNew != nil {
			return nil, "", tooNew
		}
	}
	var item Entry
	if unmarshalErr := json.Unmarshal(data, &item); unmarshalErr != nil {
		return nil, "", fmt.Errorf("parsing outbox entry %q: %w", cleanID, unmarshalErr)
	}
	// Metadata naming another entry is damaged: writeMeta would otherwise
	// write the updated entry to the internal id's filename, overwriting a
	// different entry that was never read.
	if item.ID != cleanID {
		return nil, "", fmt.Errorf("outbox entry %q: metadata id %q does not match its filename", cleanID, item.ID)
	}
	return &item, home, nil
}

// Get returns the metadata entry and raw RFC822 payload for a specific ID. An
// entry in a format newer than this build reads is refused.
func Get(dir, id string) (*Entry, []byte, error) {
	cleanID := sanitizeID(id)
	item, home, err := readMeta(dir, cleanID)
	if err != nil {
		return nil, nil, err
	}
	raw, err := os.ReadFile(filepath.Join(home, cleanID+".eml"))
	if err != nil {
		return nil, nil, fmt.Errorf("reading outbox payload %q: %w", cleanID, err)
	}
	return item, raw, nil
}

// Remove deletes an outbox entry and its associated raw message payload,
// wherever it is.
func Remove(dir, id string) error {
	cleanID := sanitizeID(id)
	for _, home := range homes(dir) {
		for _, ext := range []string{".json", ".eml"} {
			if err := os.Remove(filepath.Join(home, cleanID+ext)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

// RecordAttempt updates the retry counter and last error message for an entry.
func RecordAttempt(dir, id string, attemptErr error) error {
	cleanID := sanitizeID(id)
	item, home, err := readMeta(dir, cleanID)
	if err != nil {
		return err
	}
	item.Attempts++
	item.LastError = ""
	if attemptErr != nil {
		item.LastError = attemptErr.Error()
	}
	return writeMeta(home, cleanID, *item)
}

// writeMeta writes an entry's metadata to cleanID's file in home -- the file
// the entry was read from, named by the caller, never by the entry's own ID:
// metadata that named another entry (refused by readMeta, but not every
// caller reads first) must not redirect the write onto its neighbour.
func writeMeta(home, cleanID string, item Entry) error {
	data, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling outbox metadata: %w", err)
	}
	return dirlock.AtomicWrite(filepath.Join(home, cleanID+".json"), data, 0o600)
}

// Relabel moves every queued entry for the account from to the account to,
// so a queued message is still sent from the account after it is renamed. It
// returns how many entries it changed, and is idempotent. An entry in a format
// newer than this build reads is refused rather than rewritten, which would
// drop whatever that format added.
func Relabel(dir, from, to string) (int, error) {
	release, err := dirlock.Guard(dir)
	if release != nil {
		defer release()
	}
	if err != nil {
		return 0, fmt.Errorf("locking outbox %s: %w", dir, err)
	}
	entries, err := List(dir)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, item := range entries {
		home, locErr := locate(dir, sanitizeID(item.ID))
		if locErr != nil {
			return changed, locErr
		}
		// An entry this build could not read names no account it can trust.
		if item.TooNew() && (item.Account == "" || strings.EqualFold(item.Account, from)) {
			return changed, fileformat.CheckAt(filepath.Join(home, sanitizeID(item.ID)+".json"), item.Format, EntryFormat)
		}
		if !strings.EqualFold(item.Account, from) || item.Account == to {
			continue
		}
		item.Account = to
		if err := writeMeta(home, sanitizeID(item.ID), item); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

// Hold sets the entry id aside: its send may have happened, so no flush may
// send it again until Release. The payload moves first (see moveEntry), so a
// crash between the two renames leaves the metadata where it was with no
// payload beside it: a flush lists it and refuses it, but cannot send it.
func Hold(dir, id string) error {
	return moveEntry(dir, sanitizeID(id), heldDir(dir))
}

// Release returns a held entry to be sent by the next flush: to the outbox
// directory, or to the scheduled subdirectory if it carries a due time, as
// EnqueueEntry would have placed it.
func Release(dir, id string) error {
	cleanID := sanitizeID(id)
	home, err := locate(dir, cleanID)
	if err != nil {
		return err
	}
	if home != heldDir(dir) {
		return fmt.Errorf("outbox entry %q is not held", cleanID)
	}
	item, _, err := readMeta(dir, cleanID)
	if err != nil {
		return err
	}
	to := dir
	if !item.SendAfter.IsZero() {
		to = scheduledDir(dir)
	}
	return moveEntry(dir, cleanID, to)
}

// moveEntry renames the entry's two files from where it lives into to. It
// refuses when either destination file already exists, rather than renaming
// over an entry that was never read. The payload (.eml) moves before the
// metadata (.json): a failure or crash after the first rename leaves the
// metadata in the source directory with no payload beside it, which no flush
// can send, and a failed second rename undoes the first so the entry stays
// whole where it was and the move can be retried.
func moveEntry(dir, cleanID, to string) error {
	from, err := locate(dir, cleanID)
	if err != nil {
		return err
	}
	if from == to {
		return nil
	}
	if err := os.MkdirAll(to, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", to, err)
	}
	for _, ext := range []string{".json", ".eml"} {
		dest := filepath.Join(to, cleanID+ext)
		there, statErr := exists(dest)
		if statErr != nil {
			return fmt.Errorf("checking outbox entry %q destination %s: %w", cleanID, dest, statErr)
		}
		if there {
			return fmt.Errorf("outbox entry %q already exists in %s", cleanID, to)
		}
	}
	emlFrom, emlTo := filepath.Join(from, cleanID+".eml"), filepath.Join(to, cleanID+".eml")
	if err := os.Rename(emlFrom, emlTo); err != nil {
		return fmt.Errorf("moving outbox entry %q: %w", cleanID, err)
	}
	if err := os.Rename(filepath.Join(from, cleanID+".json"), filepath.Join(to, cleanID+".json")); err != nil {
		if undoErr := os.Rename(emlTo, emlFrom); undoErr != nil {
			return fmt.Errorf("moving outbox entry %q: %w (could not undo the payload move: %v)", cleanID, err, undoErr)
		}
		return fmt.Errorf("moving outbox entry %q: %w", cleanID, err)
	}
	return nil
}
