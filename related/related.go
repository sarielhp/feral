// Package related builds the conversation around a message: the thread
// the message belongs to, or -- when it stands alone -- recent mail from
// its sender and mail the account's owner sent to that sender.
//
// Membership is a pure function of message headers. The cache is the
// first source -- every folder index and cached summary, no network --
// and, when the caller supplies one (Options.Finder), the server is the
// second: its thread of the seed, or its recent mail with the sender,
// contributes candidates, whose bodies are prefetched through
// Options.Accessor so they are cached like any download. The result is
// ready to save as a virtual mailbox (Result.Mailbox) and open like any
// saved result set. The caller supplies cache messages through a Reader;
// CacheReader is the account cache's own, and tests feed messages in
// memory.
//
// The thread rule is the header rule mute uses: messages are linked when
// one names the other in References, In-Reply-To or its own Message-ID
// (email.ThreadIDs), and membership is the closure of that link from the
// seed, so a reply whose References were truncated still joins through
// the message it does name. A server's own thread grouping is only a
// source of candidates: Gmail groups unrelated mail by subject, and
// Message-ID is authoritative (see AGENTS.md), so a candidate joins only
// when the header rule links it. A server failure leaves the cache
// result standing, with the reason in Result.Warning.
package related

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// MaxMessages bounds a conversation view: the newest so many are kept.
const MaxMessages = 200

// FallbackWindow is how far back the sender fallback reaches.
const FallbackWindow = 30 * 24 * time.Hour

// ErrNoCache is a conversation built over no account cache. The local
// cache is the only source phase 1 reads, so there is nothing to build
// from rather than an empty conversation to show.
var ErrNoCache = errors.New("no account cache selected")

// CachedMessage is one cached message and the folder the cache indexes it
// under. Bcc is the raw Bcc header: email.Email summaries carry no Bcc
// field, but a message the owner sent addresses its recipients there too,
// and the fallback counts it.
type CachedMessage struct {
	Email  email.Email
	Folder string
	Bcc    string
}

// Reader supplies every cached message of an account. Implementations
// return each message once, under one of its folders.
type Reader interface {
	CachedMessages(ctx context.Context) ([]CachedMessage, error)
}

// Options is what a conversation build was asked to do. The zero value is
// the fixed defaults the design settled: now, a 30-day fallback window
// and at most MaxMessages messages.
type Options struct {
	// Now is the clock the fallback window is measured from; zero is
	// time.Now. Injectable so the boundary is testable.
	Now time.Time
	// OwnAddresses is the account owner's own addresses, lower-cased as
	// cfg_g.Config.OwnAddresses returns them: a message from one of them
	// addressed to the sender is the owner's side of the conversation.
	OwnAddresses map[string]bool
	// MaxMessages caps the view; zero is MaxMessages. The newest are kept.
	MaxMessages int
	// Window is the fallback reach; zero is FallbackWindow.
	Window time.Duration
	// Finder, when set, is asked for server candidates: the server's
	// thread of the seed for the thread path, its recent mail with the
	// sender for the fallback. Nil is cache-only -- an mbox account, or
	// a caller with no client -- with no warning. A failure from it
	// leaves the cache result standing, named in Result.Warning.
	Finder mailclient.ConversationFinder
	// Accessor prefetches the bodies the Finder found missing from the
	// cache, so they are read back cached. Nil falls back to the Finder
	// itself when it is also a MessageAccessor, which a backend client
	// is.
	Accessor mailclient.MessageAccessor
}

func (o Options) now() time.Time {
	if o.Now.IsZero() {
		return time.Now()
	}
	return o.Now
}

func (o Options) maxMessages() int {
	if o.MaxMessages <= 0 {
		return MaxMessages
	}
	return o.MaxMessages
}

func (o Options) window() time.Duration {
	if o.Window <= 0 {
		return FallbackWindow
	}
	return o.Window
}

