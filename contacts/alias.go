package contacts

import (
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
)

// AddAlias records nickname for addr in the book: the contact that already
// holds the address gains the nickname as one of its Aliases, or when no
// contact has it, a manual contact is created, keeping name as the display
// name when the address had one offered with it. Returns the affected contact
// and whether a new one was created; a nil contact means nothing was recorded.
// Nothing is written to disk; the caller saves the book.
func AddAlias(book *Book, addr, name, nickname string) (*Contact, bool) {
	address := normalizeAliasAddr(addr)
	nickname = strings.TrimSpace(nickname)
	if book == nil || address == "" || nickname == "" {
		return nil, false
	}

	for i := range book.Contacts {
		c := &book.Contacts[i]
		if !holdsPerson(c, address) {
			continue
		}
		if name != "" && strings.TrimSpace(c.Name) == "" {
			c.Name = strings.TrimSpace(name)
		}
		if !hasNickname(c, nickname) {
			c.Aliases = append(c.Aliases, nickname)
		}
		return c, false
	}

	book.Contacts = append(book.Contacts, Contact{
		ID:      "manual:" + address,
		Name:    strings.TrimSpace(name),
		Emails:  []string{address},
		Aliases: []string{nickname},
		Source:  "manual",
	})
	return &book.Contacts[len(book.Contacts)-1], true
}

// AliasTakenError is SetAlias refusing a nickname another contact already
// answers to, as an alias the user gave or a nickname its source carries.
type AliasTakenError struct {
	Alias  string
	Holder Contact
}

func (e *AliasTakenError) Error() string {
	who := e.Holder.Name
	if who == "" {
		who = e.Holder.PrimaryEmail()
	}
	return fmt.Sprintf("%q already names %s", e.Alias, who)
}

// SetAlias gives the contact holding addr the nickname newNick, replacing
// oldNick when it is one of the contact's own aliases: a rename, or, with
// newNick empty, a removal. With oldNick empty it adds, as AddAlias does. A
// nickname another contact answers to is refused with *AliasTakenError, so
// one alias never stands for two people. Returns the affected contact and
// whether it was created. Nothing is written to disk; the caller saves.
func SetAlias(book *Book, addr, name, oldNick, newNick string) (*Contact, bool, error) {
	address := normalizeAliasAddr(addr)
	oldNick, newNick = strings.TrimSpace(oldNick), strings.TrimSpace(newNick)
	if book == nil || address == "" {
		return nil, false, fmt.Errorf("%q is not an address", addr)
	}
	if newNick != "" {
		if holder := AliasHolder(book, newNick, address); holder != nil {
			return nil, false, &AliasTakenError{Alias: newNick, Holder: *holder}
		}
	}
	if oldNick == "" {
		if newNick == "" {
			return nil, false, errors.New("the alias is empty")
		}
		c, created := AddAlias(book, address, name, newNick)
		return c, created, nil
	}
	c := FindByAddress(book, address)
	i := -1
	if c != nil {
		i = slices.IndexFunc(c.Aliases, func(a string) bool { return strings.EqualFold(a, oldNick) })
	}
	if i < 0 {
		return nil, false, fmt.Errorf("%q is not an alias of %s", oldNick, address)
	}
	// In place, so the alias the lists show first stays first. A new name the
	// contact already answers to otherwise just drops the old one.
	others := *c
	others.Aliases = slices.Delete(slices.Clone(c.Aliases), i, i+1)
	if newNick == "" || hasNickname(&others, newNick) {
		c.Aliases = others.Aliases
		return c, false, nil
	}
	c.Aliases[i] = newNick
	return c, false, nil
}

// OldAliasName is the name DisplaceAlias would rename nickname to: the
// nickname with "_old" added, or "_old2", "_old3" and so on for the first
// such name no contact in book answers to.
func OldAliasName(book *Book, nickname string) string {
	nick := strings.TrimSpace(nickname)
	candidate := nick + "_old"
	for i := 2; AliasHolder(book, candidate, "") != nil; i++ {
		candidate = fmt.Sprintf("%s_old%d", nick, i)
	}
	return candidate
}

