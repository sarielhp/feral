package imap

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/sarielhp/feral/cache/msgstore"
	"github.com/sarielhp/feral/email"
)

// maxDownloadBytes caps one downloaded body, as the other backends cap
// theirs: the read-through store holds the body in memory, so an
// unbounded literal is an unbounded allocation.
const maxDownloadBytes = 50 * 1024 * 1024

// rawFetcher is the whole of what this backend gives msgstore: fetch a
// body by ID from the server. Cache hits, batching, bounded concurrency
// and storage are the store's, so there is one cache layer as with the
// other backends. It also implements msgstore.BatchRawFetcher: messages
// sharing a folder share one EXAMINE and one UID FETCH, which is both
// the round trips and the validity checks a batch would otherwise pay
// per message.
type rawFetcher struct {
	client *client
}

var _ msgstore.BatchRawFetcher = rawFetcher{}

func (f rawFetcher) FetchRaw(ctx context.Context, msgID email.ID) ([]byte, error) {
	ref, err := parseID(msgID)
	if err != nil {
		return nil, err
	}
	var raw []byte
	err = f.client.locked(ctx, func(ctx context.Context, conn *imapclient.Client) error {
		body, fetchErr := f.client.fetchOneBody(ctx, conn, ref)
		if fetchErr != nil {
			return fetchErr
		}
		raw = body
		return nil
	})
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, fmt.Errorf("%w: %s", errNotFound, msgID)
	}
	return raw, nil
}

func (f rawFetcher) FetchRawBatch(ctx context.Context, msgIDs []email.ID, yield func(id email.ID, raw []byte) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	groups := groupRefs(msgIDs)
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := f.fetchGroup(ctx, group, yield); err != nil {
			return err
		}
	}
	return nil
}

// refGroup is the set of IDs sharing one folder and UIDVALIDITY: one
// EXAMINE validates them all.
type refGroup struct {
	ref      messageRef
	idsByUID map[goimap.UID]email.ID
	uids     []goimap.UID
}

// groupRefs decodes ids into per-folder groups. An ID that does not
// decode is skipped (the store reports it as not returned), never
// guessed at.
func groupRefs(msgIDs []email.ID) []refGroup {
	var groups []refGroup
	byKey := make(map[string]int)
	for _, id := range msgIDs {
		ref, err := parseID(id)
		if err != nil {
			slog.Warn("skipping malformed imap message ID in batch", slog.String("id", string(id)))
			continue
		}
		key := fmt.Sprintf("%s\x00%d", ref.folder, ref.uidValidity)
		idx, ok := byKey[key]
		if !ok {
			groups = append(groups, refGroup{ref: messageRef{folder: ref.folder, uidValidity: ref.uidValidity}, idsByUID: make(map[goimap.UID]email.ID)})
			idx = len(groups) - 1
			byKey[key] = idx
		}
		groups[idx].idsByUID[ref.uid] = id
		groups[idx].uids = append(groups[idx].uids, ref.uid)
	}
	return groups
}

// requestedID resolves one FETCH response to the requested message it
// belongs to. It reports false -- and no ID -- when the response carries
// no body or its UID was not requested, so a stray or bodiless response
// can never be yielded under an empty ID or another message's ID.
func requestedID(idsByUID map[goimap.UID]email.ID, uid goimap.UID, raw []byte) (email.ID, bool) {
	if len(raw) == 0 {
		return "", false
	}
	id, ok := idsByUID[uid]
	return id, ok
}

// fetchGroup fetches one folder's bodies under one EXAMINE. A folder
// whose UIDVALIDITY changed since the IDs were minted contributes
// nothing -- its UIDs may be different messages now -- and the store
// reports those IDs as not returned. A folder whose EXAMINE itself
// fails (the server no longer holds it, say) is likewise skipped with
// a warning, so one gone folder cannot lose the valid folders' groups
// behind it in the batch.
func (f rawFetcher) fetchGroup(ctx context.Context, group refGroup, yield func(email.ID, []byte) error) error {
	return f.client.locked(ctx, func(ctx context.Context, conn *imapclient.Client) error {
		data, err := selectFolder(conn, group.ref.folder)
		if err != nil {
			slog.Warn("skipping imap batch for a folder that cannot be examined",
				slog.String("folder", group.ref.folder), slog.Any("error", err))
			return nil
		}
		if validityErr := checkValidity(group.ref, data); validityErr != nil {
			slog.Warn("skipping imap batch for a folder whose UIDVALIDITY changed", slog.String("folder", group.ref.folder))
			return nil
		}
		return fetchBodies(ctx, conn, group.uids, false, func(uid goimap.UID, raw []byte) error {
			id, ok := requestedID(group.idsByUID, uid, raw)
			if !ok {
				slog.Debug("skipping imap FETCH response that is not a requested body",
					slog.String("folder", group.ref.folder), slog.Any("uid", uid), slog.Int("bytes", len(raw)))
				return nil
			}
			if !usableBody(raw) {
				slog.Warn("imap download is not a usable message; not caching it",
					slog.String("folder", group.ref.folder), slog.Any("uid", uid))
				return nil
			}
			return yield(id, raw)
		})
	})
}

