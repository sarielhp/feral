package cli

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/email"

	"github.com/sarielhp/clihelp"
)

// contactsAliasSubcmd is `contacts alias set|rm`: the CLI way to give a
// person a nickname, rename one by naming it, or remove one -- the same
// book the TUI's alias browser (F6) edits. An alias is a fact the user
// authored in a local file, so --read-only allows it and --dry-run refuses
// it, as refuseLocalWrite does for other local records; contacts.Update
// itself also refuses under --dry-run.
func contactsAliasSubcmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "alias",
		Title:       "contacts alias <set|rm|export|import|sync|log>",
		Description: "Set, remove, export, import or sync aliases.",
		LongDescription: "Give a contact a nickname, rename one by naming it, or remove one, in the contacts book " +
			"(contacts.json) the TUI's alias browser edits. `contacts alias set <who> <alias>` takes an address, " +
			"or an existing alias, which it then renames. A nickname another contact already answers to is " +
			"refused unless --rename-old renames theirs to <alias>_old. `contacts alias export` and `import` move " +
			"the stamps as one block, `sync` does that between the machines in config.json over ssh, and `log` " +
			"lists the stamps newest first. Under --read-only setting, removing and importing are allowed, as in " +
			"the TUI, because they record nothing about the server; under --dry-run they are refused and nothing " +
			"is written.",
		UsageLine: "feral contacts alias <set|rm|export|import|sync|log> ...",
		Subcommands: []clihelp.Command{
			contactsAliasSetSubcmd(session),
			contactsAliasRmSubcmd(session),
			contactsAliasExportSubcmd(session),
			contactsAliasImportSubcmd(session),
			contactsAliasSyncSubcmd(session),
			contactsAliasLogSubcmd(session),
		},
		Examples: []clihelp.Example{
			{Line: "feral contacts alias set dror@example.com dror", Description: "Give Dror the alias dror"},
			{Line: "feral contacts alias set dror d.cohen --rename-old", Description: "Rename another holder's dror to dror_old"},
			{Line: "feral contacts alias rm dror", Description: "Remove the alias dror"},
			{Line: "feral contacts alias sync", Description: "Sync aliases with your other machines"},
		},
	}
}

var (
	flagContactAliasName      string
	flagContactAliasRenameOld bool
)

func contactsAliasSetSubcmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "set",
		Title:       "contacts alias set <who> <alias>",
		Description: "Give a contact an alias.",
		LongDescription: "Give the contact at <who> the alias <alias>. <who> is an address, or an existing alias -- " +
			"then that alias is renamed to <alias>. An address nobody is a contact for yet gains a manual " +
			"contact, named by --name when given; for an existing contact --name renames it instead, in the " +
			"same write as the alias. When <alias> already names another contact the set is refused " +
			"and says so, unless --rename-old is given: then that holder's alias is renamed to <alias>_old " +
			"(<alias>_old2, and so on, when that is taken too) and <alias> is saved here, both in one write. " +
			"A nickname that comes from a contact's source -- a Google or mutt nickname, not one the user gave " +
			"-- cannot be renamed away that way and is refused either way. Under --read-only this is allowed; " +
			"under --dry-run it is refused and nothing is written.",
		UsageLine: "feral contacts alias set [flags] <who> <alias>",
		Parameters: []clihelp.Param{
			{Name: "<who>", Description: "An address, or an existing alias to rename."},
			{Name: "<alias>", Description: "The nickname to give (or rename to)."},
		},
		Options: []clihelp.Option{
			clihelp.Bool(&flagContactAliasRenameOld, "--rename-old", false, "Rename the other holder to <alias>_old."),
			clihelp.String(&flagContactAliasName, "--name <name>", "", "Set the contact's name."),
		},
		Examples: []clihelp.Example{
			{Line: "feral contacts alias set dror@example.com dror", Description: "Give dror@example.com the alias dror"},
			{Line: "feral contacts alias set bob bobby", Description: "Rename the alias bob to bobby"},
			{Line: "feral contacts alias set bob@example.com dror --rename-old", Description: "Take dror, renaming its holder to dror_old"},
			{Line: "feral contacts alias set new@example.com newbie --name \"New Person\"", Description: "Create a contact for a new address"},
		},
		Args: clihelp.ExactArgs(2),
		Run: func(ctx *clihelp.Context) error {
			return runContactsAliasSet(session, ctx.Args[0], ctx.Args[1])
		},
	}
}

func contactsAliasRmSubcmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "rm",
		Aliases:     []string{"del"},
		Title:       "contacts alias rm <alias>",
		Description: "Remove a contact alias.",
		LongDescription: "Remove <alias> from the contact that answers to it. Only an alias the user gave can be " +
			"removed; a nickname a contact's source carries stays until the source changes. Under --read-only " +
			"this is allowed; under --dry-run it is refused and nothing is written.",
		UsageLine: "feral contacts alias rm <alias>",
		Parameters: []clihelp.Param{
			{Name: "<alias>", Description: "The nickname to remove."},
		},
		Examples: []clihelp.Example{
			{Line: "feral contacts alias rm dror", Description: "Remove the alias dror"},
		},
		Args: clihelp.ExactArgs(1),
		Run: func(ctx *clihelp.Context) error {
			return runContactsAliasRm(session, ctx.Args[0])
		},
	}
}

func contactsRenameSubcmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "rename",
		Title:       "contacts rename <who> <name>",
		Description: "Rename a contact by address or alias.",
		LongDescription: "Give the contact <who> names -- an address, or an alias answering to it -- the display " +
			"name <name>. The rename is yours, so it is kept beside what an imported contact's source says and " +
			"survives the next sync or import; a group's name comes from its source and is refused, as an empty " +
			"name is. Under --read-only this is allowed, as `contacts alias set` is, because it records nothing " +
			"about the server; under --dry-run it reports what would change and writes nothing.",
		UsageLine: "feral contacts rename <who> <name>",
		Parameters: []clihelp.Param{
			{Name: "<who>", Description: "An address, or an existing alias."},
			{Name: "<name>", Description: "The contact's new display name."},
		},
		Examples: []clihelp.Example{
			{Line: "feral contacts rename dror@example.com \"Dror Cohen\"", Description: "Rename the contact at that address"},
			{Line: "feral contacts rename dror \"Dror Cohen\"", Description: "Rename the contact answering to dror"},
		},
		Args: clihelp.ExactArgs(2),
		Run: func(ctx *clihelp.Context) error {
			return runContactsRename(session, ctx.Args[0], ctx.Args[1])
		},
	}
}