// own is OwnAddresses with every key lower-cased, the form MatchesSender
// compares in.
func (o Options) own() map[string]bool {
	if len(o.OwnAddresses) == 0 {
		return nil
	}
	out := make(map[string]bool, len(o.OwnAddresses))
	for addr := range o.OwnAddresses {
		out[strings.ToLower(strings.TrimSpace(addr))] = true
	}
	return out
}

// Result is a built conversation: the kept messages oldest first, the
// folder each came from, and the virtual mailbox it saves as. Total is
// the count before the cap, so a cut view says how much it cut. Warning
// is why the server's candidates are missing, when they are: a server
// failure never hides the cache result, it is reported here (and in
// Description, which is what the saved view shows) instead.
type Result struct {
	Name        string
	Description string
	IDs         []email.ID
	FolderMap   map[email.ID]string
	Messages    []CachedMessage
	Total       int
	Truncated   bool
	Fallback    bool
	Sender      string
	Warning     string
}

// Mailbox is the result as a saved result set, ready for virtual.Save.
// Saving under the same name replaces the previous build, so rebuilding
// a conversation refreshes its view.
func (r Result) Mailbox() *virtual.Mailbox {
	return &virtual.Mailbox{
		Name:        r.Name,
		Description: r.Description,
		MessageIDs:  slices.Clone(r.IDs),
		FolderMap:   maps.Clone(r.FolderMap),
	}
}

// Conversation builds the conversation around seed: its thread when the
// thread holds more than the seed, else the sender fallback -- every
// cached message in the window from the seed's sender, and every message
// from one of the owner's own addresses addressed to that sender. The
// seed is always a member before the cap is applied.
//
// When opts carries a Finder, the server's candidates join the cache's
// before either path decides: its thread of the seed for the thread
// (then the same header closure over the union), its recent mail with
// the sender for the fallback. A server failure warns in the result and
// leaves the cache answer standing; a cancelled context aborts.
func Conversation(ctx context.Context, r Reader, seed *email.Email, opts Options) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := checkBuild(ctx, r, seed); err != nil {
		return Result{}, err
	}
	msgs, err := threadCachePool(ctx, r, seed)
	if err != nil {
		return Result{}, err
	}
	serverMsgs, warn, err := serverThreadMessages(ctx, r, seed, opts, msgs)
	if err != nil {
		return Result{}, err
	}
	msgs, warn, err = widenThreadPool(ctx, r, seed, msgs, serverMsgs, warn)
	if err != nil {
		return Result{}, err
	}
	members := ThreadClosure(seed, append(msgs, serverMsgs...))
	if len(members) > 1 {
		return withWarning(resultFor(members, seed, opts, false, ""), warn), nil
	}
	sender := SenderOf(seed)
	pool, fallbackWarn, err := fallbackPoolWithServer(ctx, r, seed, sender, opts)
	if err != nil {
		return Result{}, err
	}
	res := resultFor(fallbackMembers(seed, pool, sender, opts), seed, opts, true, sender)
	return withWarning(res, joinWarnings(warn, fallbackWarn)), nil
}

// Thread builds only the header thread of seed, with no fallback: a seed
// that stands alone yields a one-message result. With a Finder it is the
// header closure over the cache union the server's thread of the seed.
func Thread(ctx context.Context, r Reader, seed *email.Email, opts Options) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := checkBuild(ctx, r, seed); err != nil {
		return Result{}, err
	}
	msgs, err := threadCachePool(ctx, r, seed)
	if err != nil {
		return Result{}, err
	}
	serverMsgs, warn, err := serverThreadMessages(ctx, r, seed, opts, msgs)
	if err != nil {
		return Result{}, err
	}
	msgs, warn, err = widenThreadPool(ctx, r, seed, msgs, serverMsgs, warn)
	if err != nil {
		return Result{}, err
	}
	return withWarning(resultFor(ThreadClosure(seed, append(msgs, serverMsgs...)), seed, opts, false, ""), warn), nil
}