// isRequestedBody reports whether one FETCH response is the body a
// single-message fetch asked for: its UID must be exactly the requested
// one and it must carry a body. Anything else -- another message's body,
// or a bodiless flags-only update for the right UID -- is ignored, so it
// cannot overwrite the requested body.
func isRequestedBody(want, uid goimap.UID, raw []byte) bool {
	return uid == want && len(raw) > 0
}

// fetchOneBody fetches the single message ref names, enforcing the
// UIDVALIDITY invariant before the UID is fetched. The caller holds the
// connection lock (through locked) and the folder is examined here.
func (c *client) fetchOneBody(ctx context.Context, conn *imapclient.Client, ref messageRef) ([]byte, error) {
	data, err := selectFolder(conn, ref.folder)
	if err != nil {
		if isNonexistentFolder(err) {
			return nil, fmt.Errorf("%w: %w", errNotFound, err)
		}
		return nil, err
	}
	if validityErr := checkValidity(ref, data); validityErr != nil {
		return nil, validityErr
	}
	var raw []byte
	// A single-message fetch reports an oversized body as such
	// (errBodyTooLarge, kept distinguishable by the %w wrap in
	// fetchBodies): the one message asked for is too large, not absent.
	err = fetchBodies(ctx, conn, []goimap.UID{ref.uid}, true, func(uid goimap.UID, body []byte) error {
		if isRequestedBody(ref.uid, uid, body) {
			raw = body
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, fmt.Errorf("%w: %s", errNotFound, ref.folder)
	}
	if !usableBody(raw) {
		return nil, fmt.Errorf("download of %s answered with something that is not a message", ref.folder)
	}
	return raw, nil
}

// usableBody reports whether raw can be a stored message at all: it
// opens with a header field name and its colon, as every message a
// server holds does. A greeting page, an error page or a truncated
// literal fails that, and msgstore caches whatever a fetch returns --
// the other backends learned that the hard way (see JMAP's
// startsWithHeaderField and Outlook's looksLikeMIME).
func usableBody(raw []byte) bool {
	if len(raw) == 0 || int64(len(raw)) > maxDownloadBytes {
		return false
	}
	firstLine := raw
	if nl := bytes.IndexByte(raw, '\n'); nl >= 0 {
		firstLine = raw[:nl]
	}
	name, _, found := bytes.Cut(firstLine, []byte(":"))
	if !found || len(name) == 0 {
		return false
	}
	for _, b := range name {
		if b <= ' ' || b > '~' {
			return false
		}
	}
	return true
}

// newMessageStore returns a read-through store over this account's cache.
func (c *client) newMessageStore() *msgstore.Store {
	return msgstore.New(c.cacheDir(), rawFetcher{client: c})
}

func (c *client) GetRawMessageContext(ctx context.Context, msgID email.ID) ([]byte, error) {
	return c.newMessageStore().RawContext(ctx, msgID)
}

func (c *client) GetRawMessage(msgID email.ID) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), msgstore.DefaultFetchTimeout)
	defer cancel()
	return c.GetRawMessageContext(ctx, msgID)
}

func (c *client) GetRawMessagesBatchContext(ctx context.Context, msgIDs []email.ID) ([][]byte, error) {
	return c.newMessageStore().RawBatchContext(ctx, msgIDs)
}

func (c *client) GetRawMessagesBatch(msgIDs []email.ID) ([][]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), msgstore.DefaultFetchTimeout)
	defer cancel()
	return c.GetRawMessagesBatchContext(ctx, msgIDs)
}

func (c *client) GetMessageSummaryContext(ctx context.Context, msgID email.ID) (*email.Email, error) {
	return c.newMessageStore().SummaryContext(ctx, msgID)
}

func (c *client) GetMessageSummary(msgID email.ID) (*email.Email, error) {
	ctx, cancel := context.WithTimeout(context.Background(), msgstore.DefaultFetchTimeout)
	defer cancel()
	return c.GetMessageSummaryContext(ctx, msgID)
}

func (c *client) GetMessageSummariesBatchContext(ctx context.Context, msgIDs []email.ID) ([]*email.Email, error) {
	return c.newMessageStore().SummariesContext(ctx, msgIDs)
}

func (c *client) GetMessageSummariesBatch(msgIDs []email.ID) ([]*email.Email, error) {
	ctx, cancel := context.WithTimeout(context.Background(), msgstore.DefaultFetchTimeout)
	defer cancel()
	return c.GetMessageSummariesBatchContext(ctx, msgIDs)
}

func (c *client) PrefetchMessagesContext(ctx context.Context, msgIDs []email.ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.newMessageStore().PrefetchContext(ctx, msgIDs)
}

func (c *client) PrefetchMessages(msgIDs []email.ID) error {
	ctx, cancel := context.WithTimeout(context.Background(), msgstore.DefaultFetchTimeout)
	defer cancel()
	return c.PrefetchMessagesContext(ctx, msgIDs)
}
