package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/email"

	tea "github.com/charmbracelet/bubbletea"
)

// The naming stage's second field and the save that writes both fields:
// the Name field's opening, focus and read-only rule, and the one Update
// that renames the person and their alias together -- splitting the aliases
// browser (tui_aliases.go) along that seam, as the collision warning split
// it into tui_aliases_collision.go.

// ensureNameField fills the Name field from the picked contact when a stage
// was opened without beginAliasNaming -- a test or a future caller that set
// picked and nickname itself -- so the field still shows the person's name
// rather than nothing. The book's contact for the address, when there is
// one, is the name it holds.
func (b *aliasBrowser) ensureNameField() {
	if b.nameInit {
		return
	}
	b.displayName = b.openingName()
	b.origName = b.displayName
	b.pickedInBook = contacts.FindByAddress(b.book, b.picked.PrimaryEmail()) != nil
	b.nameInit = true
}

// openingName is the name the Name field starts from for the picked contact.
func (b *aliasBrowser) openingName() string {
	if b.picked.IsGroup() {
		if b.book != nil {
			if g := contacts.FindByID(b.book, b.picked.ID); g != nil {
				return g.Name
			}
		}
		return b.picked.Name
	}
	if held := contacts.FindByAddress(b.book, b.picked.PrimaryEmail()); held != nil {
		return held.Name
	}
	return b.picked.Name
}

// nameReadOnly reports whether the Name field cannot be edited: a group's
// name comes from its source.
func (b *aliasBrowser) nameReadOnly() bool {
	return b.picked.IsGroup()
}

// focusedName reports whether the Name field holds the cursor.
func (b *aliasBrowser) focusedName() bool {
	return b.nameFocus && !b.nameReadOnly()
}

// focusedField is the field the naming stage's keys edit: the Name field
// when it is focused, otherwise the Alias field, where typing lands for a
// group however focus was left.
func (b *aliasBrowser) focusedField() *string {
	if b.focusedName() {
		return &b.displayName
	}
	return &b.nickname
}

// beginGroupNaming opens the naming stage for a group: its name read-only,
// its alias the field that can be edited.
func (b *aliasBrowser) beginGroupNaming(c contacts.Contact) {
	cur := c
	if b.book != nil {
		if g := contacts.FindByID(b.book, c.ID); g != nil {
			cur = *g
			b.picked = cur
			b.pickedInBook = true
		}
	}
	b.displayName, b.origName, b.nameInit = cur.Name, cur.Name, true
	if len(cur.Aliases) > 0 {
		b.renaming = cur.Aliases[0]
		b.nickname = b.renaming
		return
	}
	// A group whose alias is only its source's nickname edits that one:
	// saving adds the user's over it, or refuses to remove the source's.
	b.renaming = cur.DisplayAlias()
	b.nickname = b.renaming
}

// aliasNamingResult is what applying the naming stage's two fields did.
type aliasNamingResult struct {
	isNew       bool
	renamedTo   string
	otherName   string
	nameChanged bool
}

