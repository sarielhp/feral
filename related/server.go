package related

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// Scoped readers are the cache reads a conversation actually needs, as
// opposed to every cached message in full. CacheReader implements all
// three; a Reader that implements none is read whole, as before, and the
// pure closure and sender rules run over the result unchanged.
type linkedReader interface {
	linkedMessages(ctx context.Context, seedIDs []email.HeaderID) ([]CachedMessage, error)
}

type recentReader interface {
	recentMessages(ctx context.Context, since time.Time) ([]CachedMessage, error)
}

type byIDReader interface {
	messagesByID(ctx context.Context, ids []email.ID) ([]CachedMessage, error)
}

// finder is the server to ask, if the caller supplied one: Options.Finder
// itself, or an Accessor that is also a ConversationFinder (what a
// backend client is).
func (o Options) finder() mailclient.ConversationFinder {
	if o.Finder != nil {
		return o.Finder
	}
	if f, ok := any(o.Accessor).(mailclient.ConversationFinder); ok {
		return f
	}
	return nil
}

// accessor is the client to prefetch missing bodies through, if there is
// one: Options.Accessor itself, or a Finder that is also a
// MessageAccessor.
func (o Options) accessor() mailclient.MessageAccessor {
	if o.Accessor != nil {
		return o.Accessor
	}
	if a, ok := any(o.Finder).(mailclient.MessageAccessor); ok {
		return a
	}
	return nil
}

// ownList is OwnAddresses as the sorted address list RecentWith takes.
func (o Options) ownList() []string {
	own := o.own()
	out := make([]string, 0, len(own))
	for addr := range own {
		out = append(out, addr)
	}
	slices.Sort(out)
	return out
}

// ConversationWithClient is Conversation with client as both the Finder
// and the Accessor: the server's candidates are prefetched through it
// (so they land in the cache) and read back from there.
func ConversationWithClient(ctx context.Context, r Reader, client mailclient.MailClient, seed *email.Email, opts Options) (Result, error) {
	if client != nil {
		opts.Finder = client
		opts.Accessor = client
	}
	return Conversation(ctx, r, seed, opts)
}

func checkBuild(ctx context.Context, r Reader, seed *email.Email) error {
	if seed == nil {
		return errors.New("related: no seed message")
	}
	if r == nil {
		return errors.New("related: no cache reader")
	}
	return ctx.Err()
}

// threadCachePool is the cache's contribution to a thread: the scoped
// closure members when the reader offers them, else every cached message.
func threadCachePool(ctx context.Context, r Reader, seed *email.Email) ([]CachedMessage, error) {
	if lr, ok := r.(linkedReader); ok {
		return lr.linkedMessages(ctx, email.ThreadIDs(seed))
	}
	return list(ctx, r, seed)
}

// recentCachePool is the cache's contribution to the sender fallback: the
// messages near the window when the reader offers them, else every
// cached message.
func recentCachePool(ctx context.Context, r Reader, since time.Time) ([]CachedMessage, error) {
	if rr, ok := r.(recentReader); ok {
		return rr.recentMessages(ctx, since)
	}
	msgs, err := r.CachedMessages(ctx)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return msgs, nil
}

// serverThreadMessages asks the Finder for the server's thread of the
// seed and loads those candidates in full. A Finder failure is a warning
// and no messages; a cancelled context is an error.
func serverThreadMessages(ctx context.Context, r Reader, seed *email.Email, opts Options, cachePool []CachedMessage) ([]CachedMessage, string, error) {
	refs, warn, err := conversationRefs(ctx, seed, opts)
	if err != nil {
		return nil, "", err
	}
	msgs, loadWarn, err := loadServerMessages(ctx, r, opts, refs, cachePool)
	if err != nil {
		return nil, "", err
	}
	return msgs, joinWarnings(warn, loadWarn), nil
}

