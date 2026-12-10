package contacts

import "fmt"

// Pull adds to book what the user made in another machine's book and book
// lacks (`config pull`): the contacts made by hand, and the aliases given to
// any contact. Imported contacts are not taken -- each machine imports its
// own -- and neither are group aliases, which come from a mutt file. An
// alias that already means another person here is refused, as SetAlias
// refuses it, and reported in kept. Nothing is removed. Nothing is written;
// the caller saves, through Update.
func Pull(book, remote *Book) (added, kept []string) {
	if book == nil || remote == nil {
		return nil, nil
	}
	for _, rc := range remote.Contacts {
		if rc.IsGroup() {
			continue
		}
		if rc.Source == "manual" && !knowsPerson(book, rc) {
			c := rc
			c.Aliases = nil
			c.ID = uniqueID(book, c.ID)
			book.Contacts = append(book.Contacts, c)
			added = append(added, "contact "+formatPerson(c.Name, c.PrimaryEmail()))
		}
		a, k := pullAliases(book, rc)
		added = append(added, a...)
		kept = append(kept, k...)
	}
	return added, kept
}

// knowsPerson reports whether a contact in book holds one of rc's
// addresses, or rc has none to tell it by.
func knowsPerson(book *Book, rc Contact) bool {
	if len(rc.Emails) == 0 {
		return true
	}
	for _, e := range rc.Emails {
		if FindByAddress(book, e) != nil {
			return true
		}
	}
	return false
}

// pullAliases gives the person behind rc's first address in book each alias
// rc has that they lack.
func pullAliases(book *Book, rc Contact) (added, kept []string) {
	addr := rc.PrimaryEmail()
	if addr == "" {
		return nil, nil
	}
	for _, alias := range rc.Aliases {
		if c := FindByAddress(book, addr); c != nil && hasNickname(c, alias) {
			continue
		}
		if _, _, err := SetAlias(book, addr, rc.Name, "", alias); err != nil {
			kept = append(kept, fmt.Sprintf("alias %s for %s: %v", alias, addr, err))
			continue
		}
		added = append(added, fmt.Sprintf("alias %s = %s", alias, formatPerson(rc.Name, addr)))
	}
	return added, kept
}
