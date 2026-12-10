package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/outbox"

	"github.com/sarielhp/clihelp"
)

// OutboxCmd creates the outbox parent command.
func OutboxCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "outbox",
		Group:       "Messages",
		Description: "Manage offline outbound email queue.",
		LongDescription: "Inspect, transmit, or delete messages spooled to the local outbox when offline, queued via msg send --queue, " +
			"or scheduled via msg send --at. A scheduled message is sent by the first flush at or after its due time: " +
			"feral watch flushes after every clean poll, and so does outbox flush run by hand or from cron. " +
			"Nothing else sends it -- the TUI's own watcher never flushes -- so with neither running it waits. " +
			"A message whose send may have happened -- the server failed or its answer was lost after it was sent -- " +
			"is held instead of being sent again by every flush: check Sent, then retry or rm it.",
		UsageLine: "feral msg outbox <ls | flush | retry <id>... | rm <id>...>",
		Subcommands: []clihelp.Command{
			outboxListCmd(session),
			outboxFlushCmd(session),
			outboxRetryCmd(session),
			outboxRemoveCmd(session),
		},
		Examples: []clihelp.Example{
			{Line: "feral msg outbox ls", Description: "List all spooled messages"},
			{Line: "feral msg outbox flush", Description: "Transmit every queued message that is due"},
			{Line: "feral msg outbox retry 20261011-134500-0001", Description: "Send a held message again"},
			{Line: "feral msg outbox rm 20261011-134500-0001", Description: "Delete a queued message"},
		},
	}
}

func outboxListCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "ls",
		Aliases:     []string{"list"},
		Description: "List queued messages in outbox.",
		UsageLine:   "feral msg outbox ls",
		Run: func(*clihelp.Context) error {
			return runOutboxList(session)
		},
	}
}

func outboxFlushCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "flush",
		Description: "Transmit queued messages that are due.",
		UsageLine:   "feral msg outbox flush",
		Run: func(*clihelp.Context) error {
			return runOutboxFlush(session)
		},
	}
}

func outboxRetryCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "retry",
		Description: "Send held messages again on next flush.",
		LongDescription: "A held message may already have been delivered: its send failed in a way that leaves the outcome " +
			"unknown. Look for it in the account's Sent folder first; retry only one that is not there, and rm one that is.",
		UsageLine: "feral msg outbox retry <id>...",
		Args:      clihelp.MinimumNArgs(1),
		Run: func(ctx *clihelp.Context) error {
			return runOutboxRetry(session, ctx.Args)
		},
	}
}

func runOutboxRetry(session *Session, ids []string) error {
	return outboxByID{
		dryRun: "[DRY-RUN] Would return held outbox message %s to the queue\n",
		done:   "Outbox message %s will be sent by the next flush\n",
		apply:  session.outbox().Release,
	}.run(session, ids)
}

func outboxRemoveCmd(session *Session) clihelp.Command {
	return newRemoveByIDCmd("Delete queued messages from outbox.", "feral msg outbox rm <id>...", func(ids []string) error {
		return runOutboxRemove(session, ids)
	})
}

func runOutboxList(session *Session) error {
	entries, listErr := session.outbox().List(sessionCfg(session))
	if listErr != nil && len(entries) == 0 {
		return listErr
	}
	// A damaged entry is listed (marked by dueLabel) and the listing's
	// failure is still returned, so it is shown and not passed over.
	if wantJSON() {
		if err := writeJSONList(session, entries); err != nil {
			return err
		}
		return listErr
	}
	if len(entries) == 0 {
		fmt.Fprintln(session.out(), "Outbox is empty.")
		return listErr
	}
	for _, e := range entries {
		toStr := strings.Join(e.To, ", ")
		fmt.Fprintf(session.out(), "%-24s  %s  %s  %-16s  %s  %s\n",
			e.ID, truncateField(e.Account, 12), e.CreatedAt.Format("2006-01-02 15:04"), dueLabel(e), truncateField(toStr, 20), e.Subject)
	}
	return listErr
}

// dueLabel is when an entry is sent, in local time: "now" for the next flush.
func dueLabel(e outbox.Entry) string {
	switch {
	case e.TooNew():
		return fmt.Sprintf("format %d (newer)", e.Format)
	case e.Damaged:
		return "damaged"
	case e.Held:
		return "held: check Sent"
	case e.SendAfter.IsZero():
		return "now"
	default:
		return e.SendAfter.Local().Format("2006-01-02 15:04")
	}
}

