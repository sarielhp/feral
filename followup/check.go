package followup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/related"
	"github.com/sarielhp/feral/report"
)

// CheckClient is what checking an account's reminders needs of it: its
// config (for the cache the thread is read from, and whether it refuses
// changes) and the read-through accessor a conversation prefetches its
// server candidates through. The conversation finder is asked for
// separately, by assertion: a client that is one (every backend client)
// contributes the server's thread as candidates; one that is not is
// checked against the cache alone.
type CheckClient interface {
	mailclient.ConfigProvider
	mailclient.MessageAccessor
}

// errAccountGone is an entry whose account is no longer configured.
var errAccountGone = errors.New("its account is no longer configured")

// Checker settles the reminders that are due: an entry with a reply is
// dropped silently, an entry without one is flagged surfaced (once) and
// gathered into the account's "Awaiting reply" view. A watcher keeps one
// for as long as it runs, so a check that cannot be completed is
// reported once per problem rather than on every poll.
type Checker struct {
	Root string
	// Accounts is every configured account: a reminder whose account is
	// not among them is reported, never dropped.
	Accounts []cfg_acc.AccountConfig
	// Only limits checking to one account's reminders; empty is every
	// account.
	Only string
	// OwnAddresses is the account owners' own addresses, as
	// cfg_g.Config.OwnAddresses returns them: a thread message from one
	// of them is the owner's, not a reply.
	OwnAddresses map[string]bool
	// ReadOnly runs the checks but changes nothing -- no record update,
	// no view -- as a watcher under --read-only or --dry-run must. It is
	// the run's flags; an account that itself refuses changes is read
	// the same way, per account.
	ReadOnly bool
	// ClientFor builds a client for an account.
	ClientFor func(acc cfg_acc.AccountConfig) (CheckClient, error)
	// Reporter reports checks that could not be completed.
	Reporter report.Reporter

	warned map[string]string
}

// Due checks every reminder whose time has come and returns those it
// newly surfaced -- unanswered, and not reported before -- for the
// caller to announce, once per account. A reminder whose check fails
// keeps its entry and is reported through the Reporter; the error is
// only for a record or a view that cannot be read or written.
func (c *Checker) Due(ctx context.Context, now time.Time) ([]Entry, error) {
	f, err := Load(c.Root)
	if err != nil {
		return nil, err
	}
	byAccount, order := dueByAccount(f.Entries, c.Only, now)
	var surfaced []Entry
	var errs []error
	for _, account := range order {
		if ctx.Err() != nil {
			return surfaced, ctx.Err()
		}
		newly, checkErr := c.checkAccount(ctx, account, byAccount[account], now)
		surfaced = append(surfaced, newly...)
		if checkErr != nil {
			if ctx.Err() != nil {
				return surfaced, ctx.Err()
			}
			errs = append(errs, checkErr)
		}
	}
	return surfaced, errors.Join(errs...)
}

// dueByAccount groups the entries due at now (and in only, when it
// names one account) by account, in first-seen order.
func dueByAccount(entries []Entry, only string, now time.Time) (map[string][]Entry, []string) {
	byAccount := map[string][]Entry{}
	var order []string
	for _, e := range entries {
		if !e.IsDue(now) || (only != "" && !strings.EqualFold(e.Account, only)) {
			continue
		}
		account := strings.ToLower(e.Account)
		if _, seen := byAccount[account]; !seen {
			order = append(order, account)
		}
		byAccount[account] = append(byAccount[account], e)
	}
	return byAccount, order
}

// checkAccount settles one account's due reminders, returning those it
// newly surfaced. Per-entry failures are reported once each and keep
// their entries; only a record or view write failure is returned.
func (c *Checker) checkAccount(ctx context.Context, name string, entries []Entry, now time.Time) ([]Entry, error) {
	client, cache, err := c.client(name)
	if err != nil {
		for _, e := range entries {
			c.warnOnce(failure{entry: e, err: err})
		}
		return nil, nil
	}
	readOnly := c.readOnly(client)
	reader := related.NewCacheReader(cache)
	var newly []Entry
	var awaiting []awaiting
	var errs []error
	for _, e := range entries {
		if ctx.Err() != nil {
			return newly, ctx.Err()
		}
		settled, writeErr := c.settle(ctx, client, reader, e, now, readOnly, &awaiting)
		if settled {
			newly = append(newly, e)
		}
		if writeErr != nil {
			errs = append(errs, writeErr)
		}
	}
	if !readOnly {
		errs = append(errs, saveAwaiting(cache, awaiting))
	}
	return newly, errors.Join(errs...)
}

