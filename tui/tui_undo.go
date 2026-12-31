package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/snooze"
	"github.com/sarielhp/feral/spam"
)

// Undo for the list's moves: archive, delete to trash, mark as spam and a
// move to a folder each file messages somewhere the server can move them back
// from, so z moves them back. The session keeps the last undoStackDepth
// actions; nothing is written down, so nothing survives a restart.
//
// An entry is recorded when the server has accepted the action -- from its
// done message, never at the key -- and holds only what moved. Undo moves the
// messages back through the same client decorators the action used, so the
// folder index is reconciled where every move reconciles it
// (CheckingMailClient), and restores by hand only what the action changed by
// hand: delete and spam drop the cached copy, and with it the user's spam
// override, which undo downloads again and puts back; a spam mark also
// trained bogofilter, which undo unregisters as many times as it registered.
//
// What cannot be moved back stands on the stack as a final entry, so z says
// so instead of silently reaching past it to an older action: a sent message,
// a blocked sender (a rule change), a move into another account, an Outlook
// account whose message IDs change on every move.

// undoKey undoes the last move. u is unspam, and z is Gmail's undo key.
const undoKey = "z"

// undoStackDepth is how many actions the session can undo.
const undoStackDepth = 10

// undoBatch is what one account's part of an action moved, from to into
// from: from is where the action put the messages and to where they were,
// which is where undo returns them.
type undoBatch struct {
	// client acted; account names it, and undo acts through the client of
	// that name, which is this one while the session still has it.
	client  mailclient.MailClient
	account string
	from    label.Folder
	to      label.Folder
	ids     []email.ID
	// overrides is each message's spam override, none included, before an
	// action that set one or dropped the cached copy along with its record.
	overrides map[email.ID]msg.Override
	// training is what a spam mark taught bogofilter about each message,
	// which undo takes back once the message is out of the spam folder.
	training map[email.ID]spam.Training
	// flagged is each message's flag state before a flag change, set
	// only on a flag batch: undo sets the flag back to it, message by
	// message, and moves nothing.
	flagged map[email.ID]bool
	// folder is a flag batch's folder when the flag was set, the folder
	// undoRefusal checks against the locked and read-only folders: a
	// flag batch names no from/to, and the folder on screen when z is
	// pressed need not be the one the messages are in.
	folder string
	// approvedSender and approvedAdded are a screener approval (y in the
	// Screener view): the approved address, and whether that approval
	// added it to approved_senders. Undo moves the messages back to the
	// Screener folder and removes the approval only when it added it.
	approvedSender string
	approvedAdded  bool
	// snoozeRoot, when non-empty, is the download directory whose snooze
	// record this move wrote: undo moves the message back first and only
	// then withdraws the record, since the record is what brings it back.
	snoozeRoot string
	// blocked says why this batch cannot be moved back, or is empty.
	blocked string
}

// undoEntry is one action on the stack.
type undoEntry struct {
	verb    string // "Archived", "Deleted", "Marked as spam", "Moved"
	batches []undoBatch
	// final says why the action cannot be undone; empty when it can.
	final string
	// count is how many messages a final entry concerned.
	count int
}

func (e undoEntry) size() int {
	if e.final != "" {
		return e.count
	}
	n := 0
	for _, b := range e.batches {
		n += len(b.ids)
	}
	return n
}

// title names the action in the status line: "Archived 3", or a final
// entry's verb alone ("Sent a message").
func (e undoEntry) title() string {
	if n := e.size(); n > 0 && e.final == "" {
		return fmt.Sprintf("%s %d", e.verb, n)
	}
	return e.verb
}

type undoDoneMsg struct {
	title string
	err   error
	// batches is what the undo reversed, for triage to step back onto a
	// message restored into its folder.
	batches []undoBatch
}

// newUndoBatch records that cl moved ids from to into from. An account
// whose IDs change on every move (an Outlook cache still keyed by Graph's
// default IDs) cannot be undone: the IDs recorded name nothing afterwards.
func newUndoBatch(cl mailclient.MailClient, from, to label.Folder, ids []email.ID) undoBatch {
	b := undoBatch{client: cl, from: from, to: to, ids: ids}
	if cl == nil || cl.Config() == nil {
		return b
	}
	cfg := cl.Config()
	b.account = string(cfg.SelectedAccount)
	if cl.Capabilities().IDsChangeOnMove {
		b.blocked = "Outlook message IDs change on a move (utils cache outlook-ids keeps them)"
	}
	return b
}

