package cli

import (
	"fmt"
	"os"
	"slices"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/contactsui"

	"github.com/sarielhp/clihelp"
)

// ComposeCmd returns the clihelp.Command for interactive email composition.
func ComposeCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "write",
		Group:       "Messages",
		Description: "Write a message in your editor, then review.",
		UsageLine:   "feral write [flags] [recipient...]",
		LongDescription: "Each recipient, here and in -c and -b, must be an exact alias, a contact's full " +
			"name, one whole word of a name, or a whole address; an address gains its contact's name only " +
			"when it is exactly theirs. Anything else, and anything ambiguous, is an error before the " +
			"compose screen opens: command-line recipients are never fuzzy-matched. Inside the compose " +
			"screen, Tab completion and the F5 picker do search fuzzily.",
		Parameters: []clihelp.Param{
			{Name: "[recipient...]", Description: "Exact alias, full name, one whole name word, or address.", Variadic: true, Complete: completeRecipients(session)},
		},
		Options: composeFlagOptions(session, true),
		Args:    clihelp.MinimumNArgs(0),
		OptionsValidator: clihelp.ValidateOptions(
			clihelp.MutuallyExclusive("body", "include"),
		),
		Run: func(ctx *clihelp.Context) error {
			return runCompose(session, ctx.Args)
		},
		Examples: []clihelp.Example{
			{Line: `feral write`, Description: "Open interactive editor to compose a new message"},
			{Line: `feral write boss@company.com -s "Status Report"`, Description: "Compose email with pre-filled recipient and subject"},
			{Line: `feral write -s "Patch review" -a fix.patch dev-list`, Description: "Compose with attachment and contact alias"},
			{Line: `feral write -i notes.txt colleague@example.com`, Description: "Compose starting with body from file in editor"},
			{Line: `feral write -a "*.pdf" -a notes.txt boss@company.com`, Description: "Attach every PDF here, quoted so feral expands it, and one more file"},
			{Line: `feral write boss < notes.txt`, Description: "Start the body from a file redirected to stdin; boss is a contact alias"},
			{Line: `feral write --resume 2026/09/30/125`, Description: "Reopen a saved draft on the review screen"},
		},
	}
}

// composeFlagOptions is the flag set write and tui share: the -s, -c, -b, -a,
// -i and --body flags bound to one set of variables. Only write adds --resume;
// tui reaches a resumed draft through its write subcommand.
func composeFlagOptions(session *Session, resume bool) []clihelp.Option {
	opts := []clihelp.Option{
		clihelp.String(&flagComposeSubject, "-s, --subject <text>", "", "Email subject line."),
		withCompleter(clihelp.String(&flagComposeCc, "-c, --cc <address>", "", "Carbon copy (Cc) recipient address (comma-separated)."), completeRecipients(session)),
		withCompleter(clihelp.String(&flagComposeBcc, "-b, --bcc <address>", "", "Bcc recipient (comma-separated)."), completeRecipients(session)),
		withCompleter(clihelp.StringSlice(&flagComposeAttach, "-a, --attach <path>", nil, "Attach files; repeat, comma-separate, or quote a glob."), completeAttachments),
		clihelp.String(&flagComposeInclude, "-i, --include <path>", "", "Path to file containing initial email body."),
		clihelp.String(&flagComposeBody, "--body <text>", "", "Inline initial email body text."),
	}
	if resume {
		opts = append(opts, clihelp.String(&flagComposeResume, "-r, --resume <id>", "", "Reopen a saved draft by ID (see 'drafts ls')."))
	}
	return opts
}

// composeRequest is one opening of the compose screen. rawTo holds recipients
// as typed, to be resolved strictly in openCompose; to holds recipients a
// caller already resolved (the smart arguments of tui), and attachments the
// extra files it resolved beside them.
type composeRequest struct {
	rawTo       []string
	to          []string
	attachments []string
}

func runCompose(session *Session, recipients []string) error {
	return openCompose(session, composeRequest{rawTo: recipients})
}

