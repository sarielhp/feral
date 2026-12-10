package runner

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/followup"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/mailops"
	"github.com/sarielhp/feral/related"
	"github.com/sarielhp/feral/report"
)

// FollowupService is `msg followup`: it records a reminder on a message
// the user sent, lists and forgets them, and builds the checker the
// watcher runs. It is the seam between the followup package, which
// names no backend, and the client factory.
type FollowupService struct {
	Rep report.Reporter
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// ClientFor builds an account's client for checking; nil means the
	// factory. Tests replace it.
	ClientFor func(acc cfg_acc.AccountConfig, config *cfg_g.Config) (followup.CheckClient, error)
}

func (s FollowupService) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

// Record records a reminder on the message ref names in the client's
// account cache, due at due. It refuses a message the user did not send
// -- a reminder is about chasing a reply to one's own mail -- and an
// account that refuses changes, whose record would describe a run it
// cannot finish.
func (s FollowupService) Record(config *cfg_g.Config, client mailclient.MailClient, ref string, due time.Time) (followup.Entry, error) {
	if config == nil || client == nil || client.Config() == nil {
		return followup.Entry{}, errors.New("no account")
	}
	if mailclient.Refuses(client) {
		return followup.Entry{}, fmt.Errorf("account %s is read-only; nothing was recorded", client.Config().SelectedAccount)
	}
	entry, err := s.entryFor(client, ref, due)
	if err != nil {
		return followup.Entry{}, err
	}
	if err := followup.Put(config.CacheRoot, entry); err != nil {
		return followup.Entry{}, err
	}
	return entry, nil
}

// entryFor resolves ref in the client's cache and builds its reminder,
// refusing mail the user did not send.
func (s FollowupService) entryFor(client mailclient.MailClient, ref string, due time.Time) (followup.Entry, error) {
	cfg := client.Config()
	id, _, err := cache.FindCachedEmailByID(cfg.AccountCache, ref)
	if err != nil {
		return followup.Entry{}, fmt.Errorf("message %s: %w", ref, err)
	}
	cached, err := msg.CachedEmail(cfg.AccountCache, id)
	if err != nil || cached == nil {
		return followup.Entry{}, fmt.Errorf("message %s not readable: %w", ref, err)
	}
	sender := related.SenderOf(cached)
	if sender == "" || !cfg.OwnAddresses()[sender] {
		return followup.Entry{}, fmt.Errorf("message %s was not sent by you; a follow-up reminder only applies to sent mail",
			email.ComputeShortID(id))
	}
	return followup.Entry{
		Account:   string(cfg.SelectedAccount),
		ID:        id,
		MessageID: cached.MessageID,
		Subject:   cached.Subject,
		Sent:      cached.EmailDate,
		Due:       due,
		Created:   s.now(),
	}, nil
}

// recorded is every follow-up reminder in config's download
// directory, the soonest due first: the record List and Select read.
func recorded(config *cfg_g.Config) ([]followup.Entry, error) {
	if config == nil {
		return nil, cfg_g.ErrNoAccounts
	}
	f, err := followup.Load(config.CacheRoot)
	if err != nil {
		return nil, err
	}
	return f.Entries, nil
}

// List returns every follow-up reminder, the soonest due first.
func (s FollowupService) List(config *cfg_g.Config) ([]followup.Entry, error) {
	return recorded(config)
}

// Forget drops the reminders refs name and leaves the messages where
// they are, returning those it dropped -- or, when a drop fails, those
// dropped before it, with the failure.
func (s FollowupService) Forget(config *cfg_g.Config, refs []string) ([]followup.Entry, error) {
	entries, err := s.Select(config, refs)
	if err != nil {
		return nil, err
	}
	dropped := entries[:0]
	for _, e := range entries {
		if err := followup.Remove(config.CacheRoot, e.Account, e.ID); err != nil {
			return dropped, err
		}
		dropped = append(dropped, e)
		if err := pruneAwaitingView(config, e); err != nil {
			return dropped, err
		}
	}
	return dropped, nil
}

// pruneAwaitingView drops e's message from its account's saved
// "Awaiting reply" view, deleting the view when it empties: the
// checker rebuilds that view only for accounts with reminders due,
// so a forgotten reminder would otherwise linger there forever.
// Forgetting is allowed under --read-only (it records nothing that
// did not happen), so the prune is too; under --dry-run nothing is
// written at all, as the CLI's refusal of the forget itself already
// promises.
func pruneAwaitingView(config *cfg_g.Config, e followup.Entry) error {
	if config == nil || config.DryRun || cfg_g.LocalWritesForbidden() {
		return nil
	}
	cache, ok := awaitingCache(config, e.Account)
	if !ok {
		return nil
	}
	view, err := virtual.Load(cache, followup.AwaitingView)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the %q view to forget %s: %w", followup.AwaitingView, email.ComputeShortID(e.ID), err)
	}
	kept := view.MessageIDs[:0]
	for _, id := range view.MessageIDs {
		if id != e.ID {
			kept = append(kept, id)
		}
	}
	if len(kept) == len(view.MessageIDs) {
		return nil
	}
	delete(view.FolderMap, e.ID)
	if len(kept) == 0 {
		return virtual.Delete(cache, followup.AwaitingView)
	}
	view.MessageIDs = kept
	view.Description = fmt.Sprintf("%d message(s) awaiting a reply", len(kept))
	return virtual.Save(cache, view)
}

// awaitingCache is the cache holding account's awaiting view: the
// account's own cache under the root, or the session's recorded
// account cache when the account is the selected one and no root
// names it.
func awaitingCache(config *cfg_g.Config, account string) (cachedir.Account, bool) {
	if acc, err := cfg_g.Lookup(config.Accounts, account); err == nil {
		if cache := config.AccountCacheFor(*acc); !cache.IsZero() {
			return cache, true
		}
	}
	if config.AccountCache.IsZero() || !strings.EqualFold(string(config.SelectedAccount), account) {
		return cachedir.Account{}, false
	}
	return config.AccountCache, true
}

// Select returns the reminders refs name, refusing a ref that names
// none.
func (s FollowupService) Select(config *cfg_g.Config, refs []string) ([]followup.Entry, error) {
	entries, err := recorded(config)
	if err != nil {
		return nil, err
	}
	matched, unknown := followup.Select(entries, refs)
	if len(unknown) > 0 {
		return nil, fmt.Errorf("no follow-up reminder for: %s", strings.Join(unknown, ", "))
	}
	return matched, nil
}

// checker is a followup.Checker over the configured accounts, reaching
// each through the factory. Under --read-only or --dry-run it is built
// told so, and it reads without changing the record or the view.
func (s FollowupService) checker(config *cfg_g.Config, only string) *followup.Checker {
	clientFor := s.ClientFor
	if clientFor == nil {
		rep := report.Or(s.Rep)
		clientFor = func(acc cfg_acc.AccountConfig, config *cfg_g.Config) (followup.CheckClient, error) {
			return mailops.NewMailClient(acc, config, rep)
		}
	}
	return &followup.Checker{
		Root:         config.CacheRoot,
		Accounts:     config.Accounts,
		Only:         only,
		OwnAddresses: config.OwnAddresses(),
		ReadOnly:     config.ReadOnly || config.DryRun,
		Reporter:     s.Rep,
		ClientFor: func(acc cfg_acc.AccountConfig) (followup.CheckClient, error) {
			return clientFor(acc, config)
		},
	}
}