// runContactsRename is `contacts rename`. A dry run checks the rename on a
// copy and reports it, writing nothing; otherwise the rename goes through
// contacts.Update like the alias commands, saved under the book's lock.
func runContactsRename(session *Session, who, name string) error {
	who, name = strings.TrimSpace(who), strings.TrimSpace(name)
	if who == "" {
		return errors.New("name who to rename: an address or an existing alias")
	}
	if name == "" {
		return errors.New("the name is empty")
	}
	path := contacts.DefaultPath(session.Config)
	var done string
	if session.Config != nil && session.Config.DryRun {
		book, err := contacts.LoadBook(path)
		if err != nil {
			return err
		}
		if done, err = renameContact(book, who, name); err != nil {
			return err
		}
		fmt.Fprintf(session.errOut(), "%s Dry run, not saved: %s\n", app.PrefixSuccess, done)
		return nil
	}
	_, err := contacts.Update(path, func(book *contacts.Book) error {
		var err error
		done, err = renameContact(book, who, name)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(session.errOut(), "%s %s\n", app.PrefixSuccess, done)
	return nil
}

// renameContact renames the contact who names on book and says what it did.
func renameContact(book *contacts.Book, who, name string) (string, error) {
	addr, _, _, err := resolveAliasWho(book, who)
	if err != nil {
		return "", err
	}
	oldName := ""
	if existing := contacts.FindByAddress(book, addr); existing != nil {
		oldName = existing.Name
	}
	if _, err := contacts.Rename(book, addr, name); err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == strings.TrimSpace(oldName) {
		return fmt.Sprintf("Name of %s unchanged: %q", addr, email.SanitizeLine(oldName)), nil
	}
	return fmt.Sprintf("Name of %s changed to %q", addr, email.SanitizeLine(trimmed)), nil
}

// runContactsAliasSet is `contacts alias set`.
func runContactsAliasSet(session *Session, who, alias string) error {
	if err := refuseLocalWrite(session, "contacts alias set", false); err != nil {
		return err
	}
	who, alias = strings.TrimSpace(who), strings.TrimSpace(alias)
	if who == "" {
		return errors.New("name who the alias is for: an address or an existing alias")
	}
	if alias == "" {
		return errors.New("the alias is empty; `contacts alias rm` removes one")
	}
	path := contacts.DefaultPath(session.Config)
	var done string
	_, err := contacts.Update(path, func(book *contacts.Book) error {
		var err error
		done, err = setContactAlias(book, who, alias)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(session.errOut(), "%s %s\n", app.PrefixSuccess, done)
	return nil
}

// setContactAlias sets alias for who on book and says what it did. --name
// on an existing contact renames it first, on this same book, so the alias
// and the name are saved together or not at all; on an address nobody holds
// yet it names the contact SetAlias creates, as it always has.
func setContactAlias(book *contacts.Book, who, alias string) (string, error) {
	addr, oldNick, displayName, err := resolveAliasWho(book, who)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(flagContactAliasName)
	if name == "" {
		name = displayName
	}
	renamedName := ""
	if flagName := strings.TrimSpace(flagContactAliasName); flagName != "" {
		if existing := contacts.FindByAddress(book, addr); existing != nil && flagName != strings.TrimSpace(existing.Name) {
			if _, renameErr := contacts.Rename(book, addr, flagName); renameErr != nil {
				return "", renameErr
			}
			renamedName = flagName
		}
	}
	var done string
	if flagContactAliasRenameOld {
		done, err = setAliasDisplacing(book, addr, name, oldNick, alias)
	} else {
		var created bool
		_, created, err = contacts.SetAlias(book, addr, name, oldNick, alias)
		if err == nil {
			done = aliasSetSummary(oldNick, alias, addr, created, "", "")
		}
	}
	if err != nil {
		var taken *contacts.AliasTakenError
		if errors.As(err, &taken) {
			return "", aliasCollisionError(book, alias, taken.Holder)
		}
		return "", err
	}
	if renamedName != "" {
		done += fmt.Sprintf("; Name of %s changed to %q", addr, email.SanitizeLine(renamedName))
	}
	return done, nil
}

func setAliasDisplacing(book *contacts.Book, addr, name, oldNick, alias string) (string, error) {
	otherName := ""
	if holder := contacts.AliasHolder(book, alias, addr); holder != nil {
		otherName = aliasHolderName(*holder)
	}
	_, created, renamedTo, err := contacts.SetAliasDisplacing(book, addr, name, oldNick, alias)
	if err != nil {
		return "", err
	}
	return aliasSetSummary(oldNick, alias, addr, created, renamedTo, otherName), nil
}

// aliasCollisionError is the refusal a colliding set without --rename-old
// fails with: who holds the alias, and the name --rename-old would move
// theirs to.
func aliasCollisionError(book *contacts.Book, alias string, holder contacts.Contact) error {
	return fmt.Errorf("%q already names %s; use --rename-old to rename theirs to %q",
		alias, aliasHolderLabel(holder), contacts.OldAliasName(book, alias))
}

// aliasHolderName is a holder as a possessive names them: their display
// name, else their address.
func aliasHolderName(c contacts.Contact) string {
	if name := email.SanitizeLine(strings.TrimSpace(c.Name)); name != "" {
		return name
	}
	return email.SanitizeLine(c.PrimaryEmail())
}

// aliasHolderLabel is a holder as the collision error names them: their
// name and address, either alone when that is all there is.
func aliasHolderLabel(c contacts.Contact) string {
	name := email.SanitizeLine(strings.TrimSpace(c.Name))
	addr := email.SanitizeLine(c.PrimaryEmail())
	switch {
	case name != "" && addr != "":
		return fmt.Sprintf("%s <%s>", name, addr)
	case name != "":
		return name
	default:
		return addr
	}
}

// aliasSetSummary says what a set did: added, renamed, and, when the
// other holder was displaced, that too.
func aliasSetSummary(oldNick, alias, addr string, created bool, renamedTo, otherName string) string {
	var done string
	if oldNick == "" {
		done = fmt.Sprintf("Alias %q saved for %s", alias, addr)
	} else {
		done = fmt.Sprintf("Alias %q renamed to %q for %s", oldNick, alias, addr)
	}
	if renamedTo != "" {
		done += fmt.Sprintf("; %s's alias renamed to %q", otherName, renamedTo)
	}
	if created {
		done += " (new contact)"
	}
	return done
}

// resolveAliasWho reads <who>: an address as written (the contact holding
// it when there is one), or an existing alias or nickname naming its
// holder -- whose own alias it is, when it is one of theirs, so the set
// renames that alias; a source nickname is not theirs to rename, so the
// set adds alongside it.
func resolveAliasWho(book *contacts.Book, who string) (addr, oldNick, displayName string, err error) {
	if parsed, perr := mail.ParseAddress(who); perr == nil && parsed.Address != "" {
		addr = strings.ToLower(parsed.Address)
		if c := contacts.FindByAddress(book, addr); c != nil {
			displayName = c.Name
		}
		return addr, "", displayName, nil
	}
	holder := contacts.AliasHolder(book, who, "")
	if holder == nil {
		return "", "", "", fmt.Errorf("%q is not an address or a known alias", who)
	}
	if holder.IsGroup() {
		return "", "", "", fmt.Errorf("%q is a group alias; name a person or an address", who)
	}
	addr = strings.ToLower(holder.PrimaryEmail())
	for _, a := range holder.Aliases {
		if strings.EqualFold(a, who) {
			oldNick = a
			break
		}
	}
	return addr, oldNick, holder.Name, nil
}

// runContactsAliasRm is `contacts alias rm`.
func runContactsAliasRm(session *Session, alias string) error {
	if err := refuseLocalWrite(session, "contacts alias rm", false); err != nil {
		return err
	}
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return errors.New("name the alias to remove")
	}
	path := contacts.DefaultPath(session.Config)
	var done string
	_, err := contacts.Update(path, func(book *contacts.Book) error {
		var err error
		done, err = removeContactAlias(book, alias)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(session.errOut(), "%s %s\n", app.PrefixSuccess, done)
	return nil
}

// removeContactAlias drops alias from its holder on book and says so.
func removeContactAlias(book *contacts.Book, alias string) (string, error) {
	holder := contacts.AliasHolder(book, alias, "")
	if holder == nil {
		return "", fmt.Errorf("no contact answers to %q", alias)
	}
	if holder.IsGroup() {
		return "", fmt.Errorf("%q is a group alias; name a person's alias", alias)
	}
	addr := holder.PrimaryEmail()
	stored := alias
	for _, a := range holder.Aliases {
		if strings.EqualFold(a, alias) {
			stored = a
			break
		}
	}
	// SetAlias refuses, naming the address, an alias that is only a
	// source nickname: passing the alias as written gives that refusal.
	_, _, err := contacts.SetAlias(book, addr, holder.Name, alias, "")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Alias %q removed from %s", stored, addr), nil
}

// printLookupAliasHint is the line `contacts lookup` adds on stderr when
// the text looked up is exactly an alias naming a contact: how to edit it.
// A damaged book says nothing -- the listing already reported it -- and
// --json never reaches here.
func printLookupAliasHint(session *Session, text string) {
	queried := strings.TrimSpace(text)
	if queried == "" || session.Config == nil {
		return
	}
	book, err := contacts.LoadBook(contacts.DefaultPath(session.Config))
	if err != nil || book == nil {
		return
	}
	holder := contacts.AliasHolder(book, queried, "")
	if holder == nil || holder.IsGroup() {
		return
	}
	fmt.Fprintf(session.errOut(), "edit: feral contacts alias set %s <new>\n", queried)
}