func conversationRefs(ctx context.Context, seed *email.Email, opts Options) ([]cfg_acc.MessageFolderRef, string, error) {
	finder := opts.finder()
	if finder == nil || seed.ID == "" {
		return nil, "", nil
	}
	refs, err := finder.ConversationCandidates(ctx, seed.ID)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, "", ctxErr
		}
		return nil, fmt.Sprintf("server thread unavailable: %v; showing the local cache", err), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	return refs, "", nil
}

// widenThreadPool re-runs the scoped cache closure from the seed's
// header IDs plus every header ID the server candidates brought: a
// cache-only message linked to the thread only through a server
// candidate joins the pool, which the seed-only closure could not see.
// A Reader without the scoped read already holds every cached message,
// so there is nothing to widen.
func widenThreadPool(ctx context.Context, r Reader, seed *email.Email, pool, serverMsgs []CachedMessage, warn string) ([]CachedMessage, string, error) {
	if len(serverMsgs) == 0 {
		return pool, warn, nil
	}
	lr, ok := r.(linkedReader)
	if !ok {
		return pool, warn, nil
	}
	seedIDs := email.ThreadIDs(seed)
	for i := range serverMsgs {
		seedIDs = append(seedIDs, email.ThreadIDs(&serverMsgs[i].Email)...)
	}
	widened, err := lr.linkedMessages(ctx, seedIDs)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, "", ctxErr
		}
		return pool, joinWarnings(warn, fmt.Sprintf("local cache re-read failed: %v", err)), nil
	}
	return widened, warn, nil
}

// fallbackPoolWithServer is the fallback's pool: the cache near the
// window, union the server's RecentWith candidates loaded in full. The
// exact sender, recipient and date checks run over the union afterwards,
// as they do over the cache alone.
func fallbackPoolWithServer(ctx context.Context, r Reader, _ *email.Email, sender string, opts Options) ([]CachedMessage, string, error) {
	since := opts.now().Add(-opts.window())
	pool, err := recentCachePool(ctx, r, since)
	if err != nil {
		return nil, "", err
	}
	refs, warn, err := serverRecentRefs(ctx, opts, sender, since)
	if err != nil {
		return nil, "", err
	}
	msgs, loadWarn, err := loadServerMessages(ctx, r, opts, refs, pool)
	if err != nil {
		return nil, "", err
	}
	return append(pool, msgs...), joinWarnings(warn, loadWarn), nil
}

func serverRecentRefs(ctx context.Context, opts Options, addr string, since time.Time) ([]cfg_acc.MessageFolderRef, string, error) {
	finder := opts.finder()
	if finder == nil || addr == "" {
		return nil, "", nil
	}
	refs, err := finder.RecentWith(ctx, addr, opts.ownList(), since, opts.maxMessages())
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, "", ctxErr
		}
		return nil, fmt.Sprintf("server recent mail unavailable: %v; showing the local cache", err), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	return refs, "", nil
}

// loadServerMessages is refs loaded in full, in refs order: prefetched
// through the Accessor when there is one (so the bodies are cached),
// then read back -- from the caller's pool when it already holds them,
// from the reader's by-ID read (the cache, Bcc header and all), else
// from the Accessor's summary. A candidate none of those can load is
// skipped: the closure decides membership over what loaded, and a
// candidate whose body would not download cannot be judged. A prefetch
// failure warns; a cancelled context errors.
func loadServerMessages(ctx context.Context, r Reader, opts Options, refs []cfg_acc.MessageFolderRef, pool []CachedMessage) ([]CachedMessage, string, error) {
	ids, folderByRef := refsIndex(refs)
	if len(ids) == 0 {
		return nil, "", ctx.Err()
	}
	warn, err := prefetchCandidates(ctx, opts, ids)
	if err != nil {
		return nil, "", err
	}
	loaded := poolIndex(pool, ids)
	if err := loadByID(ctx, r, ids, folderByRef, loaded); err != nil {
		return nil, "", err
	}
	if err := loadByAccessor(ctx, opts, ids, folderByRef, loaded); err != nil {
		return nil, "", err
	}
	out := make([]CachedMessage, 0, len(ids))
	for _, id := range ids {
		if m, ok := loaded[id]; ok {
			out = append(out, m)
		}
	}
	return out, warn, nil
}