func (m *tuiModel) commitAliasNicknameMode(displace bool) (tea.Model, tea.Cmd) {
	b := m.aliasView
	b.ensureNameField()
	nick := strings.TrimSpace(b.nickname)
	typedName := strings.TrimSpace(b.displayName)
	if typedName == "" && b.pickedInBook && !b.nameReadOnly() && strings.TrimSpace(b.origName) != "" {
		b.status = "The name cannot be empty"
		return m, nil
	}
	nameChanged := typedName != strings.TrimSpace(b.origName) && !b.nameReadOnly()
	if nick == "" && b.renaming == "" && !nameChanged {
		b.status = "Type a name for the alias first"
		return m, nil
	}
	if nick == b.renaming && !nameChanged {
		b.status = fmt.Sprintf("Alias %q unchanged", nick)
		return m.leaveAliasNaming()
	}
	addr := strings.ToLower(parsedAddress(b.picked.PrimaryEmail()))
	var result aliasNamingResult
	apply := func(book *contacts.Book) error {
		var err error
		result, err = b.applyNaming(book, addr, nick, typedName, displace)
		return err
	}
	// The change is applied to the book as it is on disk now, under its lock:
	// an import or sync since the browser opened must not be overwritten by
	// the copy it loaded. A dry run checks it on a copy and saves nothing.
	path := contacts.DefaultPath(m.cfg)
	var book *contacts.Book
	var err error
	if m.isDryRun() {
		if book, err = contacts.LoadBook(path); err == nil {
			err = apply(book)
		}
	} else {
		book, err = contacts.Update(path, apply)
	}
	if err != nil {
		// A refusal keeps the stage open, so the name or alias can be changed.
		b.status = fmt.Sprintf("Alias not saved: %v", err)
		return m, nil
	}
	done := aliasNamingSummary(b, addr, nick, typedName, result)
	if m.isDryRun() {
		b.status = "Dry run, not saved: " + done
		return m, nil
	}
	b.book = book
	b.status = done
	if result.isNew {
		b.status += " (new contact)"
	}
	return m.leaveAliasNaming()
}

// applyNaming saves both fields on book: a changed name through
// contacts.Rename, then the alias as it was always saved. It runs inside
// the caller's Update -- or, under a dry run, on a copy -- so when either
// half refuses, nothing is written anywhere. A contact the book does not
// hold yet is created by the alias half, named by the typed name.
func (b *aliasBrowser) applyNaming(book *contacts.Book, addr, nick, typedName string, displace bool) (aliasNamingResult, error) {
	if b.nameReadOnly() {
		return b.applyGroupNaming(book, addr, nick, displace)
	}
	existing := contacts.FindByAddress(book, addr)
	if existing == nil {
		if nick == "" && b.renaming == "" {
			return aliasNamingResult{}, errors.New("type a name for the alias first")
		}
		var result aliasNamingResult
		err := b.setAliasForNaming(book, addr, typedName, nick, displace, &result)
		return result, err
	}
	return b.applyNamingExisting(book, existing, addr, nick, typedName, displace)
}

// applyNamingExisting renames the book's contact for addr when the typed
// name cleared it, then saves the alias unless it was left unchanged --
// an unchanged alias with a changed name is a save of the name alone.
// Clearing the name of a contact that had one is refused; a contact with
// no name may stay nameless, as it was.
func (b *aliasBrowser) applyNamingExisting(book *contacts.Book, existing *contacts.Contact, addr, nick, typedName string, displace bool) (aliasNamingResult, error) {
	var result aliasNamingResult
	if typedName == "" && strings.TrimSpace(existing.Name) != "" {
		return result, errors.New("the name cannot be empty")
	}
	if typedName != strings.TrimSpace(existing.Name) {
		if _, err := contacts.Rename(book, addr, typedName); err != nil {
			return result, err
		}
		result.nameChanged = true
	}
	if nick == b.renaming {
		return result, nil
	}
	err := b.setAliasForNaming(book, addr, typedName, nick, displace, &result)
	return result, err
}

// setAliasForNaming is the alias half of a save, exactly as it was saved
// before the stage had a name field: SetAlias, or SetAliasDisplacing when
// Ctrl+O is displacing a collision away. name is the typed name, which
// only matters to the contact this creates or fills in.
func (b *aliasBrowser) setAliasForNaming(book *contacts.Book, addr, name, nick string, displace bool, result *aliasNamingResult) error {
	if !displace {
		_, created, err := contacts.SetAlias(book, addr, name, b.renaming, nick)
		result.isNew = created
		return err
	}
	if holder := contacts.AliasHolder(book, nick, addr); holder != nil {
		result.otherName = aliasHolderDisplay(*holder)
	}
	_, created, renamedTo, err := contacts.SetAliasDisplacing(book, addr, name, b.renaming, nick)
	result.isNew, result.renamedTo = created, renamedTo
	return err
}