// priorOverrides reads the override of each cached message an action is about
// to change or drop from the cache. No override is recorded as such: a spam
// mark sets one, and undo has to take it away again.
func priorOverrides(account cachedir.Account, ids []email.ID) map[email.ID]msg.Override {
	out := make(map[email.ID]msg.Override, len(ids))
	for _, id := range ids {
		if info, err := msg.GetInfo(account, id); err == nil {
			out[id] = info.Override
		}
	}
	return out
}

// recordUndo puts an action on the stack and returns what the status line
// adds to its report of it. Only the latest action on a message can be
// undone: an older entry forgets the messages a newer one moved again, since
// moving them back from where it left them would act on a stale location.
func (m *tuiModel) recordUndo(e undoEntry) string {
	e.batches = movedBatches(e.batches)
	for _, b := range e.batches {
		if b.blocked != "" {
			e.final, e.count = b.blocked, e.size()
		}
	}
	if e.final == "" && e.size() == 0 {
		return ""
	}
	for _, b := range e.batches {
		keys := make([]email.ID, len(b.ids))
		for i, id := range b.ids {
			keys[i] = scopedID(b.account, id)
		}
		m.forgetUndo(keys)
	}
	m.undoStack = append(m.undoStack, e)
	if len(m.undoStack) > undoStackDepth {
		m.undoStack = m.undoStack[len(m.undoStack)-undoStackDepth:]
	}
	if e.final != "" {
		return " — cannot be undone: " + e.final
	}
	return " — " + m.keyHint(m.screenGroup(), "undo") + " to undo"
}

// reportUndoable records a single message's action, when it moved, and says
// so in the status line.
func (m *tuiModel) reportUndoable(verb string, b *undoBatch) {
	if b == nil {
		return
	}
	e := undoEntry{verb: verb, batches: []undoBatch{*b}}
	if note := m.recordUndo(e); note != "" {
		m.saveStatus = e.title() + note
		m.saveStatusTime = time.Now()
	}
}

// movedBatches drops the batches that moved nothing: an empty one, or one
// whose messages were already where the action filed them. A blocked batch
// stays whatever its folders: across accounts the names may well match.
func movedBatches(batches []undoBatch) []undoBatch {
	kept := batches[:0:0]
	for _, b := range batches {
		if len(b.ids) == 0 {
			continue
		}
		// A flag batch names no folders, so from and to compare equal:
		// it stands on its flagged map instead.
		if len(b.flagged) == 0 && b.blocked == "" && strings.EqualFold(b.from.String(), b.to.String()) {
			continue
		}
		kept = append(kept, b)
	}
	return kept
}

// recordFinal stands an action on count messages that cannot be undone on the
// stack and returns the status line's note of it; ids are the messages it
// moved, which no older entry knows the place of any more. An action that
// did nothing records nothing.
func (m *tuiModel) recordFinal(verb, why string, ids []email.ID, count int) string {
	if count == 0 {
		return ""
	}
	m.forgetUndo(ids)
	return m.recordUndo(undoEntry{verb: verb, final: why, count: count})
}

// forgetUndo drops ids from every entry: something other than an undoable
// action moved them, so no entry knows where they are.
func (m *tuiModel) forgetUndo(ids []email.ID) {
	if len(ids) == 0 || len(m.undoStack) == 0 {
		return
	}
	gone := make(map[email.ID]bool, len(ids))
	for _, id := range ids {
		gone[id] = true
	}
	kept := m.undoStack[:0]
	for _, e := range m.undoStack {
		if e.final == "" {
			e.batches = withoutIDs(e.batches, gone)
			if e.size() == 0 {
				continue
			}
		}
		kept = append(kept, e)
	}
	m.undoStack = kept
}

