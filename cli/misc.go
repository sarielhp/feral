package cli

import (
	"strings"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/show"

	"github.com/sarielhp/clihelp"
)

// ScanCmd returns the clihelp.Command for the scan command.
func ScanCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "scan",
		Group:       "Daily",
		Description: "Scan folders matching label prefix for spam.",
		LongDescription: "Scan all folders starting with the given label prefix (case-insensitive) for spam emails using Bogofilter. " +
			"The folders are in the default account (`account default`) unless the prefix names one (`%work:inbox`, or -A); " +
			"`%all:inbox` scans every account. `feral %` is this command for the inbox.",
		UsageLine: "feral scan <lbl_prefix> [flags]",
		Parameters: []clihelp.Param{
			{Name: "<lbl_prefix>", Description: "Label prefix to scan (e.g. inbox)", Complete: CompleteLabelRefs},
		},
		// Two flags, because they are two things. One string with an optional
		// value carried a boolean as the literal "true" and an address
		// otherwise, and every reader downstream had to decode it. The set is
		// shared with the root's bare `%label` form, which runs the same helper.
		Options: scanOptions(),
		Examples: []clihelp.Example{
			{Line: "feral scan inbox"},
			{Line: "feral scan inbox -m"},
			{Line: "feral scan receipts --move-from spammer@example.com"},
		},
		Args: clihelp.MaximumNArgs(1),
		Run: func(ctx *clihelp.Context) error {
			args := ctx.Args
			if len(args) == 0 {
				ctx.App.RenderCommand(clihelp.Options{Writer: ctx.Stdout}, "scan")
				return nil
			}
			// The bare form `feral %inbox` runs the same helper, so the two
			// spellings cannot disagree. They did: this copy compared the raw
			// argument against "inbox" to decide whether the inbox had been
			// named explicitly, which stopped being true the moment a label
			// carried its sigil -- so `scan %inbox` silently lost the cached
			// classification clearing that naming the inbox is what licenses.
			return scanLabelRef(session, args[0])
		},
	}
}

// ShowCmd returns the clihelp.Command for the show command.
func ShowCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "show",
		Group:       "Daily",
		Description: "Show emails by label prefix or message ID.",
		UsageLine:   "feral msg show <lbl_prefix|message-id> [message-id] [flags]",
		Parameters: []clihelp.Param{
			{Name: "<lbl_prefix|message-id>", Description: "Folder prefix, message ID, or virtual/<name>", Complete: CompleteLabelRefs},
			{Name: "[message-id]", Description: "Message ID or prefix within the folder"},
		},
		Options: []clihelp.Option{
			clihelp.Bool(&flagShowWeb, "-w, --web", false, "Open the HTML body of the email in your configured browser"),
			clihelp.Bool(&flagShowRaw, "--raw", false, "Output verbatim unformatted RFC822 message to stdout"),
		},
		Examples: []clihelp.Example{
			{Line: "feral msg show receipts"},
			{Line: "feral msg show receipts 1234abcd"},
			{Line: "feral msg show receipts 1234abcd --web"},
			{Line: "feral msg show 1234abcd --raw", Description: "Output raw RFC822 message for piping"},
			{Line: "feral msg show 19f3a8216d52dfc6", Description: "Show a message by ID alone, downloading it if needed"},
			{Line: "feral msg show virtual/last", Description: "List a saved result set from the local cache"},
		},
		Notes: []clihelp.Note{
			{
				Heading: "Saved searches",
				Text: "A search, `last`, or a contact's latest mail saves its result set " +
					"under the account that produced it, named after the query. " +
					"`msg show virtual/<name>` lists one from the local cache -- no such " +
					"folder exists on the server -- and F7 in the TUI browses them all.",
			},
			{
				Heading: "Which account",
				Text: "A folder is looked for in the default account (`account default`) unless " +
					"the reference names one -- `%work:inbox`, or -A -- and in every account " +
					"with `%all:inbox`. A message ID alone is looked for in every account.",
			},
			{
				Heading: "JSON output",
				Text: "With --json a folder listing is one JSON array with an element per matched " +
					"folder in each account covered -- {account, folder, message_ids, total} -- even when " +
					"only one folder matches, so the output always parses. A message shown by ID " +
					"is a single JSON object.",
			},
		},
		Args: clihelp.RangeArgs(1, 2),
		Run: func(ctx *clihelp.Context) error {
			args := ctx.Args
			labelPrefix := args[0]
			targetMsgID := ""
			if len(args) > 1 {
				targetMsgID = args[1]
			}
			return session.mail().Show(show.Options{Web: flagShowWeb, Raw: flagShowRaw, JSON: wantJSON()}, session.Config, labelPrefix, targetMsgID)
		},
	}
}

// selectedAccountRefusesChanges reports whether the account session.Config
// selects refuses server changes on its own setting (see
// cfg_acc.AccountConfig.RefusesChanges). For a path with no client to ask
// (the LLM subject), this is the config-side twin of mailclient.Refuses.
func selectedAccountRefusesChanges(config *cfg_g.Config) bool {
	if config == nil {
		return false
	}
	acc, err := cfg_g.Lookup(config.Accounts, string(config.SelectedAccount))
	return err == nil && acc != nil && acc.RefusesChanges()
}