// awaiting is one surfaced reminder as the view holds it: the sent
// message and the folder the cache places it in, when known.
type awaiting struct {
	id     email.ID
	folder string
}

// settle checks one reminder and acts on the answer: a reply removes it,
// no reply surfaces it (in awaiting, and newly=true when this check is
// the one that first surfaced it). Under readOnly it reads and changes
// nothing. A failed check keeps the entry -- still awaiting when it was
// already surfaced -- and is reported once.
func (c *Checker) settle(ctx context.Context, client CheckClient, reader related.Reader, e Entry, now time.Time, readOnly bool, waiting *[]awaiting) (bool, error) {
	replied, folder, err := c.replyExists(ctx, client, reader, e, now)
	if err != nil {
		c.warnOnce(failure{entry: e, err: err})
		if e.Surfaced {
			*waiting = append(*waiting, awaiting{id: e.ID, folder: folder})
		}
		return false, nil
	}
	if replied {
		if readOnly {
			return false, nil
		}
		return false, remove(c.Root, e)
	}
	if readOnly {
		return false, nil
	}
	surfaced, err := MarkSurfacedIfDue(c.Root, e.Account, e.ID, e.Due)
	if err != nil {
		return false, fmt.Errorf("surface %s but could not update the follow-up record: %w",
			email.ComputeShortID(e.ID), err)
	}
	if !surfaced {
		// Re-recorded to a later Due while this check ran: the
		// reminder on record is not the one checked, so it is
		// neither surfaced nor gathered into the view.
		return false, nil
	}
	*waiting = append(*waiting, awaiting{id: e.ID, folder: folder})
	return !e.Surfaced, nil
}

// remove drops a reminder a reply settled, guarding on the Due the
// checker decided on so a re-recorded later reminder survives.
func remove(root string, e Entry) error {
	if err := RemoveIfDue(root, e.Account, e.ID, e.Due); err != nil {
		return fmt.Errorf("reply found for %s but could not update the follow-up record: %w",
			email.ComputeShortID(e.ID), err)
	}
	return nil
}

// replyExists reports whether the thread of the sent message holds a
// reply: a message linked to it by the header rule (package related),
// from someone other than the account's own addresses, dated after the
// sent message. The server's candidates join the cache's when the client
// is a mailclient.ConversationFinder; a client that is not one is
// checked against the cache alone. folder is the sent message's folder
// in the thread result, for the awaiting view.
//
// A check that fails is an error, never a "no reply": related leaves its
// cache result standing when the server cannot be asked and names why
// in Result.Warning, and that warning is failed here, because the reply
// could be among the candidates the server would not give. A truncated
// view is failed the same way -- the reply may be among the older
// messages the cap cut. Treating a partial view as an answer would
// surface (or close) reminders on a guess, and the next poll -- which
// retries -- is the honest answer.
func (c *Checker) replyExists(ctx context.Context, client CheckClient, reader related.Reader, e Entry, now time.Time) (bool, string, error) {
	seed := seedOf(ctx, client, e)
	opts := related.Options{Now: now, OwnAddresses: c.OwnAddresses}
	if finder, ok := any(client).(mailclient.ConversationFinder); ok {
		opts.Finder = finder
		opts.Accessor = client
	}
	res, err := related.Thread(ctx, reader, seed, opts)
	if err != nil {
		return false, "", err
	}
	folder := folderOf(res, e.ID)
	if res.Warning != "" {
		return false, folder, errors.New(res.Warning)
	}
	if res.Truncated {
		return false, folder, fmt.Errorf("thread view truncated to the newest %d messages; a reply may have been cut", related.MaxMessages)
	}
	sent := e.Sent
	if sent.IsZero() {
		sent = seed.EmailDate
	}
	for _, m := range res.Messages {
		if m.Email.ID == e.ID {
			continue
		}
		if !sent.IsZero() && !m.Email.EmailDate.After(sent) {
			continue
		}
		if c.isOwn(m.Email) {
			continue
		}
		return true, folder, nil
	}
	return false, folder, nil
}

