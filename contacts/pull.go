package contacts

// Pull adds to book what the user made in another machine's book and book
// lacks (`config pull`): the contacts made by hand. Imported contacts are
// not taken -- each machine imports its own -- and neither are group aliases,
// which come from a mutt file. Aliases do not travel: contact aliases have
// their own stamps. Nothing is removed. Nothing is written; the caller
// saves, through Update.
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