// FromSender builds the fallback set for addr: messages from addr at or
// after since, and messages from an own address addressed to addr. It
// names the set for addr and reaches no further back than since. With a
// Finder, the server's RecentWith candidates join the cache's and are
// held to the same sender, recipient and date checks.
func FromSender(ctx context.Context, r Reader, addr string, since time.Time, opts Options) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if r == nil {
		return Result{}, errors.New("related: no cache reader")
	}
	sender := SenderAddress(addr)
	if since.IsZero() {
		since = opts.now().Add(-opts.window())
	}
	msgs, err := recentCachePool(ctx, r, since)
	if err != nil {
		return Result{}, err
	}
	refs, warn, err := serverRecentRefs(ctx, opts, sender, since)
	if err != nil {
		return Result{}, err
	}
	serverMsgs, loadWarn, err := loadServerMessages(ctx, r, opts, refs, msgs)
	if err != nil {
		return Result{}, err
	}
	var members []CachedMessage
	for _, m := range dedupe(append(msgs, serverMsgs...)) {
		if matchesInWindow(m, sender, opts.own(), since) {
			members = append(members, m)
		}
	}
	return withWarning(resultFor(members, nil, opts, true, sender), joinWarnings(warn, loadWarn)), nil
}

// list reads the cache through r, refusing a cancelled context before it
// starts and after it returns, because a build the user cancelled must
// open nothing.
func list(ctx context.Context, r Reader, seed *email.Email) ([]CachedMessage, error) {
	if seed == nil {
		return nil, errors.New("related: no seed message")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, errors.New("related: no cache reader")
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

// ThreadClosure is every message linked to seed under the header rule:
// start from the seed's ThreadIDs, add every message naming any of them,
// add its ThreadIDs, and repeat until nothing changes. The seed is
// always a member, taken from msgs when the cache holds it there (so its
// folder is known) and carried as given when it does not. A message
// present under several folders appears once, under its first folder.
// The order is the input's; callers sort by date.
func ThreadClosure(seed *email.Email, msgs []CachedMessage) []CachedMessage {
	if seed == nil {
		return nil
	}
	pool := dedupe(msgs)
	seedMsg := CachedMessage{Email: *seed}
	member := make([]bool, len(pool))
	for i := range pool {
		if pool[i].Email.ID == seed.ID && seed.ID != "" {
			seedMsg = pool[i]
			member[i] = true
			break
		}
	}
	seen := foldedSet(email.ThreadIDs(seed))
	found := memberHas(member)
	if !found {
		pool = append([]CachedMessage{seedMsg}, pool...)
		member = append([]bool{true}, member...)
	}
	for growThread(pool, member, seen) {
	}
	out := make([]CachedMessage, 0, len(pool))
	for i := range pool {
		if member[i] {
			out = append(out, pool[i])
		}
	}
	return out
}

func memberHas(member []bool) bool {
	for _, m := range member {
		if m {
			return true
		}
	}
	return false
}

// growThread adds every not-yet-member naming an ID in seen, folding its
// own IDs in, and reports whether anything was added. A header cycle
// terminates because seen and member only grow.
func growThread(pool []CachedMessage, member []bool, seen map[email.HeaderID]bool) bool {
	grew := false
	for i := range pool {
		if member[i] {
			continue
		}
		ids := email.ThreadIDs(&pool[i].Email)
		if !intersects(ids, seen) {
			continue
		}
		member[i] = true
		grew = true
		for _, id := range ids {
			seen[id.Folded()] = true
		}
	}
	return grew
}

func intersects(ids []email.HeaderID, seen map[email.HeaderID]bool) bool {
	for _, id := range ids {
		if seen[id.Folded()] {
			return true
		}
	}
	return false
}

func foldedSet(ids []email.HeaderID) map[email.HeaderID]bool {
	seen := make(map[email.HeaderID]bool, len(ids))
	for _, id := range ids {
		seen[id.Folded()] = true
	}
	return seen
}

// dedupe is msgs with each message ID once, in its first folder, dropping
// messages with no ID, which no mailbox can name. An empty first folder
// is no folder at all: a later duplicate that names one -- a server
// candidate's ref folder, after a widened cache re-read returned the
// same prefetched body indexed under none -- fills it.
func dedupe(msgs []CachedMessage) []CachedMessage {
	byID := make(map[email.ID]int, len(msgs))
	out := make([]CachedMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.Email.ID == "" {
			continue
		}
		if i, held := byID[m.Email.ID]; held {
			if out[i].Folder == "" {
				out[i].Folder = m.Folder
			}
			continue
		}
		byID[m.Email.ID] = len(out)
		out = append(out, m)
	}
	return out
}

// fallbackMembers is the seed (always, even dated outside the window)
// plus every cached message in the window matching MatchesSender.
func fallbackMembers(seed *email.Email, msgs []CachedMessage, sender string, opts Options) []CachedMessage {
	byID := make(map[email.ID]CachedMessage)
	seedMsg := CachedMessage{Email: *seed}
	since := opts.now().Add(-opts.window())
	own := opts.own()
	for _, m := range dedupe(msgs) {
		if m.Email.ID == seed.ID {
			seedMsg = m
		}
		if matchesInWindow(m, sender, own, since) {
			byID[m.Email.ID] = m
		}
	}
	byID[seed.ID] = seedMsg
	out := make([]CachedMessage, 0, len(byID))
	for _, m := range byID {
		out = append(out, m)
	}
	return out
}

func matchesInWindow(m CachedMessage, sender string, own map[string]bool, since time.Time) bool {
	if m.Email.EmailDate.Before(since) {
		return false
	}
	return MatchesSender(m, sender, own)
}

// resultFor sorts members oldest first, cuts to the newest MaxMessages,
// and names the mailbox. seed may be nil (FromSender), in which case the
// name comes from the sender alone.
func resultFor(members []CachedMessage, seed *email.Email, opts Options, fallback bool, sender string) Result {
	sort.SliceStable(members, func(i, j int) bool {
		if members[i].Email.EmailDate.Equal(members[j].Email.EmailDate) {
			return members[i].Email.ID < members[j].Email.ID
		}
		return members[i].Email.EmailDate.Before(members[j].Email.EmailDate)
	})
	res := Result{
		FolderMap: make(map[email.ID]string, len(members)),
		Total:     len(members),
		Fallback:  fallback,
		Sender:    sender,
	}
	limit := opts.maxMessages()
	if len(members) > limit {
		res.Truncated = true
		members = members[len(members)-limit:]
	}
	for _, m := range members {
		res.IDs = append(res.IDs, m.Email.ID)
		res.Messages = append(res.Messages, m)
		if m.Folder != "" {
			res.FolderMap[m.Email.ID] = m.Folder
		}
	}
	res.Name, res.Description = mailboxName(seed, sender, fallback, res.Total, limit, res.Truncated)
	return res
}

func mailboxName(seed *email.Email, sender string, fallback bool, total, limit int, truncated bool) (string, string) {
	if fallback {
		name := sender
		if name == "" {
			name = "(unknown sender)"
		}
		desc := fmt.Sprintf("No thread -- recent mail from %s in the last 30 days (%d message(s))", name, total)
		if truncated {
			desc += fmt.Sprintf("; cut to the newest %d", limit)
		}
		return virtual.NameForQuery(fmt.Sprintf("No thread -- recent mail from %s", name)), desc
	}
	subject := "(no subject)"
	if seed != nil && strings.TrimSpace(seed.Subject) != "" {
		subject = strings.TrimSpace(seed.Subject)
	}
	desc := fmt.Sprintf("Thread %q (%d message(s))", subject, total)
	if truncated {
		desc += fmt.Sprintf("; cut to the newest %d", limit)
	}
	return virtual.NameForQuery("thread: " + subject), desc
}
