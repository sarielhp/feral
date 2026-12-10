package runner

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/mailops"
	"github.com/sarielhp/feral/outbox"
	"github.com/sarielhp/feral/report"
)

// OutboxService manages inspection and flushing of the offline outbox spool.
type OutboxService struct {
	Rep report.Reporter
	Out io.Writer
	// Now is the clock a flush judges due times by; nil means time.Now.
	Now func() time.Time
	// SendClient builds the client a flush sends an account's entries
	// through; nil means mailops.GetClientForSending.
	SendClient func(*cfg_g.Config, string, report.Reporter) (mailclient.MailClient, *cfg_acc.AccountConfig, error)
}

func (s OutboxService) rep() report.Reporter { return report.Or(s.Rep) }

func (s OutboxService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// List returns all queued outbox messages for the configured cache root.
func (s OutboxService) List(config *cfg_g.Config) ([]outbox.Entry, error) {
	cacheRoot := ""
	if config != nil {
		cacheRoot = config.CacheRoot
	}
	return outbox.List(outbox.Dir(cacheRoot))
}

// Remove drops an outbox entry by ID from the cache root.
func (s OutboxService) Remove(config *cfg_g.Config, id string) error {
	return lockedOutbox(config, "outbox remove deletes queued mail; refused under --dry-run", func(dir string) error {
		return outbox.Remove(dir, id)
	})
}

// Release returns a held entry to be sent by the next flush. It sends
// nothing itself, so --read-only allows it; --dry-run, which writes nothing,
// refuses it.
func (s OutboxService) Release(config *cfg_g.Config, id string) error {
	return lockedOutbox(config, "outbox retry changes the queue; refused under --dry-run", func(dir string) error {
		return outbox.Release(dir, id)
	})
}

// lockedOutbox runs change on the outbox directory under its lock, the one
// a flush holds for its whole run, and refuses with refusal under --dry-run.
func lockedOutbox(config *cfg_g.Config, refusal string, change func(dir string) error) error {
	if config != nil && config.DryRun {
		return errors.New(refusal)
	}
	cacheRoot := ""
	if config != nil {
		cacheRoot = config.CacheRoot
	}
	dir := outbox.Dir(cacheRoot)
	release, err := dirlock.Guard(dir)
	if release != nil {
		defer release()
	}
	if err != nil {
		return fmt.Errorf("locking outbox %s: %w", dir, err)
	}
	return change(dir)
}

// ErrFlushRefused is returned when the session forbids sending: a flush
// transmits mail, which --read-only and --dry-run both exist to prevent.
var ErrFlushRefused = errors.New("outbox flush sends mail; refused under --read-only and --dry-run")

// Flush attempts transmission of every queued message that is due. One with
// a due time still ahead is left alone and is not in the results, so a flush
// run from cron does not fail merely because something is scheduled. One in a
// format newer than this build reads is always in them, as a failure: it is
// refused, never sent. So is one this build cannot read, listed Damaged by
// List alongside its failure: the flush proceeds on the readable entries and
// reports the damaged one, never sending it.
//
// It holds the outbox directory's lock for the whole run, so two flushes --
// say a cron job and an interactive one -- cannot both read the same entry and
// send it twice. The lock is the outbox directory's own: nothing on the
// SendEmail path takes it, so holding it across a send cannot deadlock against
// the account-cache lock the msgstore prefetch workers take.
func (s OutboxService) Flush(config *cfg_g.Config) ([]outbox.FlushResult, error) {
	if config != nil && (config.ReadOnly || config.DryRun) {
		return nil, ErrFlushRefused
	}
	cacheRoot := ""
	if config != nil {
		cacheRoot = config.CacheRoot
	}
	dir := outbox.Dir(cacheRoot)
	release, err := dirlock.Guard(dir)
	if release != nil {
		defer release()
	}
	if err != nil {
		return nil, fmt.Errorf("locking outbox %s: %w", dir, err)
	}
	entries, err := outbox.List(dir)
	if err != nil && len(entries) == 0 {
		return nil, err
	}
	now := s.now()
	clients := make(map[string]outboxSendClient)
	var results []outbox.FlushResult
	for _, e := range entries {
		// A held entry may have been sent; only the user releases it.
		if e.Held || (!e.TooNew() && !e.Damaged && !e.Due(now)) {
			continue
		}
		res := s.flushEntry(config, dir, e, clients)
		results = append(results, res)
	}
	return results, nil
}

type outboxSendClient struct {
	client mailclient.MailClient
	acc    cfg_acc.AccountConfig
}

// recordFailure notes a failed attempt on the entry, except when the account
// itself refused because it is read-only: that attempt never happened.
// hold sets aside an entry whose send may have happened: the next flush --
// every poll of feral watch -- would otherwise send it again, and a message
// whose answer was lost would arrive twice. The user checks Sent and either
// releases it (msg outbox retry) or removes it.
func (s OutboxService) hold(dir string, res outbox.FlushResult) outbox.FlushResult {
	if err := outbox.Hold(dir, res.ID); err != nil {
		s.rep().Warnf("Outbox message %s may have been sent, and holding it failed (%v): remove it before the next flush if it was", res.ID, err)
		return res
	}
	res.Held = true
	s.rep().Warnf("Outbox message %s may have been sent; held. Check Sent, then 'feral msg outbox retry %s' or 'feral msg outbox rm %s'", res.ID, res.ID, res.ID)
	return res
}

func (s OutboxService) recordFailure(dir string, e outbox.Entry, account string, sendErr error) outbox.FlushResult {
	if !errors.Is(sendErr, mailclient.ErrReadOnlyOperationBlocked) {
		if err := outbox.RecordAttempt(dir, e.ID, sendErr); err != nil {
			s.rep().Warnf("Recording the failed attempt on outbox entry %s: %v", e.ID, err)
		}
	}
	return outbox.FlushResult{ID: e.ID, Account: account, Subject: e.Subject, Success: false, Err: sendErr.Error()}
}

func (s OutboxService) flushEntry(config *cfg_g.Config, dir string, e outbox.Entry, clients map[string]outboxSendClient) outbox.FlushResult {
	item, raw, err := outbox.Get(dir, e.ID)
	if err != nil {
		return outbox.FlushResult{ID: e.ID, Account: e.Account, Subject: e.Subject, Success: false, Err: err.Error()}
	}

	cached, ok := clients[item.Account]
	if !ok {
		build := s.SendClient
		if build == nil {
			build = mailops.GetClientForSending
		}
		client, acc, err := build(config, item.Account, s.rep())
		if err != nil {
			return s.recordFailure(dir, e, e.Account, err)
		}
		cached = outboxSendClient{client: client, acc: *acc}
		clients[item.Account] = cached
	}
	client, acc := cached.client, cached.acc

	if err := client.SendEmail(raw); err != nil {
		res := s.recordFailure(dir, e, acc.Name, err)
		if sendOutcomeUnknown(err) {
			return s.hold(dir, res)
		}
		return res
	}

	contacts.RecordSentRecipients(config, raw)
	res := outbox.FlushResult{ID: e.ID, Account: acc.Name, Subject: e.Subject, Success: true}
	// A sent message left in the outbox is sent again by the next flush, so a
	// failed removal is reported, not dropped.
	if err := outbox.Remove(dir, e.ID); err != nil {
		res.Err = fmt.Sprintf("sent, but not removed from the outbox (remove %s before the next flush): %v", e.ID, err)
		s.rep().Warnf("Outbox message %s was sent but could not be removed: %v", e.ID, err)
		return res
	}
	s.rep().Successf("Outbox message %s delivered via %s", e.ID, acc.Name)
	return res
}
