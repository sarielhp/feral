package transfer

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

// Removal is one message to take out of the source: its ID there and the
// SHA-256 (hex) of the bytes that reached the destination, empty if unknown.
type Removal struct {
	ID   email.ID
	Hash string
}

// Remover takes messages out of a folder of the source account once they are
// confirmed on the destination. What "out" means is the caller's: a server
// account moves them to its trash (TrashRemover's job in the caller, which
// knows where trash is), an mbox file deletes them (DeleteRemover). It is
// given whole batches, so a source that rewrites a file can do it once.
//
// It returns the messages it deliberately left in the source, such as one
// whose content shows it is not the message that was moved: nothing more is
// owed for them, but they were not moved either.
type Remover func(folder label.Folder, msgs []Removal) (kept []email.ID, err error)

// ErrLeftInPlace reports a message the Remover left in the source.
var ErrLeftInPlace = errors.New("left in the source: it is not the message that was moved")

// Options is how a Mover removes and reports.
type Options struct {
	// Remove takes moved messages out of the source. Nil makes the Mover
	// copy-only: Move refuses, and no journal is opened.
	Remove Remover
	// Defer holds removals until Flush, which makes one Remove call for all of
	// them: what an mbox source needs, since each call rewrites the file.
	Defer bool
	// Reporter receives journal recovery's progress; nil discards it.
	Reporter report.Reporter
}

// Item is one message to transfer: its source ID, its parsed form and raw
// bytes, and the destination folder chosen for it.
type Item struct {
	ID     email.ID
	Parsed *email.Email
	Raw    []byte
	Dest   label.Folder
}

// Stage is the step a transfer stopped at.
type Stage int

// The steps of a transfer, in order. StageNone means it did not stop.
const (
	StageNone Stage = iota
	StageEnsure
	StageUpload
	StageConfirm
	StageRemove
)

// Result is what happened to one Item.
type Result struct {
	// Existed is true when the message was already in the destination, so
	// nothing was uploaded.
	Existed bool
	// DestID is the message's ID on the destination, when the upload or copy
	// returned one.
	DestID email.ID
	// Failed is the step that failed, or StageNone.
	Failed Stage
	Err    error
}

// OK reports whether the transfer completed.
func (r Result) OK() bool { return r.Failed == StageNone }

func failed(stage Stage, err error) Result { return Result{Failed: stage, Err: err} }

// Mover transfers messages out of one source folder into folders of a
// destination account. It deduplicates on the destination by Message-ID
// (Subject+Date only when a side lacks one), so an upload is idempotent and a
// rerun after a crash never duplicates; and it removes a message from the
// source only after confirming it arrived, recording each confirmed message in
// a journal until it is removed.
type Mover struct {
	src, dst mailclient.MailClient
	source   label.Folder
	opts     Options
	dests    FolderCache
	ensured  map[label.Folder]bool
	journal  *Journal          // nil when copying, or when nothing may be recorded
	pending  []Removal         // confirmed and owed a removal, under Defer
	read     map[email.ID]bool // the source's read marks, once needed
}

// NewMover prepares a transfer from source on src to dst. With a Remover it
// opens the source account's journal and first finishes any removals an
// interrupted run left owed. Under --read-only or --dry-run on the source no
// journal is kept: removal is simulated there, and a journal would record a
// change that never happened.
func NewMover(src, dst mailclient.MailClient, source label.Folder, opts Options) (*Mover, error) {
	if opts.Reporter == nil {
		opts.Reporter = report.Discard()
	}
	m := &Mover{
		src: src, dst: dst, source: source, opts: opts,
		dests:   make(FolderCache),
		ensured: make(map[label.Folder]bool),
	}
	if opts.Remove == nil || !recordable(src) {
		return m, nil
	}
	j, err := OpenJournal(src.Config().AccountCache)
	if err != nil {
		return nil, fmt.Errorf("cross-account move refusing to run without its crash journal: %w", err)
	}
	m.journal = j
	Recover(j, opts.Remove, opts.Reporter)
	return m, nil
}

// RefuseReadOnlySource refuses a move (not a copy) whose source refuses
// server changes: uploading to the destination and then only simulating
// the removal from the source would leave a duplicate behind and report a
// move that never completed. Callers check it before uploading anything.
func RefuseReadOnlySource(src mailclient.MailClient) error {
	if src == nil || !mailclient.Refuses(src) {
		return nil
	}
	account := ""
	if cfg := src.Config(); cfg != nil {
		account = string(cfg.SelectedAccount)
	}
	return fmt.Errorf("the source account %s is read-only; nothing was moved", account)
}

// recordable reports whether the source account may have its journal written.
func recordable(src mailclient.MailClient) bool {
	cfg := src.Config()
	return cfg != nil && !cfg.AccountCache.IsZero() && !cfg.ReadOnly && !cfg.DryRun
}

// Close releases the journal, removing its file when nothing is owed.
func (m *Mover) Close() error {
	if m.journal == nil {
		return nil
	}
	return m.journal.Close()
}

