package cli

import (
	"fmt"

	"github.com/sarielhp/clihelp"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// msg flag and msg unflag: the star/flag on messages named by ID. The
// flag is a server fact on every backend that has one -- Gmail's
// STARRED label, JMAP's $flagged keyword, Outlook's flag status -- so
// both commands are server mutations, refused under --read-only and
// --dry-run like the mutators they go through: a flag recorded locally
// for a change the server never got would show a star that is not
// there. The TUI's * key does the same for the selection.

func msgFlagCmd(session *Session) clihelp.Command {
	return msgSetFlaggedCmd(session, true)
}

func msgUnflagCmd(session *Session) clihelp.Command {
	return msgSetFlaggedCmd(session, false)
}

func msgSetFlaggedCmd(session *Session, flagged bool) clihelp.Command {
	name, desc := "flag", "Flag messages as starred."
	exampleDesc := "Flag one message"
	if !flagged {
		name, desc, exampleDesc = "unflag", "Clear the flag from messages.", "Unflag one message"
	}
	return clihelp.Command{
		Name:        name,
		Title:       fmt.Sprintf("msg %s <message-id...>", name),
		Description: desc,
		Notes: []clihelp.Note{
			{Heading: "Backends", Text: "Gmail (STARRED label), JMAP ($flagged keyword) and Outlook (flag status) carry a flag; " +
				"an mbox account and an IMAP account refuse it as not supported."},
			{Heading: "Read-only and dry runs", Text: "Refused under --read-only and --dry-run: the flag is recorded locally only when the server accepted it."},
		},
		UsageLine: fmt.Sprintf("feral msg %s <message-id...>", name),
		Parameters: []clihelp.Param{
			{Name: "<message-id...>", Description: "One or more message IDs (short 8-character or full).", Variadic: true},
		},
		Args: clihelp.MinimumNArgs(1),
		Run: func(ctx *clihelp.Context) error {
			return setFlaggedByIDs(session, ctx.Args, flagged)
		},
		Examples: []clihelp.Example{
			{Line: fmt.Sprintf("feral msg %s abc123de", name), Description: exampleDesc},
			{Line: fmt.Sprintf("feral msg %s abc123de 9f8e7d6c", name), Description: "Several at once"},
		},
	}
}

// setFlaggedByIDs sets or clears the flag on the messages refs name in
// the selected account's cache. Every reference is resolved before
// anything is sent, so one unknown ID flags nothing rather than half
// the list; a partial server refusal flags the rest and reports both.
func setFlaggedByIDs(session *Session, refs []string, flagged bool) error {
	what := "msg flag"
	if !flagged {
		what = "msg unflag"
	}
	if err := refuseLocalWrite(session, what, true); err != nil {
		return err
	}
	client, err := GetValidatedClient(session)
	if err != nil {
		return err
	}
	if mailclient.Refuses(client) {
		account := ""
		if cfg := client.Config(); cfg != nil {
			account = string(cfg.SelectedAccount)
		}
		if account == "" && session.Config != nil {
			account = string(session.Config.SelectedAccount)
		}
		return fmt.Errorf("%s refused: account %q is read-only; the server change is simulated and its local records would describe a change that did not happen", what, account)
	}
	cfg := client.Config()
	if cfg == nil || cfg.AccountCache.IsZero() {
		return fmt.Errorf("%s refused: the selected account has no cache to resolve message IDs in", what)
	}
	ids := make([]email.ID, 0, len(refs))
	seen := make(map[email.ID]bool, len(refs))
	for _, ref := range refs {
		id, _, refErr := cache.FindCachedEmailByID(cfg.AccountCache, ref)
		if refErr != nil {
			return fmt.Errorf("message %s: %w", ref, refErr)
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	err = client.SetFlagged(ids, flagged)
	if accepted := mailclient.AcceptedIDs(ids, err); len(accepted) > 0 {
		verb := "Flagged"
		if !flagged {
			verb = "Unflagged"
		}
		fmt.Fprintf(session.out(), "%s %s %d message(s)\n", app.PrefixSuccess, verb, len(accepted))
	}
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}
