package tui

import (
	"errors"
	"fmt"
	"slices"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// The flag action: * toggles the server-side star on the tagged
// messages, or on the current one when nothing is tagged. It changes
// no folder, so it ghosts nothing and confirms nothing; the rows flip
// at once and the done message settles them to what the servers
// accepted, reverting the rest to the state each message had.
//
// Undo reverses it for exactly the messages the server accepted, back
// to the flag state each one had before -- a mixed tagged set flags
// every message, and undo unflags only the ones that were unflagged,
// which is why the undo batch carries a per-message previous state
// rather than one direction for the batch.

type bulkFlagDoneMsg struct {
	ids     []email.ID // the servers accepted these
	flagged bool       // the state asked for
	prev    map[email.ID]bool
	err     error
	undo    []undoBatch
}

// flaggedOf is id's flag as the rows on screen remember it.
func (m *tuiModel) flaggedOf(id email.ID) bool {
	if em := m.findEmailByID(id); em != nil {
		return em.Flagged
	}
	return false
}

// settleFlaggedRows puts rows back to the flag state their messages
// had before a flag change, then applies the state asked for to the
// ones the servers accepted.
func settleFlaggedRows(rows []email.Email, msg bulkFlagDoneMsg) {
	accepted := make(map[email.ID]bool, len(msg.ids))
	for _, id := range msg.ids {
		accepted[id] = true
	}
	for i := range rows {
		key := flagKey(rows[i].Account, rows[i].ID, msg.prev)
		was, ok := msg.prev[key]
		if !ok {
			continue
		}
		rows[i].Flagged = was
		if accepted[key] {
			rows[i].Flagged = msg.flagged
		}
	}
}

// toggleFlagCurrentEmail flips the flag on the tagged messages, or on
// the current message when none are tagged: every message flagged
// clears the flag on all of them, any other mix sets it on all.
// Refused under --read-only, --dry-run and for a message whose own
// account refuses changes, as a move is: a flag flipped here alone
// would show a star that is not on the server.
func (m *tuiModel) toggleFlagCurrentEmail() (tea.Model, tea.Cmd) {
	if m.client == nil {
		return m, nil
	}
	ids := m.getTaggedIDs()
	if len(ids) == 0 {
		id := m.currentEmailID()
		if id == "" {
			return m, nil
		}
		ids = []email.ID{m.scopedSelection(id)}
	}
	verb := "flag"
	allFlagged := len(ids) > 0
	for _, id := range ids {
		if !m.flaggedOf(id) {
			allFlagged = false
		}
	}
	if allFlagged {
		verb = "unflag"
	}
	if m.isDryRun() || m.isReadOnly() {
		return m, m.showReadOnlyWould(verb, len(ids), "")
	}
	for _, id := range ids {
		if m.messageRefusesChanges(id) {
			return m, m.showReadOnlyWould(verb, len(ids), "")
		}
	}
	slices.Sort(ids)
	prev := make(map[email.ID]bool, len(ids))
	allFlagged = true
	for _, id := range ids {
		prev[id] = m.flaggedOf(id)
		if !prev[id] {
			allFlagged = false
		}
	}
	flagged := !allFlagged
	for i := range m.emails {
		if _, ok := prev[m.rowKey(m.emails[i])]; ok {
			m.emails[i].Flagged = flagged
		}
	}
	for i := range m.rawEmails {
		if _, ok := prev[m.rowKey(m.rawEmails[i])]; ok {
			m.rawEmails[i].Flagged = flagged
		}
	}
	plan := m.planAction(ids, m.currentF)
	return m, func() tea.Msg {
		o := m.dispatchBulkFlagged(plan, ids, flagged, prev)
		return bulkFlagDoneMsg{ids: o.done, flagged: flagged, prev: prev, err: o.err, undo: o.undo}
	}
}

// dispatchBulkFlagged sets the flag on ids, batch by account as every
// bulk action does. An account that refuses changes is reported and
// its messages are left out -- in a unified inbox one read-only
// account must not stop the others, nor be acted on through the
// active account's client. The accepted IDs, and only those, get an
// undo batch carrying the state each had before.
func (m *tuiModel) dispatchBulkFlagged(p actionPlan, ids []email.ID, flagged bool, prev map[email.ID]bool) bulkOutcome {
	batches, batchErr := m.batches(p, ids)
	errs := []error{batchErr}
	var out bulkOutcome
	for _, b := range batches {
		if mailclient.Refuses(b.client) {
			errs = append(errs, fmt.Errorf("%s: %w", accountLabel(b.client), mailclient.ErrReadOnlyOperationBlocked))
			continue
		}
		err := b.client.SetFlagged(b.ids, flagged)
		accepted := mailclient.AcceptedIDs(b.ids, err)
		if len(accepted) > 0 {
			for _, id := range accepted {
				out.done = append(out.done, flagKey(accountLabel(b.client), id, prev))
			}
			out.undo = append(out.undo, newFlagUndoBatch(b.client, accepted, prev, b.folder))
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", accountLabel(b.client), err))
		}
	}
	out.err = errors.Join(errs...)
	return out
}

func flagKey(account string, id email.ID, prev map[email.ID]bool) email.ID {
	key := scopedID(account, id)
	if _, ok := prev[key]; ok {
		return key
	}
	return id
}

// newFlagUndoBatch records that cl set the flag on ids in folder, and
// the state each had before, so undo restores it message by message. A
// flag change moves nothing, so the batch carries no from/to folders
// and is never blocked by an account whose IDs change on a move; the
// folder is kept only so undoRefusal can refuse a locked folder.
func newFlagUndoBatch(cl mailclient.MailClient, ids []email.ID, prev map[email.ID]bool, folder string) undoBatch {
	b := undoBatch{client: cl, ids: ids, folder: folder, flagged: make(map[email.ID]bool, len(ids))}
	for _, id := range ids {
		b.flagged[id] = prev[flagKey(accountLabel(cl), id, prev)]
	}
	if cl != nil && cl.Config() != nil {
		b.account = string(cl.Config().SelectedAccount)
	}
	return b
}