// sourceMatchID returns itID only when source and destination are the same
// account, so IDs from another account's namespace never match destination IDs.
func (m *Mover) sourceMatchID(itID email.ID) email.ID {
	if SameAccount(m.src, m.dst) {
		return itID
	}
	return ""
}

// Copy puts it in its destination folder, unless a message the same as it is
// already there, and leaves the source alone.
func (m *Mover) Copy(it Item) Result {
	srcID := m.sourceMatchID(it.ID)
	if InDest(m.dst, it.Dest, srcID, it.Parsed, m.dests) {
		return Result{Existed: true}
	}
	if err := m.ensureDest(it.Dest); err != nil {
		return failed(StageEnsure, err)
	}
	destID, err := m.copyOrUpload(it)
	if err != nil {
		return failed(StageUpload, err)
	}
	m.dests.forClient(m.dst, it.Dest).Add(srcID, destID, it.Parsed)
	return Result{DestID: destID}
}

// Move puts it in its destination folder, confirms it arrived, and only then
// removes it from the source.
func (m *Mover) Move(it Item) Result {
	if m.opts.Remove == nil {
		return failed(StageRemove, errors.New("this transfer was opened copy-only"))
	}
	if err := m.ensureDest(it.Dest); err != nil {
		return failed(StageEnsure, err)
	}
	srcID := m.sourceMatchID(it.ID)
	exists := InDest(m.dst, it.Dest, srcID, it.Parsed, m.dests)
	hash := ContentHash(it.Raw)
	if hash == "" {
		return failed(StageConfirm, errors.New("missing source bytes"))
	}
	idx := m.dests.forClient(m.dst, it.Dest)
	destID, identical := idx.contents[hash]
	if exists && !identical {
		return failed(StageConfirm, fmt.Errorf("matching identity in %s but different or unverified bytes: %w", it.Dest, ErrLeftInPlace))
	}
	if !exists {
		var err error
		if destID, err = m.copyOrUpload(it); err != nil {
			return failed(StageUpload, err)
		}
		if destID == "" {
			if destID, err = m.confirmContent(it.Dest, hash); err != nil {
				return failed(StageConfirm, err)
			}
		}
		idx.Add(srcID, destID, it.Parsed)
		idx.contents[hash] = destID
	}

	removal := Removal{ID: it.ID, Hash: ContentHash(it.Raw)}
	if err := m.record(Entry{SourceFolder: m.source.String(), SourceID: string(it.ID), DestID: string(destID), DestFolder: it.Dest.String(), Hash: removal.Hash}); err != nil {
		return failed(StageRemove, fmt.Errorf("saving delivery receipt: %w", err))
	}
	if m.opts.Defer {
		m.pending = append(m.pending, removal)
		return Result{Existed: exists, DestID: destID}
	}
	kept, err := m.opts.Remove(m.source, []Removal{removal})
	// A source message the server no longer has is removed already, as
	// Recover treats it: the goal of the removal is met, and keeping the
	// journal entry would retry a gone message on every run.
	gone := errors.Is(err, mailclient.ErrMessageGone)
	if err != nil && !gone {
		return Result{Existed: exists, DestID: destID, Failed: StageRemove, Err: err}
	}
	m.forget(m.source.String(), string(it.ID))
	if len(kept) > 0 && !gone {
		return Result{Existed: exists, DestID: destID, Failed: StageRemove, Err: ErrLeftInPlace}
	}
	return Result{Existed: exists, DestID: destID}
}

// Flush makes the removals Defer held back, in one Remove call, and returns
// the IDs removed and those the Remover left in the source. On failure nothing
// is forgotten: the journal still owes every one, and the next Mover over this
// account finishes them.
func (m *Mover) Flush() (removed, kept []email.ID, err error) {
	if len(m.pending) == 0 {
		return nil, nil, nil
	}
	pending := m.pending
	m.pending = nil
	kept, err = m.opts.Remove(m.source, pending)
	if err != nil {
		return nil, nil, err
	}
	left := make(map[email.ID]bool, len(kept))
	for _, id := range kept {
		left[id] = true
	}
	pendingIDs := make([]string, len(pending))
	for i, r := range pending {
		pendingIDs[i] = string(r.ID)
		if !left[r.ID] {
			removed = append(removed, r.ID)
		}
	}
	m.forgetBatch(m.source.String(), pendingIDs)
	return removed, kept, nil
}

// A header match alone cannot authorize removal after an upload without an ID.
func (m *Mover) confirmContent(dest label.Folder, hash string) (email.ID, error) {
	delay := ConfirmRetryDelay
	for attempt := 0; attempt < MaxConfirmRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(delay)
			delay *= 2
		}
		idx, ok := buildFolderIndex(m.dst, dest)
		if id := idx.contents[hash]; ok && id != "" {
			return id, nil
		}
	}
	return "", fmt.Errorf("uploaded bytes not confirmed in %s: %w", dest, ErrLeftInPlace)
}