// DisplaceAlias renames nickname, as one of its holder's own Aliases, in
// place to OldAliasName(book, nickname) -- "<nickname>_old", or "_old2" and
// so on when that name is taken -- and returns the new name and the holder.
// A nickname the holder answers to only as a nickname its source carries
// cannot be renamed here, because the next import of that source would
// bring it back; nor can one nobody answers to. Nothing is written to
// disk; the caller saves the book.
func DisplaceAlias(book *Book, nickname string) (renamedTo string, holder *Contact, err error) {
	nick := strings.TrimSpace(nickname)
	holder = AliasHolder(book, nick, "")
	if holder == nil {
		return "", nil, fmt.Errorf("no contact answers to %q", nick)
	}
	i := slices.IndexFunc(holder.Aliases, func(a string) bool { return strings.EqualFold(a, nick) })
	if i < 0 {
		source := holder.Source
		if source == "" {
			source = "its source"
		}
		return "", nil, fmt.Errorf("%q comes from %s and cannot be renamed here", nick, source)
	}
	renamedTo = OldAliasName(book, nick)
	holder.Aliases[i] = renamedTo
	return renamedTo, holder, nil
}

// SetAliasDisplacing is SetAlias with a way through a collision: when
// newNick already names another contact, that holder's alias is renamed
// away first (see DisplaceAlias), then the alias is set. It returns the
// contact SetAlias affected, whether it was created, and the name the
// other holder's alias was renamed to -- "" when nothing was displaced.
// Both changes are made on the same book, so a caller saving through
// Update writes them together or not at all; a failure after the rename
// also restores the book as it was in memory. Nothing is written to disk.
func SetAliasDisplacing(book *Book, addr, name, oldNick, newNick string) (*Contact, bool, string, error) {
	trimmed := strings.TrimSpace(newNick)
	if book == nil || trimmed == "" || AliasHolder(book, trimmed, addr) == nil {
		c, created, err := SetAlias(book, addr, name, oldNick, newNick)
		return c, created, "", err
	}
	before := cloneContacts(book.Contacts)
	renamedTo, _, err := DisplaceAlias(book, trimmed)
	if err != nil {
		return nil, false, "", err
	}
	c, created, err := SetAlias(book, addr, name, oldNick, newNick)
	if err != nil {
		book.Contacts = before
		return nil, false, "", err
	}
	return c, created, renamedTo, nil
}

// AliasHolder is the contact, other than the one holding exceptAddr, that
// answers to nickname, or nil when none does.
func AliasHolder(book *Book, nickname, exceptAddr string) *Contact {
	if book == nil {
		return nil
	}
	for i := range book.Contacts {
		c := &book.Contacts[i]
		if exceptAddr != "" && holdsPerson(c, normalizeAliasAddr(exceptAddr)) {
			continue
		}
		if hasNickname(c, nickname) {
			return c
		}
	}
	return nil
}

// FindByAddress is the first contact, not a group, holding addr, or nil.
func FindByAddress(book *Book, addr string) *Contact {
	address := normalizeAliasAddr(addr)
	if book == nil || address == "" {
		return nil
	}
	for i := range book.Contacts {
		if holdsPerson(&book.Contacts[i], address) {
			return &book.Contacts[i]
		}
	}
	return nil
}

// normalizeAliasAddr canonicalizes an address for matching: parsed and
// lowercased, or empty when it is not an address at all.
func normalizeAliasAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	parsed, err := mail.ParseAddress(addr)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Address)
}

// holdsAddress reports whether contact carries email, case-insensitively.
func holdsAddress(c *Contact, email string) bool {
	for _, e := range c.Emails {
		if strings.EqualFold(e, email) {
			return true
		}
	}
	return false
}

// hasNickname reports whether contact already answers to nickname, as an
// alias or a source nickname.
func hasNickname(c *Contact, nickname string) bool {
	for _, n := range c.AllAliases() {
		if strings.EqualFold(n, nickname) {
			return true
		}
	}
	return false
}

// holdsPerson reports whether c is the person behind email: it carries the
// address and is not a group, which carries its members' addresses.
func holdsPerson(c *Contact, email string) bool {
	return !c.IsGroup() && holdsAddress(c, email)
}
