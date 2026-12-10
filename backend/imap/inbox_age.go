package imap

import (
	"context"
	"fmt"
	"slices"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/sarielhp/feral/mailclient"
)

// InboxMessageBefore finds one inbox message the server received
// (INTERNALDATE, never the Date header) before cutoff.
//
// IMAP's BEFORE is a day, not a timestamp, so the search asks for the
// cutoff's whole next day and the survivors are then checked one by
// one against the cutoff itself: a message from the cutoff's own day
// but after the cutoff does not count, and a server that ignored the
// search is caught the same way. Candidates are examined in UID order
// (arrival order) in chunks, so the ordinary case -- the oldest mail
// qualifies -- costs one metadata fetch, and the first qualifying
// message found wins. Which message that is beyond that is unspecified,
// as the interface allows.
func (c *client) InboxMessageBefore(ctx context.Context, cutoff time.Time) (mailclient.InboxEntry, bool, error) {
	if err := ctx.Err(); err != nil {
		return mailclient.InboxEntry{}, false, err
	}
	var entry mailclient.InboxEntry
	var found bool
	err := c.locked(ctx, func(_ context.Context, conn *imapclient.Client) error {
		data, err := selectFolder(conn, inboxName)
		if err != nil {
			return err
		}
		uids, err := oldCandidates(conn, cutoff)
		if err != nil {
			return err
		}
		slices.Sort(uids)
		for start := 0; start < len(uids) && !found; start += 100 {
			chunk := uids[start:min(start+100, len(uids))]
			metas, err := fetchMeta(conn, chunk, true)
			if err != nil {
				return err
			}
			entry, found, err = firstBefore(chunk, metas, inboxName, data.UIDValidity, cutoff)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return mailclient.InboxEntry{}, false, err
	}
	return entry, found, nil
}

// oldCandidates is the UID SEARCH for mail received before the day
// after cutoff: a superset of "before cutoff" at day granularity.
func oldCandidates(conn *imapclient.Client, cutoff time.Time) ([]goimap.UID, error) {
	before := cutoff.UTC().AddDate(0, 0, 1)
	return uidSearch(conn, &goimap.SearchCriteria{Before: before})
}

// firstBefore scans one chunk's metadata in the chunk's UID order for
// the first message received before cutoff. A chunk message with no
// internal date is an error, not a miss: answering "nothing that old"
// for a server that will not say when mail arrived would hide a stale
// relay inbox.
func firstBefore(uids []goimap.UID, metas []messageMeta, folder string, uidValidity uint32, cutoff time.Time) (mailclient.InboxEntry, bool, error) {
	byUID := make(map[goimap.UID]messageMeta, len(metas))
	for _, meta := range metas {
		byUID[meta.uid] = meta
	}
	for _, uid := range uids {
		meta, ok := byUID[uid]
		if !ok {
			continue
		}
		if meta.internal.IsZero() {
			return mailclient.InboxEntry{}, false, fmt.Errorf("inbox message %d has no internal date", uid)
		}
		if !meta.internal.Before(cutoff) {
			continue
		}
		id, err := mintID(folder, uidValidity, uid)
		if err != nil {
			return mailclient.InboxEntry{}, false, err
		}
		return mailclient.InboxEntry{ID: id, Received: meta.internal, Subject: meta.subject}, true, nil
	}
	return mailclient.InboxEntry{}, false, nil
}
