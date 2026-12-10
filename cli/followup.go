package cli

import (
	"fmt"
	"time"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/when"

	"github.com/sarielhp/clihelp"
)

// msgFollowupCmd is `msg followup`: a reminder to chase a reply to mail
// the user sent; see package followup.
func msgFollowupCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "followup",
		Title:       "msg followup [flags] [<message-id>...]",
		Description: "Set a reminder to chase a reply.",
		LongDescription: "msg followup --by <time> <id> records a reminder on a message you sent, due at " +
			"that time (Q in the TUI, on a sent message, does the same). The record lives in followups.json " +
			"in the download directory, beside snooze.json. A watcher -- feral watch, or the one the TUI " +
			"runs while it is open -- checks each due reminder against the message's thread: a reply from " +
			"anyone else closes it silently; no reply surfaces it once, in a saved \"Awaiting reply\" view, " +
			"with one notification per account per poll. Without flags, msg followup lists what is being " +
			"followed up.",
		Notes: []clihelp.Note{
			{Heading: "Times", Text: "Local time, as msg send --at reads it: " + when.Forms + ". A time already past is refused."},
			{Heading: "Sent mail only", Text: "A reminder needs a message you sent: its From must be one of your own " +
				"addresses. The sender of a received message cannot be chased for a reply to it."},
			{Heading: "Read-only and dry runs", Text: "Recording a reminder is refused under --read-only and " +
				"--dry-run, like msg snooze: the record would describe a chase nobody is keeping. Listing is " +
				"always allowed, and forgetting under --dry-run is refused, since a dry run writes nothing."},
		},
		UsageLine: "feral msg followup [flags] [<message-id>...]",
		Parameters: []clihelp.Param{
			{Name: "[<message-id>...]", Description: "Message IDs (short 8-character or full), of mail you sent.", Variadic: true},
		},
		Options: []clihelp.Option{
			clihelp.String(&flagFollowupBy, "--by <time>", "", "Remind me by this time if no reply."),
			clihelp.Bool(&flagFollowupList, "-l, --list", false, "List follow-up reminders (the default)."),
			clihelp.Bool(&flagFollowupForget, "--forget", false, "Drop the reminders; move nothing."),
		},
		OptionsValidator: clihelp.ValidateOptions(
			clihelp.MutuallyExclusive("by", "list", "forget"),
			refuseBlankBy,
		),
		Run: func(ctx *clihelp.Context) error {
			return runFollowup(session, ctx.Args)
		},
		Examples: []clihelp.Example{
			{Line: "feral msg followup --by +3d abc123de", Description: "Chase a reply in three days"},
			{Line: "feral msg followup --by \"monday 9am\" abc123de", Description: "Chase it Monday morning"},
			{Line: "feral msg followup --list", Description: "List what is being followed up"},
			{Line: "feral msg followup --forget abc123de", Description: "Stop chasing one message"},
		},
	}
}

// refuseBlankBy refuses a --by given with no time, as send refuses a
// blank --at.
func refuseBlankBy(opts clihelp.Flags) error { return refuseBlankTime(opts, "by") }

func runFollowup(session *Session, refs []string) error {
	switch {
	case flagFollowupForget:
		return runFollowupForget(session, refs)
	case flagFollowupBy != "":
		return runFollowupBy(session, refs)
	case flagFollowupList && len(refs) > 0:
		return fmt.Errorf("%w: --list takes no message IDs", app.ErrUsage)
	case len(refs) > 0:
		return fmt.Errorf("%w: say by when: --by <time> (%s)", app.ErrUsage, when.Forms)
	default:
		return runFollowupList(session)
	}
}

func runFollowupBy(session *Session, refs []string) error {
	if len(refs) == 0 {
		return fmt.Errorf("%w: name the sent message to follow up", app.ErrUsage)
	}
	due, err := when.Future(flagFollowupBy, time.Now())
	if err != nil {
		return fmt.Errorf("%w: --by: %w", app.ErrUsage, err)
	}
	if refused := refuseLocalWrite(session, "msg followup", true); refused != nil {
		return refused
	}
	client, err := GetValidatedClient(session)
	if err != nil {
		return err
	}
	out := session.out()
	for _, ref := range refs {
		recorded, recErr := session.followuper().Record(session.Config, client, ref, due)
		if recErr != nil {
			return recErr
		}
		fmt.Fprintf(out, "%s Reminder set for %s if no reply by %s: %s\n",
			app.PrefixSuccess, email.ComputeShortID(recorded.ID), localTime(recorded.Due), recorded.Subject)
	}
	return nil
}

func runFollowupForget(session *Session, refs []string) error {
	if len(refs) == 0 {
		return fmt.Errorf("%w: name the followed-up messages to forget", app.ErrUsage)
	}
	// Forgetting records nothing false, so --read-only allows it; a dry
	// run promises no writes at all, so it refuses.
	if err := refuseLocalWrite(session, "msg followup --forget", false); err != nil {
		return err
	}
	forgotten, err := session.followuper().Forget(session.Config, refs)
	out := session.out()
	for _, e := range forgotten {
		fmt.Fprintf(out, "Forgot reminder for %s (%s): %s\n", email.ComputeShortID(e.ID), e.Account, e.Subject)
	}
	return err
}

func runFollowupList(session *Session) error {
	entries, err := session.followuper().List(session.Config)
	if err != nil {
		return err
	}
	if wantJSON() {
		return writeJSONList(session, entries)
	}
	out := session.out()
	if len(entries) == 0 {
		fmt.Fprintln(out, "Nothing is being followed up.")
		return nil
	}
	now := time.Now()
	for _, e := range entries {
		due := localTime(e.Due)
		if e.IsDue(now) {
			due = "due " + due
		}
		// The account column is measured in cells (terminal.Fit), so a
		// wide or combining name cannot push the rest of the line out
		// of step or split a character.
		fmt.Fprintf(out, "%s  %s  %s  %s\n", email.ComputeShortID(e.ID), terminal.Fit(e.Account, 12), due, e.Subject)
	}
	return nil
}