// seedOf is the sent message the thread is built from: its summary as
// the client reads it when it can (the References a reply answers
// through), else the entry's own record of it. A summary that cannot be
// read is not fatal here -- the entry carries the Message-ID the header
// rule links by, and the server candidates in replyExists are the check
// that must not fail silently.
func seedOf(ctx context.Context, client CheckClient, e Entry) *email.Email {
	seed := &email.Email{ID: e.ID, MessageID: e.MessageID, Subject: e.Subject, EmailDate: e.Sent}
	if em, err := client.GetMessageSummaryContext(ctx, e.ID); err == nil && em != nil {
		return em
	}
	return seed
}

// folderOf is the folder res places id in, or "" when it does not hold
// it there.
func folderOf(res related.Result, id email.ID) string {
	for _, m := range res.Messages {
		if m.Email.ID == id {
			return m.Folder
		}
	}
	return ""
}

// isOwn reports whether em is from one of the owners' own addresses.
func (c *Checker) isOwn(em email.Email) bool {
	addr := related.SenderOf(&em)
	if addr == "" {
		return false
	}
	for own := range c.OwnAddresses {
		if strings.EqualFold(own, addr) {
			return true
		}
	}
	return false
}

// readOnly reports whether this account's checks must change nothing:
// the run is read-only or a dry run, or the account itself refuses.
func (c *Checker) readOnly(client CheckClient) bool {
	if c.ReadOnly {
		return true
	}
	if cfg := client.Config(); cfg != nil && (cfg.ReadOnly || cfg.DryRun) {
		return true
	}
	return mailclient.ClientRefuses(client)
}

// client is the named account's client and its cache, built once per
// checkAccount call.
func (c *Checker) client(name string) (CheckClient, cachedir.Account, error) {
	var acc *cfg_acc.AccountConfig
	for i := range c.Accounts {
		if strings.EqualFold(c.Accounts[i].Name, name) {
			acc = &c.Accounts[i]
			break
		}
	}
	if acc == nil {
		return nil, cachedir.Account{}, errAccountGone
	}
	if c.ClientFor == nil {
		return nil, cachedir.Account{}, errors.New("no way to reach the account")
	}
	client, err := c.ClientFor(*acc)
	if err != nil {
		return nil, cachedir.Account{}, err
	}
	var cache cachedir.Account
	if cfg := client.Config(); cfg != nil {
		cache = cfg.AccountCache
	}
	return client, cache, nil
}

// saveAwaiting rebuilds the account's "Awaiting reply" view from the
// reminders still unanswered: a saved set when there are any, and none
// (the view deleted) when a reply settled the last one.
func saveAwaiting(cache cachedir.Account, awaiting []awaiting) error {
	if cache.IsZero() {
		return nil
	}
	if len(awaiting) == 0 {
		return virtual.Delete(cache, AwaitingView)
	}
	ids := make([]email.ID, 0, len(awaiting))
	folders := make(map[email.ID]string, len(awaiting))
	for _, a := range awaiting {
		ids = append(ids, a.id)
		if a.folder != "" {
			folders[a.id] = a.folder
		}
	}
	view := &virtual.Mailbox{
		Name:        AwaitingView,
		Description: fmt.Sprintf("%d message(s) awaiting a reply", len(ids)),
		MessageIDs:  ids,
		FolderMap:   folders,
	}
	if err := virtual.Save(cache, view); err != nil {
		return fmt.Errorf("save the %q view: %w", AwaitingView, err)
	}
	return nil
}

// failure is a reminder whose check could not be completed.
type failure struct {
	entry Entry
	err   error
}

func (f failure) Error() string {
	// The subject leads, as the person reading the warning is chasing
	// it: short ID and account follow, then why it could not be checked.
	return fmt.Sprintf("%q (%s in %s): %v; the follow-up reminder stays",
		f.entry.Subject, email.ComputeShortID(f.entry.ID), f.entry.Account, f.err)
}

// warnOnce reports a failure the first time it is seen, and again only
// when the reason changes: a kept entry would otherwise warn on every
// poll.
func (c *Checker) warnOnce(f failure) {
	text, key := f.Error(), f.entry.Account+"\x00"+string(f.entry.ID)
	if c.warned == nil {
		c.warned = make(map[string]string, 1)
	}
	if last, seen := c.warned[key]; !seen || last != text {
		c.warned[key] = text
		report.Or(c.Reporter).Warnf("followup: %s", text)
	}
}