// withoutIDs returns batches less the ids in gone, dropping a batch emptied.
func withoutIDs(batches []undoBatch, gone map[email.ID]bool) []undoBatch {
	out := make([]undoBatch, 0, len(batches))
	for _, b := range batches {
		ids := make([]email.ID, 0, len(b.ids))
		for _, id := range b.ids {
			if !gone[id] && !gone[scopedID(b.account, id)] {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			b.ids = ids
			out = append(out, b)
		}
	}
	return out
}

// undoLast undoes the action on top of the stack. A final entry is taken off
// with a note of why it stays done, so the next z reaches the one beneath.
func (m *tuiModel) undoLast() (tea.Model, tea.Cmd) {
	if len(m.undoStack) == 0 {
		return m, m.undoStatus("Nothing to undo")
	}
	top := m.undoStack[len(m.undoStack)-1]
	if top.final != "" {
		m.undoStack = m.undoStack[:len(m.undoStack)-1]
		return m, m.undoStatus(fmt.Sprintf("Cannot undo %s: %s", top.title(), top.final))
	}
	if why := m.undoRefusal(top); why != "" {
		if m.isAccountReadOnly() {
			m.err, m.showError = nil, false
			m.saveStatus = why
			m.saveStatusTime = time.Now()
			return m, nil
		}
		m.err = errors.New(why)
		m.showError = true
		return m, nil
	}
	m.undoStack = m.undoStack[:len(m.undoStack)-1]
	m.undoSpamBanner = ""
	m.saveStatus = "Undoing: " + top.title() + "..."
	m.saveStatusTime = time.Now()
	return m, func() tea.Msg {
		var errs []error
		for _, b := range top.batches {
			if err := m.reverseBatch(b); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", b.account, err))
			}
		}
		return undoDoneMsg{title: top.title(), err: errors.Join(errs...), batches: top.batches}
	}
}

func (m *tuiModel) undoStatus(text string) tea.Cmd {
	m.saveStatus = text
	m.saveStatusTime = time.Now()
	// saveStatus is drawn nowhere on the list or in triage, so the
	// notice is what the person actually sees.
	return m.showNotice(text)
}

// undoRefusal says why the entry may not be undone now: undo is a server move,
// refused as every other one is under --read-only, and refused into a folder
// locked read-only since the action. A flag batch moves nothing and names no
// destination, so its own folder is checked the same way: undoing a flag in a
// folder locked since the flag is a server change in that folder.
func (m *tuiModel) undoRefusal(e undoEntry) string {
	if m.isAccountReadOnly() {
		return "🔒 Read-Only Mode: nothing to undo on the server"
	}
	for _, b := range e.batches {
		if why := m.undoFolderRefusal(b.account, b.to.String()); why != "" {
			return why
		}
		if len(b.flagged) == 0 {
			continue
		}
		folder := b.folder
		if folder == "" {
			folder = b.from.String()
		}
		if folder == "" {
			folder = m.currentF
		}
		if why := m.undoFolderRefusal(b.account, folder); why != "" {
			return why
		}
	}
	return ""
}

// undoFolderRefusal is why undo may not act in folder on account: the folder
// is locked in this session, or read-only in the account's config.
func (m *tuiModel) undoFolderRefusal(account, folder string) string {
	if folder != "" && m.lockedFolders[strings.ToLower(folder)] {
		return fmt.Sprintf("🔒 Folder %q is locked read-only; unlock it (L) to undo", folderDisplayName(folder))
	}
	if acc, err := cfg_g.Lookup(m.getAccounts(), account); err == nil && account != "" && folder != "" && acc.IsFolderReadOnly(folder) {
		return fmt.Sprintf("🔒 %s:%s is read-only; nothing can be moved back into it", acc.Name, folderDisplayName(folder))
	}
	return ""
}

// reverseBatch moves one batch back, puts back the overrides the action
// dropped and takes back the training a spam mark gave. Off the Update
// goroutine.
func (m *tuiModel) reverseBatch(b undoBatch) error {
	cl := b.client
	if b.account != "" {
		named, err := m.clientForAccountName(b.client, b.account)
		if err != nil {
			return err
		}
		cl = named
	}
	if cl == nil {
		return errors.New("no client for the account")
	}
	if len(b.flagged) > 0 {
		return reverseFlagBatch(cl, b)
	}
	err := cl.MoveEmail(b.ids, b.from, b.to)
	if err != nil {
		// A partly accepted move back brought the accepted messages
		// home: their overrides and training are restored for exactly
		// those, and the refusal is reported beside them.
		accepted := mailclient.AcceptedIDs(b.ids, err)
		return errors.Join(
			fmt.Errorf("moving back to %s: %w", b.to, err),
			restoreOverrides(cl, subsetByID(b.overrides, accepted)),
			untrainSpam(cl, subsetByID(b.training, accepted)),
			withdrawSnooze(b, accepted))
	}
	if err := unapproveBatch(cl, b); err != nil {
		return err
	}
	return errors.Join(restoreOverrides(cl, b.overrides), untrainSpam(cl, b.training), withdrawSnooze(b, b.ids))
}

// withdrawSnooze removes each restored message's snooze record, after its
// move back succeeded: a record kept for a message back in its folder would
// be re-woken later, and a record removed before the move failed would strand
// the message in Snoozed.
func withdrawSnooze(b undoBatch, ids []email.ID) error {
	if b.snoozeRoot == "" || len(ids) == 0 {
		return nil
	}
	var errs []error
	for _, id := range ids {
		if err := snooze.Remove(b.snoozeRoot, b.account, id); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("moved back, but the snooze record was not withdrawn: %w", err)
	}
	return nil
}

