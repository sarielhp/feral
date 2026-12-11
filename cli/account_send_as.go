package cli

import (
	"fmt"
	"time"

	"github.com/sarielhp/clihelp"
)

func newAccountSendAsCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "send-as",
		Description: "Manage send-as addresses.",
		LongDescription: "An account may be allowed by its server to send as other From addresses. " +
			"`send-as add` proves one works before feral records it: it sends a test message from the " +
			"address to the account itself and checks that the message arrives with that From intact. " +
			"`send-as import` copies the addresses the server lists, without sending mail. " +
			"From then on, `msg send --from` and `msg reply --from` (which refuse any address that is " +
			"neither the primary nor a send-as address) and the TUI's compose picker (F3) can send as " +
			"it, and replies — and TUI forwards — to mail sent to it answer from it.",
		UsageLine: "feral account send-as <subcommand> [args...]",
		Subcommands: []clihelp.Command{
			newAccountSendAsAddCmd(session),
			newAccountSendAsImportCmd(session),
			newAccountSendAsListCmd(session),
			newAccountSendAsRmCmd(session),
			newAccountSendAsTestCmd(session),
		},
	}
}

func newAccountSendAsAddCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "add",
		Title:       "account send-as add <address>",
		Description: "Verify and add a send-as address.",
		LongDescription: "Send a test message from the address to the account's own primary address and " +
			"wait for it to arrive with that From intact; only then is the address recorded, and the " +
			"check copies are moved to the trash. Where the server lists the addresses it allows " +
			"sending as (Fastmail identities, Gmail send-as aliases), the address must be listed " +
			"there first. --recheck runs the check again for an address already recorded and " +
			"refreshes when it was verified. An address imported by `send-as import` can likewise " +
			"be tested by `add` without needing --recheck.",
		UsageLine: "feral account send-as add <address> [--name <name>] [--wait <duration>] [--recheck]",
		Parameters: []clihelp.Param{
			{Name: "<address>", Description: "The bare email address to send as."},
		},
		Options: []clihelp.Option{
			clihelp.String(&flagSendAsName, "--name <name>", "", "Display name the address sends under."),
			clihelp.Duration(&flagSendAsWait, "--wait <duration>", 3*time.Minute, "How long to wait for the check message."),
			clihelp.Bool(&flagSendAsRecheck, "--recheck", false, "Re-run the check for an added address."),
		},
		Notes: []clihelp.Note{
			{Heading: "Modes", Text: "Refused under --read-only and --dry-run: the check sends mail and recording it writes the configuration."},
		},
		Args: clihelp.ExactArgs(1),
		Run: func(ctx *clihelp.Context) error {
			return runAccountSendAsAdd(session, ctx.Args[0])
		},
		Examples: []clihelp.Example{
			{Line: "feral account send-as add alias@example.org"},
			{Line: "feral account send-as add alias@example.org --name Alias"},
			{Line: "feral account send-as add alias@example.org --recheck"},
		},
	}
}

func newAccountSendAsImportCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "import",
		Description: "Add the send-as addresses the server lists.",
		LongDescription: "Copy the addresses the server allows sending as into the selected " +
			"account's send-as list: Fastmail identities (Settings -> Sending identities) and Gmail's " +
			"accepted send-as aliases (Settings -> Accounts -> Send mail as). No mail is sent and " +
			"nothing is removed: import only adds, and an address feral knows that the server no " +
			"longer lists is reported, not deleted. A wildcard such as *@example.org is reported, " +
			"not stored - add one address at a time with `send-as add`. Imported addresses are " +
			"usable at once for --from and the compose picker and are not test-sent; run " +
			"`account send-as add <address>` to verify one end to end. Under --dry-run it lists " +
			"what would be added and saves nothing.",
		UsageLine: "feral account send-as import",
		Args:      clihelp.NoArgs,
		Run: func(_ *clihelp.Context) error {
			return session.sendAs().Import(session.Config)
		},
		Examples: []clihelp.Example{
			{Line: "feral account send-as import"},
		},
	}
}

func newAccountSendAsListCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "list",
		Aliases:     []string{"ls"},
		Description: "List an account's send-as addresses.",
		UsageLine:   "feral account send-as list",
		Args:        clihelp.NoArgs,
		Run: func(_ *clihelp.Context) error {
			return session.sendAs().List(session.Config)
		},
		Examples: []clihelp.Example{
			{Line: "feral account send-as list"},
		},
	}
}

func newAccountSendAsRmCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "rm",
		NoAbbrev:    true,
		Aliases:     []string{"del"},
		Title:       "account send-as rm <address>",
		Description: "Remove a send-as address.",
		LongDescription: "Forget a send-as address of the selected account: feral will refuse " +
			"it for --from and the compose picker again. Nothing changes on the server, where the " +
			"address may still be allowed; add it back with `account send-as add` to re-verify it, " +
			"or with `account send-as import` if the server still lists it.",
		UsageLine: "feral account send-as rm <address>",
		Parameters: []clihelp.Param{
			{Name: "<address>", Description: "The send-as address to remove."},
		},
		Notes: []clihelp.Note{
			{Heading: "Modes", Text: "Allowed under --read-only, like `account display-name`; refused under --dry-run, which writes no configuration."},
		},
		Args: clihelp.ExactArgs(1),
		Run: func(ctx *clihelp.Context) error {
			return runAccountSendAsRm(session, ctx.Args[0])
		},
		Examples: []clihelp.Example{
			{Line: "feral account send-as rm alias@example.org"},
		},
	}
}

func newAccountSendAsTestCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "test",
		Title:       "account send-as test --to <account> [address...]",
		Description: "Test-send each From address to an account.",
		LongDescription: "Send one test message per From address of the selected account — its " +
			"primary address and every send-as address, or only the addresses named — To the " +
			"--to account's send address, each with its own subject `feral send-as test <token>`. " +
			"It then reads the --to account until every message arrives or the wait ends, and " +
			"reports each address as arrived (From intact), arrived rewritten (the server " +
			"changed From to the address shown), not arrived (it may be in the receiving " +
			"account's spam folder), or not sent. A send-as address that arrived intact gets " +
			"its verified date recorded, and afterwards the copies are moved to the trash in " +
			"both accounts unless --keep is given. One shared --wait bounds all the messages: " +
			"it is the total time allowed for every address, not a time per address. Refused " +
			"under --read-only, because it sends mail; under --dry-run it lists what it would " +
			"send and sends nothing.",
		UsageLine: "feral account send-as test --to <account> [address...] [--wait <duration>] [--keep]",
		Parameters: []clihelp.Param{
			{Name: "[address...]", Description: "Only test these From addresses."},
		},
		Options: []clihelp.Option{
			clihelp.String(&flagSendAsTrialTo, "--to <account>", "", "The account the test messages are sent to."),
			clihelp.Duration(&flagSendAsTrialWait, "--wait <duration>", 3*time.Minute, "How long to wait for all the test messages."),
			clihelp.Bool(&flagSendAsTrialKeep, "--keep", false, "Keep the test messages instead of trashing them."),
		},
		Notes: []clihelp.Note{
			{Heading: "Modes", Text: "Refused under --read-only: it sends mail. Under --dry-run it lists what it would send and sends nothing."},
		},
		Args: clihelp.MinimumNArgs(0),
		Run: func(ctx *clihelp.Context) error {
			return runAccountSendAsTest(session, ctx.Args)
		},
		Examples: []clihelp.Example{
			{Line: "feral account send-as test --to testbox"},
			{Line: "feral account send-as test --to testbox alias@example.com"},
		},
	}
}

func runAccountSendAsTest(session *Session, addresses []string) error {
	if session.Config.ReadOnly && !session.Config.DryRun {
		return fmt.Errorf("account send-as test refused under --read-only: it sends test messages")
	}
	return session.sendAs().Test(session.Config, SendAsTestOptions{
		To:        flagSendAsTrialTo,
		Addresses: addresses,
		Wait:      flagSendAsTrialWait,
		Keep:      flagSendAsTrialKeep,
	})
}

func runAccountSendAsAdd(session *Session, address string) error {
	if err := refuseLocalWrite(session, "account send-as add", true); err != nil {
		return err
	}
	return session.sendAs().Add(session.Config, SendAsAddOptions{
		Address: address,
		Name:    flagSendAsName,
		Wait:    flagSendAsWait,
		Recheck: flagSendAsRecheck,
	})
}

func runAccountSendAsRm(session *Session, address string) error {
	if err := refuseLocalWrite(session, "account send-as rm", false); err != nil {
		return err
	}
	return session.sendAs().Remove(session.Config, address)
}
