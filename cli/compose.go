package cli

import (
	"fmt"
	"os"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/contactsui"
	"github.com/sarielhp/feral/email"

	"github.com/sarielhp/clihelp"
)

// ComposeCmd returns the clihelp.Command for interactive email composition.
func ComposeCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "write",
		Group:       "Messages",
		Description: "Write a message in your editor, then review.",
		UsageLine:   "feral write [flags] [recipient...]",
		LongDescription: "Each recipient, here and in -c and -b, is completed as Tab completes it in the " +
			"To field: a name or an alias becomes the best match from the contact book and the addresses " +
			"seen in mail, so `feral write bogi` opens addressed to Bogi. A whole address is kept, and " +
			"gains its contact's name only when it is exactly theirs; a word with no match is kept as " +
			"typed. The review screen shows the result before anything is sent.",
		Parameters: []clihelp.Param{
			{Name: "[recipient...]", Description: "Optional recipient email addresses or contact aliases.", Variadic: true, Complete: completeRecipients(session)},
		},
		Options: []clihelp.Option{
			clihelp.String(&flagComposeSubject, "-s, --subject <text>", "", "Email subject line."),
			withCompleter(clihelp.String(&flagComposeCc, "-c, --cc <address>", "", "Carbon copy (Cc) recipient address (comma-separated)."), completeRecipients(session)),
			withCompleter(clihelp.String(&flagComposeBcc, "-b, --bcc <address>", "", "Bcc recipient (comma-separated)."), completeRecipients(session)),
			withCompleter(clihelp.StringSlice(&flagComposeAttach, "-a, --attach <path>", nil, "Attach files; repeat, comma-separate, or quote a glob."), completeAttachments),
			clihelp.String(&flagComposeInclude, "-i, --include <path>", "", "Path to file containing initial email body."),
			clihelp.String(&flagComposeBody, "--body <text>", "", "Inline initial email body text."),
			clihelp.String(&flagComposeResume, "-r, --resume <id>", "", "Reopen a saved draft by ID (see 'drafts ls')."),
		},
		Args: clihelp.MinimumNArgs(0),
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

func runCompose(session *Session, recipients []string) error {
	if flagComposeResume != "" && composeContentGiven(recipients) {
		return fmt.Errorf("%w: --resume reopens a saved draft as it was; it cannot be combined with recipients or -s, -c, -b, -a, -i or --body (change them on the review screen)", app.ErrUsage)
	}
	body, err := resolveComposeBody()
	if err != nil {
		return err
	}
	attachments, err := expandAttachments(flagComposeAttach)
	if err != nil {
		return err
	}
	book, _ := contacts.LoadBook(contacts.DefaultPath(sessionCfg(session)))
	if err := checkRecipientsAreNotFiles(book, recipients); err != nil {
		return err
	}

	selectedAcc := ""
	if session != nil && session.Config != nil {
		selectedAcc = string(session.Config.SelectedAccount)
	}

	// Each recipient is completed as Tab completes one in the To field, so
	// `feral write bogi` opens addressed to Bogi rather than to "bogi".
	complete := writeCompleter(session, book)
	opts := ComposeOptions{
		To:          complete.ExpandAll(recipients),
		Cc:          complete.ExpandAll(email.SplitAddressList(flagComposeCc)),
		Bcc:         complete.ExpandAll(email.SplitAddressList(flagComposeBcc)),
		Subject:     flagComposeSubject,
		Body:        body,
		Attachments: attachments,
		Account:     selectedAcc,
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
func composeContentGiven(recipients []string) bool {
	return len(recipients) > 0 || flagComposeSubject != "" || flagComposeCc != "" || flagComposeBcc != "" ||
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