// refsIndex is refs' IDs deduplicated in first-seen order, with the
// first folder named for each.
func refsIndex(refs []cfg_acc.MessageFolderRef) ([]email.ID, map[email.ID]string) {
	ids := make([]email.ID, 0, len(refs))
	folderByRef := make(map[email.ID]string, len(refs))
	for _, ref := range refs {
		if ref.MessageID == "" {
			continue
		}
		if _, held := folderByRef[ref.MessageID]; !held {
			folderByRef[ref.MessageID] = ref.Folder
			ids = append(ids, ref.MessageID)
		}
	}
	return ids, folderByRef
}

func prefetchCandidates(ctx context.Context, opts Options, ids []email.ID) (string, error) {
	accessor := opts.accessor()
	if accessor == nil {
		return "", nil
	}
	if err := accessor.PrefetchMessagesContext(ctx, ids); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		return fmt.Sprintf("server messages could not all be downloaded: %v; showing what the cache holds", err), nil
	}
	return "", nil
}

// poolIndex is pool's messages for want, first occurrence per ID.
func poolIndex(pool []CachedMessage, want []email.ID) map[email.ID]CachedMessage {
	wantSet := make(map[email.ID]bool, len(want))
	for _, id := range want {
		wantSet[id] = true
	}
	loaded := make(map[email.ID]CachedMessage, len(want))
	for _, m := range pool {
		id := m.Email.ID
		if id == "" || !wantSet[id] {
			continue
		}
		if _, held := loaded[id]; !held {
			loaded[id] = m
		}
	}
	return loaded
}

// loadByID fills loaded from the reader's by-ID read, for the IDs the
// pool did not hold. A reader without one is skipped, and a read failure
// other than cancellation leaves the Accessor's summary to try. A
// prefetched candidate reads back with no folder -- prefetching cached
// its body but indexed it under no folder -- so an empty folder is
// filled from the ref that named it.
func loadByID(ctx context.Context, r Reader, ids []email.ID, folderByRef map[email.ID]string, loaded map[email.ID]CachedMessage) error {
	br, ok := r.(byIDReader)
	if !ok {
		return nil
	}
	missing := missingIDs(ids, loaded)
	if len(missing) == 0 {
		return nil
	}
	msgs, err := br.messagesByID(ctx, missing)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return nil
	}
	for _, m := range msgs {
		if m.Folder == "" {
			m.Folder = folderByRef[m.Email.ID]
		}
		loaded[m.Email.ID] = m
	}
	return nil
}

func missingIDs(ids []email.ID, loaded map[email.ID]CachedMessage) []email.ID {
	var missing []email.ID
	for _, id := range ids {
		if _, held := loaded[id]; !held {
			missing = append(missing, id)
		}
	}
	return missing
}

// loadByAccessor fills what is still missing from the Accessor's
// summaries, under the folder the server ref named. Such a message
// carries no Bcc -- the Accessor's summary has none -- so an own-sent
// candidate addressed to the sender only in Bcc is judged by the cache
// read above when the cache holds it, and missed here otherwise.
func loadByAccessor(ctx context.Context, opts Options, ids []email.ID, folderByRef map[email.ID]string, loaded map[email.ID]CachedMessage) error {
	accessor := opts.accessor()
	if accessor == nil {
		return nil
	}
	for _, id := range missingIDs(ids, loaded) {
		if err := ctx.Err(); err != nil {
			return err
		}
		em, err := accessor.GetMessageSummaryContext(ctx, id)
		if err != nil || em == nil {
			continue
		}
		loaded[id] = CachedMessage{Email: *em, Folder: folderByRef[id]}
	}
	return nil
}

// joinWarnings combines two server warnings without repeating one.
func joinWarnings(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "" || b == a:
		return a
	default:
		return a + "; " + b
	}
}

// withWarning records warn on res and in its description, which is what
// the saved view shows.
func withWarning(res Result, warn string) Result {
	if warn != "" {
		res.Warning = warn
		res.Description += "; " + warn
	}
	return res
}
