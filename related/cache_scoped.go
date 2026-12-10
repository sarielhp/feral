package related

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

// The scoped cache scans. message_info (cache/msg Info) holds no header
// IDs -- a day-precision date and the scan verdict only -- so which
// messages can join a thread cannot be read from the index alone. The
// parsed summary each cached body carries (its .summary.json) does hold
// MessageID, References and InReplyTo, and loading that is the cheap
// scan: a summary read, no body parse and, for a message that turns out
// not to matter, no Bcc header read either (bccHeader opens the body).
// Only the messages a scan proves relevant are loaded in full, through
// fullMessage, so pressing V over a large cache parses the handful of
// messages in the conversation rather than every cached body. A message
// with no stored summary is parsed once -- CachedEmail stores the
// summary as it goes -- and joins the light scan from then on.

// lightSummary is the part of a parsed summary the scoped scans read: the
// header IDs a thread links by, and the folder the index places it under.
type lightSummary struct {
	ID         email.ID
	Folder     string
	MessageID  email.HeaderID
	References string
	InReplyTo  string
	// InfoDate is the index's day-precision date: coarse, but read from
	// memory, which is what makes the fallback scan cheap.
	InfoDate time.Time
}

func (l lightSummary) headerIDs() []email.HeaderID {
	return email.ThreadIDs(&email.Email{
		MessageID:  l.MessageID,
		References: l.References,
		InReplyTo:  l.InReplyTo,
	})
}

// linkedMessages is the header closure over the cache alone, from
// seedIDs: every cached message naming one of them, then every message
// naming one of those, until nothing grows. It returns those members in
// full (summary and Bcc header), nothing else loaded.
func (r CacheReader) linkedMessages(ctx context.Context, seedIDs []email.HeaderID) ([]CachedMessage, error) {
	ids, folderByID, err := r.allIDs(ctx)
	if err != nil {
		return nil, err
	}
	lights, err := r.lightSummaries(ctx, ids, folderByID)
	if err != nil {
		return nil, err
	}
	member := closureMembers(lights, seedIDs)
	out := make([]CachedMessage, 0, len(member))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !member[id] {
			continue
		}
		if m, ok := r.fullMessage(id, folderByID[id]); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// closureMembers is the set of light summaries linked to seedIDs under
// email.ThreadIDs, by a worklist over a header-ID index -- the same
// closure ThreadClosure computes over full messages, over the light rows.
func closureMembers(lights []lightSummary, seedIDs []email.HeaderID) map[email.ID]bool {
	index := make(map[email.HeaderID][]int)
	for i, l := range lights {
		for _, hid := range l.headerIDs() {
			folded := hid.Folded()
			index[folded] = append(index[folded], i)
		}
	}
	seen := foldedSet(seedIDs)
	work := make([]email.HeaderID, 0, len(seen))
	for hid := range seen {
		work = append(work, hid)
	}
	member := make(map[email.ID]bool)
	for len(work) > 0 {
		hid := work[0]
		work = work[1:]
		for _, i := range index[hid] {
			work = growClosure(lights[i], member, seen, work)
		}
	}
	return member
}

// growClosure marks l a member (once) and queues the header IDs it names
// that no member has queued yet.
func growClosure(l lightSummary, member map[email.ID]bool, seen map[email.HeaderID]bool, work []email.HeaderID) []email.HeaderID {
	if member[l.ID] {
		return work
	}
	member[l.ID] = true
	for _, hid := range l.headerIDs() {
		folded := hid.Folded()
		if !seen[folded] {
			seen[folded] = true
			work = append(work, folded)
		}
	}
	return work
}

// lightSummaries reads every id's light row, in ids order.
func (r CacheReader) lightSummaries(ctx context.Context, ids []email.ID, folderByID map[email.ID]string) ([]lightSummary, error) {
	out := make([]lightSummary, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if l, ok := r.lightSummary(id, folderByID[id]); ok {
			out = append(out, l)
		}
	}
	return out, nil
}

// lightSummary is id's light row: from its stored parsed summary when it
// has one (a file read and a small unmarshal), else from the one full
// parse CachedEmail does -- which stores the summary, so the next scan
// takes the cheap path.
func (r CacheReader) lightSummary(id email.ID, folder string) (lightSummary, bool) {
	if data, info, err := msg.ReadParsedSummaryAndInfo(r.Account, id); err == nil {
		var probe struct {
			MessageID  email.HeaderID
			References string
			InReplyTo  string
		}
		if json.Unmarshal(data, &probe) == nil {
			l := lightSummary{
				ID:         id,
				Folder:     folder,
				MessageID:  probe.MessageID,
				References: probe.References,
				InReplyTo:  probe.InReplyTo,
			}
			if info != nil {
				l.InfoDate = info.Date
			}
			return l, true
		}
	}
	em, err := msg.CachedEmail(r.Account, id)
	if err != nil || em == nil {
		return lightSummary{}, false
	}
	l := lightSummary{
		ID:         id,
		Folder:     folder,
		MessageID:  em.MessageID,
		References: em.References,
		InReplyTo:  em.InReplyTo,
	}
	if info, ierr := msg.GetInfo(r.Account, id); ierr == nil && info != nil {
		l.InfoDate = info.Date
	}
	return l, true
}

// recentMessages is every cached message whose index date is not before
// the day margin below since, in full. The index date is day-precision
// (message_info stores YYYYMMDD), and a message's own Date may fall on
// the neighbouring day in its zone, so the margin is two days wide and
// the caller filters on the exact dates -- loading a day too many is
// cheap, missing the boundary message is not. The point is what is not
// loaded: a summary or body for the years of cache before the window.
func (r CacheReader) recentMessages(ctx context.Context, since time.Time) ([]CachedMessage, error) {
	ids, folderByID, err := r.allIDs(ctx)
	if err != nil {
		return nil, err
	}
	floor := dayStart(since.Add(-48 * time.Hour))
	out := make([]CachedMessage, 0)
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if r.beforeWindow(id, floor) {
			continue
		}
		if m, ok := r.fullMessage(id, folderByID[id]); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// beforeWindow reports whether id's index date is certainly before the
// fallback window. An ID with no index record is never certainly before
// it, so it is loaded and the exact filter decides.
func (r CacheReader) beforeWindow(id email.ID, floor time.Time) bool {
	info, err := msg.GetInfo(r.Account, id)
	if err != nil || info == nil || info.Date.IsZero() {
		return false
	}
	return info.Date.Before(floor)
}

func dayStart(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

// messagesByID is the full cached messages for want, in want's order,
// skipping IDs the cache does not hold. It is how server candidates --
// prefetched into the cache by the caller -- are read back with their
// folders and Bcc headers.
func (r CacheReader) messagesByID(ctx context.Context, want []email.ID) ([]CachedMessage, error) {
	_, folderByID, err := r.allIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CachedMessage, 0, len(want))
	seen := make(map[email.ID]bool, len(want))
	for _, id := range want {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if m, ok := r.fullMessage(id, folderByID[id]); ok {
			out = append(out, m)
		}
	}
	return out, nil
}