// testCmd builds the diagnostic under the name it is mounted at.
func testCmd(session *Session, name string) clihelp.Command {
	runTest := func(_ *clihelp.Context) error {
		// The one refusal lives in gmail's doctorRefusal, where the
		// diagnostic builds its own service: --read-only/--dry-run and an
		// account that refuses changes are refused there, before any
		// service is built.
		return session.mail().RunBackendTests(session.Config)
	}

	return clihelp.Command{
		Name:            name,
		Group:           "Other",
		Description:     "Run integration tests for credentials.",
		LongDescription: "Run system and integration self-tests to verify API credentials and mail flow. Creates and deletes a temporary label and message in the account.",
		UsageLine:       "feral utils " + name + " run",
		Run:             runTest,
		Subcommands: []clihelp.Command{
			{
				Name:        "run",
				Description: "Execute connection and integration tests.",
				UsageLine:   "feral utils " + name + " run",
				Args:        clihelp.NoArgs,
				Run:         runTest,
				Examples: []clihelp.Example{
					{Line: "feral utils " + name + " run"},
				},
			},
		},
		Examples: []clihelp.Example{
			{Line: "feral utils " + name + " run"},
		},
	}
}

// UnspamCmd returns the clihelp.Command for the unspam command.
func unmarkCmd(session *Session, name, path string) clihelp.Command {
	return clihelp.Command{
		Name:            name,
		Group:           "Spam",
		Description:     "Mark email as ham and return to Inbox.",
		LongDescription: "Mark a message as not being spam: train Bogofilter as ham and move it from Spam back to Inbox on the server.",
		UsageLine:       "feral " + path + " <message_id...>\n  feral unspam folder <folder_name>",
		Parameters: []clihelp.Param{
			{Name: "<message_id...>", Description: "One or more message IDs to unspam (short 8-char or full).", Variadic: true},
		},
		Subcommands: []clihelp.Command{
			{
				Name:            "folder",
				Title:           path + " folder",
				Description:     "Mark all messages in folder as ham.",
				LongDescription: "Mark all messages in the specified folder as ham and move them back to Inbox.",
				UsageLine:       "feral " + path + " folder <folder_name>",
				Parameters: []clihelp.Param{
					{Name: "<folder_name>", Description: "Folder name containing emails to unspam.", Complete: CompleteLabelRefs},
				},
				Args: clihelp.ExactArgs(1),
				Run: func(ctx *clihelp.Context) error {
					if err := refuseLocalWrite(session, path+" folder", false); err != nil {
						return err
					}
					return unspamFolderRef(session, ctx.Args[0])
				},
				Examples: []clihelp.Example{
					{Line: "feral " + path + " folder %spam"},
				},
			},
		},
		Args: clihelp.MinimumNArgs(1),
		Run: func(ctx *clihelp.Context) error {
			args := ctx.Args
			if err := refuseLocalWrite(session, path, false); err != nil {
				return err
			}
			// A label carries its sigil, so one argument that has it names a
			// folder and anything else is a message ID. This used to look the
			// argument up as a bare folder name first, which a sigil-carrying
			// reference never matched, so `unmark %archive` went on to be
			// treated as a message ID.
			if len(args) == 1 && strings.HasPrefix(args[0], cfg_g.LabelSigil) {
				return unspamFolderRef(session, args[0])
			}

			for _, arg := range args {
				if err := session.spam().UnspamByID(session.Config, arg); err != nil {
					return err
				}
			}
			return nil
		},
		Examples: []clihelp.Example{
			{Line: "feral " + path + " abc123de"},
			{Line: "feral " + path + " folder %spam"},
		},
	}
}

// unspamFolderRef unspams every message in the folder a reference names.
func unspamFolderRef(session *Session, ref string) error {
	t, err := session.ResolveFolder(ref)
	if err != nil {
		return err
	}
	return session.spam().UnspamFolder(t.Config, t.Folder)
}

// SpamUnmarkCmd is the counterpart to marking a message as spam, under the same
// noun: mark and unmark are a pair, where "unspam" had no partner.
func SpamUnmarkCmd(session *Session) clihelp.Command {
	return unmarkCmd(session, "unmark", "spam unmark")
}

// DoctorCmd diagnoses the setup: credentials, connectivity, mail flow. "test"
// read like a test suite, which is what it is not.
func DoctorCmd(session *Session) clihelp.Command {
	cmd := testCmd(session, "doctor")
	cmd.Description = "Check credentials, connectivity, mail flow."
	cmd.LongDescription = "Diagnose the setup: verify credentials, connectivity and mail flow. It proves the account is writable by creating a label and a message and then deleting both, so it is refused under --read-only and --dry-run."
	return cmd
}

// ScanSpamCmd is `ss`, the shortcut for scanning the spam folder. A shortcut
// that is a real command is one help and completion can see; this used to be an
// argv rewrite in preprocessArgs, invisible to both.
func ScanSpamCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "ss",
		Group:       "Daily",
		Hidden:      true,
		Description: "Shortcut for `scan spam`.",
		UsageLine:   "feral ss",
		Args:        clihelp.NoArgs,
		Run: func(_ *clihelp.Context) error {
			return scanLabelRef(session, "spam")
		},
		Examples: []clihelp.Example{
			{Line: "feral ss", Description: "Scan the spam folder"},
		},
	}
}
