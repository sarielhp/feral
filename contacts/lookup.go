package contacts

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

// DefaultLookupLimit is how many contacts `contacts lookup` shows unless told
// otherwise.
const DefaultLookupLimit = 10

// Lookup ranks the contacts matching query (every word of it, as Search
// matches) and returns at most limit of them, best first, with the number
// that matched. A limit of zero or less returns them all. The addresses
// harvested from mail (history, which may be nil) are looked up too, except
// one a person in the book already has: someone seen in mail but never added
// is still someone the user wants to find by name.
//
// The order is the point of the cap: the book is in import order, so the
// first ten matches could leave out the contact whose alias is exactly the
// name typed. An exact alias comes first, then an alias the query begins,
// then a name with a word the query begins or an address it begins, then
// any other match; within each, the book before harvested addresses, those
// by how often they were seen, then by name.
func Lookup(book *Book, history *HistoryBook, query string, limit int) (shown []Contact, total int) {
	clean := strings.ToLower(strings.TrimSpace(query))
	hits := lookupHits(book, history, query)
	slices.SortStableFunc(hits, func(a, b lookupHit) int {
		ra, rb := lookupRank(a.Contact, clean), lookupRank(b.Contact, clean)
		switch {
		case ra != rb:
			return ra - rb
		case a.harvested != b.harvested:
			return boolOrder(a.harvested)
		case a.seen != b.seen:
			return b.seen - a.seen
		}
		return strings.Compare(strings.ToLower(lookupTitle(a.Contact)), strings.ToLower(lookupTitle(b.Contact)))
	})
	total = len(hits)
	if limit > 0 && total > limit {
		hits = hits[:limit]
	}
	shown = make([]Contact, len(hits))
	for i, h := range hits {
		shown[i] = h.Contact
	}
	return shown, total
}

// lookupHit is one match of a lookup, with where it came from.
type lookupHit struct {
	Contact
	harvested bool
	seen      int
}

// lookupHits is every book contact matching query, then every harvested
// address matching it that no person in the book has.
func lookupHits(book *Book, history *HistoryBook, query string) []lookupHit {
	var hits []lookupHit
	for _, c := range Search(book, query) {
		hits = append(hits, lookupHit{Contact: c})
	}
	known := personAddresses(book)
	terms := strings.Fields(strings.ToLower(query))
	for _, h := range historyEntries(history) {
		if known[strings.ToLower(h.PrimaryEmail())] || !matchesAll(h.Contact, terms) {
			continue
		}
		hits = append(hits, lookupHit{Contact: h.Contact, harvested: true, seen: h.Frequency})
	}
	return hits
}

// personAddresses is every address of a person in book, lowercased. A
// group's members are left out: being in a group does not put someone in
// the book.
func personAddresses(book *Book) map[string]bool {
	known := map[string]bool{}
	if book == nil {
		return known
	}
	for _, c := range book.Contacts {
		if c.IsGroup() {
			continue
		}
		for _, e := range c.Emails {
			known[strings.ToLower(e)] = true
		}
	}
	return known
}

// historyEntries is the entries of history, or none for a nil history.
func historyEntries(history *HistoryBook) []ScoredContact {
	if history == nil {
		return nil
	}
	return history.Entries
}

// matchesAll reports whether c matches every term, as Search decides.
func matchesAll(c Contact, terms []string) bool {
	for _, term := range terms {
		if !matchContact(c, term) {
			return false
		}
	}
	return true
}

// boolOrder puts false before true.
func boolOrder(after bool) int {
	if after {
		return 1
	}
	return -1
}

// lookupRank is how well c answers query: 0 is an exact alias, 3 a match
// somewhere else.
func lookupRank(c Contact, query string) int {
	rank := 3
	for _, a := range c.AllAliases() {
		alias := strings.ToLower(a)
		if alias == query {
			return 0
		}
		if strings.HasPrefix(alias, query) {
			rank = 1
		}
	}
	if rank == 3 && (nameWordsBegin(c.Name, query) || emailBegins(c.Emails, query)) {
		rank = 2
	}
	return rank
}

// nameWordsBegin reports whether each word of query begins some word of name.
func nameWordsBegin(name, query string) bool {
	words := strings.Fields(strings.ToLower(name))
	terms := strings.Fields(query)
	if len(terms) == 0 {
		return false
	}
	for _, term := range terms {
		if !slices.ContainsFunc(words, func(w string) bool { return strings.HasPrefix(w, term) }) {
			return false
		}
	}
	return true
}

// emailBegins reports whether one of emails begins with query.
func emailBegins(emails []string, query string) bool {
	return slices.ContainsFunc(emails, func(e string) bool {
		return strings.HasPrefix(strings.ToLower(e), query)
	})
}

// lookupTitle is the line a contact is shown under: its name, else its
// first address.
func lookupTitle(c Contact) string {
	if c.Name != "" {
		return c.Name
	}
	return c.PrimaryEmail()
}

// FormatCards writes each contact in full -- every address, alias and group,
// its source and notes -- as a block of lines, one block per contact.
func FormatCards(w io.Writer, list []Contact) {
	for i, c := range list {
		if i > 0 {
			fmt.Fprintln(w)
		}
		title := lookupTitle(c)
		if c.IsGroup() && !strings.HasPrefix(c.Name, "Group:") {
			title += "  [group]"
		}
		fmt.Fprintln(w, title)
		for _, e := range c.Emails {
			fmt.Fprintf(w, "  %s\n", e)
		}
		cardField(w, "aliases", strings.Join(c.AllAliases(), ", "))
		cardField(w, "groups", strings.Join(c.Groups, ", "))
		cardField(w, "source", c.Source)
		cardField(w, "notes", strings.Join(strings.Fields(c.Notes), " "))
	}
}

// cardField writes one labelled line of a card, or nothing for an empty value.
func cardField(w io.Writer, label, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(w, "  %-8s %s\n", label+":", value)
}