// reportWaiting tells how many messages wait for a later time, and when the
// first is due; with none, and nothing flushed, the outbox is empty.
func reportWaiting(session *Session, flushed int) {
	entries, _ := session.outbox().List(sessionCfg(session))
	now := time.Now()
	waiting := 0
	var next time.Time
	held := 0
	for _, e := range entries {
		if e.Held {
			held++
			continue
		}
		if e.TooNew() || e.Due(now) {
			continue
		}
		waiting++
		if next.IsZero() || e.SendAfter.Before(next) {
			next = e.SendAfter
		}
	}
	if held > 0 {
		fmt.Fprintf(session.out(), "%d message(s) held: each may have been sent; see 'feral msg outbox ls'.\n", held)
	}
	switch {
	case waiting > 0:
		fmt.Fprintf(session.out(), "%d message(s) scheduled for later; the next is due %s.\n",
			waiting, next.Local().Format("2006-01-02 15:04"))
	case flushed == 0 && held == 0:
		fmt.Fprintln(session.out(), "Outbox is empty.")
	}
}

func runOutboxFlush(session *Session) error {
	cfg := sessionCfg(session)
	if cfg != nil && cfg.DryRun {
		return previewOutboxFlush(session)
	}
	results, err := session.outbox().Flush(cfg)
	if err != nil {
		return err
	}
	if wantJSON() {
		if err := writeJSONList(session, results); err != nil {
			return err
		}
		return flushFailure(results)
	}
	if len(results) == 0 {
		reportWaiting(session, 0)
		return nil
	}
	successes := 0
	for _, r := range results {
		switch {
		case r.Success && r.Err != "":
			successes++
			fmt.Fprintf(session.out(), "✔ Sent [%s] %s (%s), but: %s\n", r.Account, r.Subject, r.ID, r.Err)
		case r.Success:
			successes++
			fmt.Fprintf(session.out(), "✔ Sent [%s] %s (%s)\n", r.Account, r.Subject, r.ID)
		case r.Held:
			fmt.Fprintf(session.out(), "? Held [%s] %s (%s): may have been sent: %s\n", r.Account, r.Subject, r.ID, r.Err)
		default:
			fmt.Fprintf(session.out(), "✗ Failed [%s] %s (%s): %s\n", r.Account, r.Subject, r.ID, r.Err)
		}
	}
	fmt.Fprintf(session.out(), "Flushed %d message(s): %d sent, %d failed.\n", len(results), successes, len(results)-successes)
	reportWaiting(session, len(results))
	return flushFailure(results)
}

// flushFailure is the error a flush exits with: any unsent message, or a sent
// one still in the outbox (which the next flush would send again), fails the
// command, so a script or cron job sees it.
func flushFailure(results []outbox.FlushResult) error {
	bad := 0
	for _, r := range results {
		if !r.Success || r.Err != "" {
			bad++
		}
	}
	if bad == 0 {
		return nil
	}
	return fmt.Errorf("%d of %d outbox message(s) did not flush cleanly", bad, len(results))
}

// previewOutboxFlush is flush under --dry-run: it names what would be sent,
// and what is not due yet, and sends nothing, nor records any attempt.
func previewOutboxFlush(session *Session) error {
	entries, listErr := session.outbox().List(sessionCfg(session))
	if listErr != nil && len(entries) == 0 {
		return listErr
	}
	if len(entries) == 0 {
		fmt.Fprintln(session.out(), "Outbox is empty.")
		return listErr
	}
	now := time.Now()
	for _, e := range entries {
		switch {
		case e.Damaged:
			fmt.Fprintf(session.out(), "[DRY-RUN] Would refuse damaged %s: its entry file cannot be read\n", e.ID)
		case e.TooNew():
			fmt.Fprintf(session.out(), "[DRY-RUN] Would refuse %s: format %d, written by a newer feral\n", e.ID, e.Format)
		case e.Held:
			fmt.Fprintf(session.out(), "[DRY-RUN] Held, not sent: [%s] %s (%s)\n", e.Account, e.Subject, e.ID)
		case !e.Due(now):
			fmt.Fprintf(session.out(), "[DRY-RUN] Not due until %s: [%s] %s (%s)\n",
				e.SendAfter.Local().Format("2006-01-02 15:04"), e.Account, e.Subject, e.ID)
		default:
			fmt.Fprintf(session.out(), "[DRY-RUN] Would send [%s] %s (%s)\n", e.Account, e.Subject, e.ID)
		}
	}
	return listErr
}

func runOutboxRemove(session *Session, ids []string) error {
	return outboxByID{
		dryRun: "[DRY-RUN] Would remove outbox message %s\n",
		done:   "Removed outbox message %s\n",
		apply:  session.outbox().Remove,
	}.run(session, ids)
}

// outboxByID is a change to outbox entries named by ID: under --dry-run it
// says what it would do to each, else it applies itself to each in turn and
// stops at the first failure.
type outboxByID struct {
	dryRun, done string
	apply        func(*cfg_g.Config, string) error
}

func (a outboxByID) run(session *Session, ids []string) error {
	cfg := sessionCfg(session)
	for _, id := range ids {
		if cfg != nil && cfg.DryRun {
			fmt.Fprintf(session.out(), a.dryRun, id)
			continue
		}
		if err := a.apply(cfg, id); err != nil {
			return err
		}
		fmt.Fprintf(session.out(), a.done, id)
	}
	return nil
}
