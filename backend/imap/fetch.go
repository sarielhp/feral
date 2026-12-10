package imap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/sarielhp/feral/email"
)

// uidSearch runs one UID SEARCH in the selected folder. An empty
// criteria is the server's ALL, which is what most callers here want.
// The deadline is the locked operation's, enforced by its watcher
// closing the connection; these helpers run inside it.
func uidSearch(conn *imapclient.Client, criteria *goimap.SearchCriteria) ([]goimap.UID, error) {
	data, err := conn.UIDSearch(criteria, nil).Wait()
	if err != nil {
		return nil, fmt.Errorf("uid search: %w", err)
	}
	return data.AllUIDs(), nil
}

// messageMeta is what one UID FETCH of metadata (never a body) reports.
type messageMeta struct {
	uid      goimap.UID
	internal time.Time
	seen     bool
	subject  string
}

func hasSeenFlag(flags []goimap.Flag) bool {
	for _, flag := range flags {
		if strings.EqualFold(string(flag), string(goimap.FlagSeen)) {
			return true
		}
	}
	return false
}

// fetchMeta fetches UID, FLAGS and INTERNALDATE for uids in the
// selected folder, plus ENVELOPE when wantSubject is set. INTERNALDATE
// is the server's arrival time; the sender's Date header is never read
// for ordering or age anywhere in this backend.
func fetchMeta(conn *imapclient.Client, uids []goimap.UID, wantSubject bool) ([]messageMeta, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	options := &goimap.FetchOptions{UID: true, Flags: true, InternalDate: true, Envelope: wantSubject}
	buffers, err := conn.Fetch(goimap.UIDSetNum(uids...), options).Collect()
	if err != nil {
		return nil, fmt.Errorf("fetch metadata for %d message(s): %w", len(uids), err)
	}
	metas := make([]messageMeta, 0, len(buffers))
	for _, buf := range buffers {
		meta := messageMeta{uid: buf.UID, internal: buf.InternalDate, seen: hasSeenFlag(buf.Flags)}
		if buf.Envelope != nil {
			meta.subject = buf.Envelope.Subject
		}
		metas = append(metas, meta)
	}
	return metas, nil
}

// bodySection is the one section every body fetch asks for: the whole
// message, with PEEK so the server does not set \Seen for reading it.
var bodySection = &goimap.FetchItemBodySection{Peek: true}

// errBodyTooLarge reports one FETCH answer whose body literal ran over
// maxDownloadBytes. It is a per-message refusal, not a batch failure:
// fetchBodies drains such a body, and in a batch skips it, so the
// messages after it in the same FETCH are still fetched; a
// single-message fetch gets it back as the error, distinguishable from
// errNotFound.
var errBodyTooLarge = fmt.Errorf("message body exceeds %d bytes", maxDownloadBytes)

// fetchBodies streams whole bodies for uids in the selected folder,
// calling yield once per message the server returns. Each literal is
// read under a size cap before the next message starts, so one message
// occupies memory at a time and an oversized answer is drained rather
// than an unbounded read. What happens to an oversized body depends on
// the fetch: a batch (reportOversized false) skips it, so the messages
// after it in the same FETCH are still fetched; a single-message fetch
// reports it (reportOversized true) as errBodyTooLarge, so the caller
// hears "too large" for the one message it asked for instead of a
// spurious not-found. The command is always consumed to its end, which
// fetchMeta's Collect form and a shared connection both require.
func fetchBodies(ctx context.Context, conn *imapclient.Client, uids []goimap.UID, reportOversized bool, yield func(uid goimap.UID, raw []byte) error) error {
	if len(uids) == 0 {
		return nil
	}
	options := &goimap.FetchOptions{UID: true, BodySection: []*goimap.FetchItemBodySection{bodySection}}
	cmd := conn.Fetch(goimap.UIDSetNum(uids...), options)
	var oversizedUID goimap.UID
	oversizedSeen := false
	for {
		if err := ctx.Err(); err != nil {
			_ = cmd.Close()
			return err
		}
		msg := cmd.Next()
		if msg == nil {
			break
		}
		uid, raw, err := readFetchMessage(msg)
		if errors.Is(err, errBodyTooLarge) {
			if reportOversized {
				oversizedUID, oversizedSeen = uid, true
				continue
			}
			slog.Warn("skipping oversized imap message body", slog.Any("uid", uid))
			continue
		}
		if err != nil {
			_ = cmd.Close()
			return err
		}
		if uid == 0 {
			continue
		}
		if err := yield(uid, raw); err != nil {
			_ = cmd.Close()
			return err
		}
	}
	if err := cmd.Close(); err != nil {
		return fmt.Errorf("fetch bodies: %w", err)
	}
	if oversizedSeen {
		return fmt.Errorf("%w: UID %d", errBodyTooLarge, oversizedUID)
	}
	return nil
}

// readFetchMessage reads one message's FETCH items: its UID and its
// whole-body literal. Reading the literal here matters, because the
// client's Next discards an unread item when the following one arrives.
func readFetchMessage(msg *imapclient.FetchMessageData) (goimap.UID, []byte, error) {
	var uid goimap.UID
	var raw []byte
	oversized := false
	for {
		item := msg.Next()
		if item == nil {
			if oversized {
				return uid, nil, errBodyTooLarge
			}
			return uid, raw, nil
		}
		switch item := item.(type) {
		case imapclient.FetchItemDataUID:
			uid = item.UID
		case imapclient.FetchItemDataBodySection:
			if item.Literal == nil {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(item.Literal, maxDownloadBytes+1))
			if err != nil {
				return 0, nil, fmt.Errorf("read message body: %w", err)
			}
			if int64(len(data)) > maxDownloadBytes {
				// Drain the rest of the literal so the connection is
				// at a clean boundary for the next message, and let
				// the caller skip this one without losing the batch.
				if _, err := io.Copy(io.Discard, item.Literal); err != nil {
					return 0, nil, fmt.Errorf("drain oversized message body: %w", err)
				}
				oversized = true
				raw = nil
				continue
			}
			raw = data
		}
	}
}

// latestEntry pairs a minted ID with the metadata the newest-first
// orderings sort by.
type latestEntry struct {
	id       email.ID
	folder   string
	uid      goimap.UID
	internal time.Time
	seen     bool
}

// sortNewestFirst orders entries newest first: internal date, then UID
// (arrival order within a folder), then folder name, so the order is
// total and stable between runs over the same server state.
func sortNewestFirst(entries []latestEntry) {
	slices.SortFunc(entries, func(a, b latestEntry) int {
		if c := b.internal.Compare(a.internal); c != 0 {
			return c
		}
		if b.uid != a.uid {
			if b.uid > a.uid {
				return -1
			}
			return 1
		}
		return strings.Compare(a.folder, b.folder)
	})
}

func entriesToIDs(entries []latestEntry) []email.ID {
	ids := make([]email.ID, len(entries))
	for i, entry := range entries {
		ids[i] = entry.id
	}
	return ids
}