// applyGroupNaming saves a group's alias half: its name is read-only, so
// only its own aliases change, through Edit with everything else kept --
// a source nickname it answers to cannot be removed, only overridden by
// the user's alias for it.
func (b *aliasBrowser) applyGroupNaming(book *contacts.Book, addr, nick string, displace bool) (aliasNamingResult, error) {
	var result aliasNamingResult
	g := contacts.FindByID(book, b.picked.ID)
	if g == nil || !g.IsGroup() {
		g = groupByMemberAddress(book, addr)
	}
	if g == nil {
		return result, fmt.Errorf("no contact for %s", addr)
	}
	if displace && nick != "" {
		if holder := contacts.AliasHolder(book, nick, ""); holder != nil && holder.ID != g.ID {
			result.otherName = aliasHolderDisplay(*holder)
			renamedTo, _, err := contacts.DisplaceAlias(book, nick)
			if err != nil {
				return result, err
			}
			result.renamedTo = renamedTo
		}
	}
	aliases := slices.Clone(g.Aliases)
	i := slices.IndexFunc(aliases, func(a string) bool { return strings.EqualFold(a, b.renaming) })
	switch {
	case nick == "" && i < 0 && b.renaming != "":
		source := g.Source
		if source == "" {
			source = "its source"
		}
		return result, fmt.Errorf("%q comes from %s and cannot be renamed here", b.renaming, source)
	case nick == "":
		aliases = slices.Delete(aliases, i, i+1)
	case i >= 0:
		aliases[i] = nick
	case !slices.ContainsFunc(aliases, func(a string) bool { return strings.EqualFold(a, nick) }):
		aliases = append(aliases, nick)
	}
	_, err := contacts.Edit(book, g.ID, contacts.Change{Name: g.Name, Emails: g.Emails,
		Groups: g.Groups, Aliases: aliases, Notes: g.Notes})
	return result, err
}

// groupByMemberAddress is the group carrying addr among its members, or nil.
func groupByMemberAddress(book *contacts.Book, addr string) *contacts.Contact {
	for i := range book.Contacts {
		c := &book.Contacts[i]
		if c.IsGroup() && slices.ContainsFunc(c.Emails, func(e string) bool { return strings.EqualFold(e, addr) }) {
			return c
		}
	}
	return nil
}

// aliasNamingSummary says what a save did: the name, the alias, or both,
// with a displaced holder's rename where Ctrl+O made one.
func aliasNamingSummary(b *aliasBrowser, addr, nick, typedName string, result aliasNamingResult) string {
	aliasChanged := nick != b.renaming
	var done string
	switch {
	case aliasChanged:
		done = aliasChangeSummary(b.renaming, nick, addr)
	case result.nameChanged:
		done = fmt.Sprintf("Name of %s changed to %q", addr, email.SanitizeLine(typedName))
	default:
		done = fmt.Sprintf("Alias %q unchanged", nick)
	}
	if result.renamedTo != "" {
		done += fmt.Sprintf("; %s's alias renamed to %q", result.otherName, result.renamedTo)
	}
	if result.nameChanged && aliasChanged {
		done += fmt.Sprintf("; Name of %s changed to %q", addr, email.SanitizeLine(typedName))
	}
	return done
}

// aliasNickHints is the naming stage's hint line: Tab moves between its two
// fields, which a group's read-only name has no part in.
func aliasNickHints(b aliasBrowser) string {
	tab := "   Tab: name/alias"
	if b.picked.IsGroup() {
		tab = ""
	}
	switch {
	case b.renaming != "" && b.quick:
		return "Enter: save (empty removes it)" + tab + "   Esc: cancel"
	case b.renaming != "":
		return "Enter: save (empty removes it)" + tab + "   Esc: back"
	case b.quick:
		return "Enter: save" + tab + "   Esc: cancel"
	default:
		return "Enter: save" + tab + "   Esc: back"
	}
}
