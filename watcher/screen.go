package watcher

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/screener"
)

// Screener files messages out of an account's inbox into its Screener
// folder. The watcher names no backend and holds only a reader, so Run's
// caller supplies it, exactly as it supplies Archiver for muted threads.
type Screener func(ctx context.Context, account cfg_acc.AccountConfig, ids []email.ID) error

// screenTracker remembers, for one watch run, which screening refusals
// have already been reported, so a poll that screens nothing on every
// poll does not repeat the same line every poll.
type screenTracker struct {
	warned map[string]bool
}

// first reports whether key has not been seen in this run, recording it.
func (t *screenTracker) first(account, key string) bool {
	if t.warned == nil {
		t.warned = map[string]bool{}
	}
	k := account + "\x00" + key
	if t.warned[k] {
		return false
	}
	t.warned[k] = true
	return true
}

// noteScreenOnce reports text the first time this run refuses screening
// for account for key, and stays silent on later polls for the same
// reason. Without a tracker -- a checkAccount called outside Run -- a
// poll reports once for itself, which is all such a caller can mean.
func (d Deps) noteScreenOnce(rep report.Reporter, warn bool, account cfg_acc.AccountConfig, key, text string) {
	if d.screenTracker != nil && !d.screenTracker.first(account.Name, key) {
		return
	}
	if warn {
		rep.Warnf("%s", text)
		return
	}
	rep.Infof("%s", text)
}

// screenNewSenders takes the new mail of one account off the arrivals
// that are from senders feral does not know and files it in the Screener
// folder, returning what is left to announce. It runs after archiveMuted,
// so a muted thread's message is already gone from arrivals and is never
// also screened. Mail with a List-Id is never screened, and neither is
// mail from a known sender. When the known-sender lists cannot be read
// the set fails open and nothing is screened this poll.
//
// A screened message is silent only once it is filed: under --read-only,
// --dry-run, a refusing account, an mbox account, an Outlook cache
// holding default IDs, with no Screener supplied, or when the filing
// fails, every candidate is announced as ordinary new mail -- the
// watermark records it as seen either way, and a message left in the
// inbox must never also be left unannounced. A partly successful filing
// is handled per message, as archiveMuted handles it: what the server
// accepted stays screened, and only the refused ones are announced.
func (d Deps) screenNewSenders(ctx context.Context, rep report.Reporter, notifier Notifier,
	account cfg_acc.AccountConfig, arrivals []*email.Email) []*email.Email {
	if len(arrivals) == 0 || d.Config == nil || !account.Screener || ctx.Err() != nil {
		return arrivals
	}
	set, err := screener.LoadKnownSet(d.Config, account)
	if set.FailOpen() {
		d.noteScreenOnce(rep, true, account, "fail-open",
			fmt.Sprintf("watch: %s: new senders not screened: the known-sender lists could not be read (%v)", account.Name, err))
		return arrivals
	}
	keep, candidates := screenCandidates(arrivals, set)
	if len(candidates) == 0 {
		return arrivals
	}
	if reason := d.screenBlockReason(account); reason != "" {
		d.noteScreenOnce(rep, false, account, reason,
			fmt.Sprintf("watch: %s: %d message(s) from new senders left in the inbox: %s",
				account.Name, len(candidates), screenBlockText(reason)))
		return arrivals
	}
	return d.fileScreened(ctx, rep, notifier, account, arrivals, keep, candidates)
}

// screenCandidates splits arrivals into the mail to announce (a known
// sender's, and every message with a List-Id, which KnownMessage already
// counts as known) and the mail to screen (the rest).
func screenCandidates(arrivals []*email.Email, set *screener.KnownSet) (keep, candidates []*email.Email) {
	for _, em := range arrivals {
		if strings.TrimSpace(em.ListID) != "" || set.KnownMessage(em) {
			keep = append(keep, em)
			continue
		}
		candidates = append(candidates, em)
	}
	return keep, candidates
}

