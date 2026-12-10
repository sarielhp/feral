package cli

import (
	"fmt"
	"strings"

	"github.com/sarielhp/clihelp"
	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_acc"
)

func newAccountScreenerCmd(session *Session) clihelp.Command {
	return newAccountUserFieldCmd(session, accountUserFieldSpec{
		name:        "screener",
		title:       "account screener <account> <on|off>",
		description: "Screen mail from new senders.",
		longDesc: "Turn the new-sender screener on or off for an account. When it is on, mail from a sender " +
			"feral does not know -- not a contact, not on a list, no rule for it -- waits in the account's " +
			"Screener folder for review instead of landing in the inbox. This setting records the choice; " +
			"screening itself is not active yet. Mail with a List-Id is never screened.",
		valueName:   "<on|off>",
		valueDesc:   "on or off.",
		accountDesc: "The account to turn screening on or off for.",
		example:     "feral account screener relay on",
		set:         runAccountScreener,
	})
}

func runAccountScreener(session *Session, accountName, value string) error {
	var on bool
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "on":
		on = true
	case "off":
		on = false
	default:
		return fmt.Errorf("%w: screener is on or off, not %q", app.ErrUsage, value)
	}
	name, err := updateAccountConfig(session, accountName, func(acc *cfg_acc.AccountConfig) {
		acc.Screener = on
	})
	if err != nil {
		return err
	}
	if on {
		fmt.Fprintf(session.errOut(), "%s Account %q: screener on.\n", app.PrefixSuccess, name)
		return nil
	}
	fmt.Fprintf(session.errOut(), "%s Account %q: screener off.\n", app.PrefixSuccess, name)
	return nil
}