// openCompose is the one road from write, tui write and the smart arguments
// of tui to the compose screen: recipients are resolved strictly before
// anything starts, so an unknown or ambiguous one is an error, never a guess.
func openCompose(session *Session, req composeRequest) error {
	if flagComposeResume != "" && composeContentGiven(req) {
		return fmt.Errorf("%w: --resume reopens a saved draft as it was; it cannot be combined with recipients or -s, -c, -b, -a, -i or --body (change them on the review screen)", app.ErrUsage)
	}
	body, err := resolveComposeBody()
	if err != nil {
		return err
	}
	flagAttachments, err := expandAttachments(flagComposeAttach)
	if err != nil {
		return err
	}
	book, _ := contacts.LoadBook(contacts.DefaultPath(sessionCfg(session)))
	if err = checkRecipientsAreNotFiles(book, req.rawTo); err != nil {
		return err
	}
	complete := writeCompleter(session, book)
	to, err := req.expandedTo(complete)
	if err != nil {
		return err
	}
	cc, err := expandExactList(complete, []string{flagComposeCc})
	if err != nil {
		return err
	}
	bcc, err := expandExactList(complete, []string{flagComposeBcc})
	if err != nil {
		return err
	}
	opts := ComposeOptions{
		To:          to,
		Cc:          cc,
		Bcc:         bcc,
		Subject:     flagComposeSubject,
		Body:        body,
		Attachments: mergeAttachments(flagAttachments, req.attachments),
		Account:     selectedAccountName(session),
	}
	if flagComposeResume != "" {
		path, err := draftStore(session).Resolve(flagComposeResume)
		if err != nil {
			return fmt.Errorf("%w: %v", app.ErrUsage, err)
		}
		opts.DraftPath = path
	}
	return session.tui().Compose(session.Config, opts)
}

// expandedTo is the request's To recipients: its own when a caller resolved
// them, else the raw ones resolved strictly here.
func (req composeRequest) expandedTo(complete contactsui.Completer) ([]string, error) {
	if req.to != nil {
		return req.to, nil
	}
	return expandExactList(complete, req.rawTo)
}

// expandExactList resolves items strictly, as a usage error naming the
// recipient rather than the resolver.
func expandExactList(complete contactsui.Completer, items []string) ([]string, error) {
	out, err := complete.ExpandAllExact(items)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", app.ErrUsage, err)
	}
	return out, nil
}

// mergeAttachments joins the -a flags' files with a caller's own, listing a
// file named by both once.
func mergeAttachments(flagAttachments, extra []string) []string {
	out := append([]string(nil), flagAttachments...)
	for _, path := range extra {
		if !slices.Contains(out, path) {
			out = append(out, path)
		}
	}
	return out
}

func selectedAccountName(session *Session) string {
	if session != nil && session.Config != nil {
		return string(session.Config.SelectedAccount)
	}
	return ""
}

// writeCompleter is what the compose screen's To field completes from: book,
// the addresses seen in mail and the account's blacklist.
func writeCompleter(session *Session, book *contacts.Book) contactsui.Completer {
	cfg := sessionCfg(session)
	history, _ := contacts.LoadHistory(contacts.DefaultHistoryPath(cfg))
	c := contactsui.Completer{Book: book, History: history}
	if cfg != nil {
		c.Blacklist = cfg.Policy.Blacklist
	}
	return c
}

// composeContentGiven reports whether the command line supplied any part of
// the message, which --resume would otherwise silently ignore.
func composeContentGiven(req composeRequest) bool {
	return len(req.rawTo) > 0 || len(req.to) > 0 || len(req.attachments) > 0 || composeFlagsGiven()
}

// composeFlagsGiven reports whether any flag write and tui share was given,
// which on tui alone already asks for the compose screen.
func composeFlagsGiven() bool {
	return flagComposeSubject != "" || flagComposeCc != "" || flagComposeBcc != "" ||
		len(flagComposeAttach) > 0 || flagComposeInclude != "" || flagComposeBody != ""
}

func resolveComposeBody() (string, error) {
	if flagComposeBody != "" {
		return flagComposeBody, nil
	}
	if flagComposeInclude == "" {
		return composeBodyFromStdin()
	}
	bytes, err := os.ReadFile(flagComposeInclude)
	if err != nil {
		return "", fmt.Errorf("%w: failed to read included body file %s: %v", app.ErrUsage, flagComposeInclude, err)
	}
	return string(bytes), nil
}

// composeBodyFromStdin is the body redirected or piped into write: `write
// boss < notes.txt`. The editor and the review screen still get the
// terminal, since the TUI opens /dev/tty when stdin is not one. A resumed
// draft has its own body, so stdin is left alone.
func composeBodyFromStdin() (string, error) {
	if flagComposeResume != "" {
		return "", nil
	}
	body, _, err := readRedirectedStdin()
	return body, err
}