// ContentHash is the hex SHA-256 of a message's raw bytes, as a Removal and
// the journal carry it.
func ContentHash(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// record must persist the delivery receipt before the source can be removed.
func (m *Mover) record(e Entry) error {
	if m.journal != nil {
		return m.journal.RecordUpload(e)
	}
	return nil
}

func (m *Mover) forget(folder, id string) {
	if m.journal != nil {
		_ = m.journal.RecordDeleted(folder, id)
	}
}

func (m *Mover) forgetBatch(folder string, ids []string) {
	if m.journal != nil {
		_ = m.journal.RecordDeletedBatch(folder, ids)
	}
}

// ensureDest creates dest on the destination side once per Mover.
func (m *Mover) ensureDest(dest label.Folder) error {
	if m.ensured[dest] {
		return nil
	}
	if err := m.dst.EnsureLabelExists(dest); err != nil {
		return err
	}
	m.ensured[dest] = true
	return nil
}

// copyOrUpload copies within an account, or uploads to another, returning the
// message's ID on the destination side.
func (m *Mover) copyOrUpload(it Item) (email.ID, error) {
	if SameAccount(m.src, m.dst) {
		err := m.src.CopyEmail([]email.ID{it.ID}, m.source, it.Dest)
		if mailclient.IndexesCopies(m.src) {
			// The copy is a new message with an ID of its own, which this
			// client does not report: returning the source ID would record
			// an ID the destination folder does not hold. Return "" so Move
			// confirms by listing the destination instead.
			return "", err
		}
		return it.ID, err
	}
	destID, err := m.dst.UploadRawEmail(it.Raw, it.Dest)
	if err == nil && destID != "" {
		m.carryMarks(it.ID, destID)
	}
	return destID, err
}

// carryMarks gives an uploaded message the marks the source has on it: unread,
// and the star. A server files an upload as read, so new mail moved to another
// account was never seen as new there. A mark that cannot be set is reported,
// never a failed transfer. A file account's read state is feral's own record,
// in which old mail nobody opened here is unread, so nothing is carried from
// one.
func (m *Mover) carryMarks(srcID, destID email.ID) {
	cfg := m.src.Config()
	if cfg == nil || cfg.AccountCache.IsZero() || m.src.Capabilities().RemoveByDelete {
		return
	}
	if m.read == nil {
		m.read = cache.LoadReadState(cfg.AccountCache)
	}
	ids := []email.ID{destID}
	if !m.read[srcID] {
		if err := m.dst.MarkAsUnread(ids); err != nil {
			m.opts.Reporter.Warnf("%s arrived marked as read: %v\n", destID, err)
		}
	}
	if info, err := msg.GetInfo(cfg.AccountCache, srcID); err == nil && info.Flagged {
		if err := m.dst.SetFlagged(ids, true); err != nil {
			m.opts.Reporter.Warnf("%s arrived without its star: %v\n", destID, err)
		}
	}
}

func removalIDs(msgs []Removal) []email.ID {
	ids := make([]email.ID, len(msgs))
	for i, msg := range msgs {
		ids[i] = msg.ID
	}
	return ids
}

// Recover finishes the removals an interrupted run left in j, one batch per
// source folder, and drops each entry it completes. A batch that fails stays
// in the journal for the next run.
func Recover(j *Journal, remove Remover, rep report.Reporter) {
	pending := j.Pending()
	if len(pending) == 0 {
		return
	}
	rep.Warnf("Found %d uncompleted transfer(s) in journal from interrupted run. Resuming cleanup...", len(pending))
	byFolder := make(map[string][]Entry)
	var order []string
	for _, e := range pending {
		if !e.Verified {
			rep.Warnf("Holding legacy removal %s in %s without proof of delivery; verify both copies before retrying the move", e.SourceID, e.SourceFolder)
			continue
		}
		if _, seen := byFolder[e.SourceFolder]; !seen {
			order = append(order, e.SourceFolder)
		}
		byFolder[e.SourceFolder] = append(byFolder[e.SourceFolder], e)
	}
	for _, folder := range order {
		entries := byFolder[folder]
		msgs := make([]Removal, len(entries))
		for i, e := range entries {
			rep.Infof("Recovering: source %s was confirmed at dest %s in %s; deleting from %s...", e.SourceID, e.DestID, e.DestFolder, folder)
			msgs[i] = Removal{ID: email.ID(e.SourceID), Hash: e.Hash}
		}
		// A source the server no longer has is removed already: the run
		// that recorded it may have got as far as that, and the trash
		// been emptied since. Kept, it would fail every run from now on.
		_, err := remove(label.FromServer(folder), msgs)
		var partial *mailclient.PartialMoveError
		if errors.As(err, &partial) && len(msgs) > 1 {
			accepted := mailclient.AcceptedIDs(removalIDs(msgs), err)
			for _, id := range accepted {
				_ = j.RecordDeleted(folder, string(id))
			}
			rep.Warnf("Held %d failed removals in %s for individual reconciliation: %v", len(partial.Failed), folder, err)
			continue
		}
		if err != nil && !errors.Is(err, mailclient.ErrMessageGone) {
			rep.Warnf("Failed to delete %d message(s) from %s during journal recovery: %v", len(msgs), folder, err)
			continue
		}
		ids := make([]string, len(entries))
		for i, e := range entries {
			ids[i] = e.SourceID
		}
		_ = j.RecordDeletedBatch(folder, ids)
	}
}