// unapproveBatch takes back a screener approval undo is reversing, once
// its messages are back in the Screener folder: the address leaves
// approved_senders only when the approval being undone added it.
func unapproveBatch(cl mailclient.MailClient, b undoBatch) error {
	if b.approvedSender == "" || !b.approvedAdded || cl.Config() == nil {
		return nil
	}
	if _, err := removeApprovedSender(cl.Config(), b.approvedSender); err != nil {
		return fmt.Errorf("moved back, but approved sender %s was not removed: %w", b.approvedSender, err)
	}
	return nil
}

// reverseFlagBatch sets the flag back to what each message had before
// the flag change undo is reversing, one SetFlagged per direction.
func reverseFlagBatch(cl mailclient.MailClient, b undoBatch) error {
	var errs []error
	for _, want := range []bool{false, true} {
		var ids []email.ID
		for _, id := range b.ids {
			if prev, ok := b.flagged[id]; ok && prev == want {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		if len(ids) == 0 {
			continue
		}
		if err := cl.SetFlagged(ids, want); err != nil {
			errs = append(errs, fmt.Errorf("restoring the flag on %d message(s): %w", len(ids), err))
		}
	}
	return errors.Join(errs...)
}

// untrainSpam takes back what a spam mark taught bogofilter about each
// message, reading the message again: the mark removed it from the cache.
func untrainSpam(cl mailclient.MailClient, training map[email.ID]spam.Training) error {
	if len(training) == 0 || cl.Config() == nil {
		return nil
	}
	var errs []error
	for id, t := range training {
		if t == (spam.Training{}) {
			// Nothing was taught, so nothing is worth a download.
			continue
		}
		raw, err := cl.GetRawMessage(id)
		if err == nil {
			err = spam.UnmarkTraining(cl.Config().ConfigDir, id, raw, t)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("moved back, but the spam filter keeps its training: %w", err)
	}
	return nil
}

// subsetByID is in restricted to ids: what a partly accepted undo restored
// for exactly the messages that came back.
func subsetByID[V any](in map[email.ID]V, ids []email.ID) map[email.ID]V {
	if len(in) == 0 {
		return nil
	}
	out := make(map[email.ID]V, len(ids))
	for _, id := range ids {
		if v, ok := in[id]; ok {
			out[id] = v
		}
	}
	return out
}

// restoreOverrides sets the override each message had, first downloading one
// the action removed from the cache. A message that had none is not worth a
// download: a copy not in the cache has no override either.
func restoreOverrides(cl mailclient.MailClient, overrides map[email.ID]msg.Override) error {
	if len(overrides) == 0 || cl.Config() == nil {
		return nil
	}
	account := cl.Config().AccountCache
	var errs []error
	for id, o := range overrides {
		if cached, err := msg.Exists(account, id); o == msg.OverrideNone && err == nil && !cached {
			continue
		}
		if _, err := cl.GetRawMessage(id); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
			continue
		}
		if err := msg.SetOverride(account, id, o); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("moved back, but the spam override was not restored: %w", err)
	}
	return nil
}

// handleUndoDone reports the undo and reloads the folder on screen, where the
// messages may have come back. A saved set does not list them again: the set
// stopped listing them when they moved.
func (m *tuiModel) handleUndoDone(msg undoDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.err = fmt.Errorf("undo %s: %w", msg.title, msg.err)
		m.showError = true
	} else {
		m.saveStatus = "Undone: " + msg.title
		m.saveStatusTime = time.Now()
	}
	if m.screener != nil && m.screener.open {
		if msg.err == nil {
			m.screener.groups = m.screenerGroupsFromCache(m.screener.folder)
			m.screener.clampCursor()
		}
		return m, m.withFolderRefresh(nil)
	}
	if m.currentF == "" || isSearchView(m.currentF) || isVirtualView(m.currentF) {
		return m, m.withFolderRefresh(nil)
	}
	if msg.err == nil {
		// An undo with nothing restored here clears any earlier name.
		m.triageRestoreID = m.triageRestoreAfterUndo(msg.batches)
		if id := undoRestoredID(msg.batches, m.currentF); id != "" {
			m.selectedID = id
			m.folderJustChanged = false
		}
	}
	return m, m.withFolderRefresh(m.loadEmailsCmd(m.currentF))
}