// screenBlockReason is why this poll may screen nothing for account, or
// "" when it may. The watcher-side half of the guards archiveMuted
// applies, plus an mbox account and an Outlook cache whose IDs change on
// a move: a recorded ID would name nothing after the move. The runner's
// Screener repeats the client-side half (mailclient.Refuses and the same
// cache rule on the client's own config), as archiveFromInbox does.
func (d Deps) screenBlockReason(account cfg_acc.AccountConfig) string {
	switch {
	case d.Config.ReadOnly:
		return "read-only"
	case d.Config.DryRun:
		return "dry-run"
	case account.RefusesChanges():
		return "refusing-account"
	case account.IsMbox():
		return "mbox"
	case meta.IDsChangeOnMove(d.Config.AccountCacheFor(account)):
		return "outlook-default-ids"
	case d.Screen == nil:
		return "no-screener"
	default:
		return ""
	}
}

// screenBlockText is what a refusal reason says in the log line.
func screenBlockText(reason string) string {
	switch reason {
	case "read-only":
		return "this session is --read-only"
	case "dry-run":
		return "this session is --dry-run"
	case "refusing-account":
		return "this account refuses changes"
	case "mbox":
		return "an mbox account has nowhere to screen mail to"
	case "outlook-default-ids":
		return "this account's cache holds Outlook default IDs that change on a move"
	default:
		return "no screener was supplied for this watcher"
	}
}

// fileScreened files candidates in the Screener folder and returns what
// is left to announce: the known senders' mail, plus any candidate the
// filing refused. Screened mail gets one aggregate line and, when a
// notifier is present, one aggregate notification -- never the --on-mail
// hook, which deliver runs only for what it is handed.
func (d Deps) fileScreened(ctx context.Context, rep report.Reporter, notifier Notifier,
	account cfg_acc.AccountConfig, arrivals, keep, candidates []*email.Email) []*email.Email {
	ids := make([]email.ID, 0, len(candidates))
	for _, em := range candidates {
		ids = append(ids, em.ID)
	}
	if err := d.Screen(ctx, account, ids); err != nil {
		var partial *mailclient.PartialMoveError
		if errors.As(err, &partial) {
			left, screened := leftAfterPartialScreen(arrivals, candidates, partial.Failed)
			rep.Warnf("watch: %s: screening new senders failed for %d of %d message(s): %v",
				account.Name, len(partial.Failed), len(candidates), err)
			notifyScreened(ctx, rep, notifier, account, screened)
			return left
		}
		rep.Warnf("watch: %s: screening %d message(s) from new senders failed: %v", account.Name, len(ids), err)
		return arrivals
	}
	notifyScreened(ctx, rep, notifier, account, len(candidates))
	return keep
}

// leftAfterPartialScreen is what a partly successful filing leaves to
// announce, and how many candidates it screened: every arrival except
// the candidates the server accepted.
func leftAfterPartialScreen(arrivals, candidates []*email.Email, failed []email.ID) ([]*email.Email, int) {
	failedSet := make(map[email.ID]bool, len(failed))
	for _, id := range failed {
		failedSet[id] = true
	}
	candidateSet := make(map[email.ID]bool, len(candidates))
	for _, em := range candidates {
		candidateSet[em.ID] = true
	}
	var left []*email.Email
	screened := 0
	for _, em := range arrivals {
		if candidateSet[em.ID] && !failedSet[em.ID] {
			screened++
			continue
		}
		left = append(left, em)
	}
	return left, screened
}

// notifyScreened reports one poll's screened mail as one aggregate: a
// log line always, and one desktop notification when a notifier is
// present. The notification names no message -- it has no ID -- and the
// --on-mail hook is not run for screened mail; that hook belongs to
// deliver, which never sees it. A quiet first poll's recordOnly notifier
// records ordinary arrivals instead of announcing them, so it is not
// handed a screened aggregate either; the log line is its record.
func notifyScreened(ctx context.Context, rep report.Reporter, notifier Notifier,
	account cfg_acc.AccountConfig, count int) {
	if count == 0 || ctx.Err() != nil {
		return
	}
	rep.Infof("watch: %s: %d message(s) from new senders screened", account.Name, count)
	if notifier == nil {
		return
	}
	if _, quiet := notifier.(recordOnly); quiet {
		return
	}
	news := []Notification{{
		Account: account.Name,
		Subject: fmt.Sprintf("%d message(s) from new senders screened", count),
	}}
	if err := notifier.Notify(ctx, news); err != nil {
		rep.Warnf("watch: %s: screened-mail notification failed: %v", account.Name, err)
	}
}
