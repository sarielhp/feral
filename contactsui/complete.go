package contactsui

import (
	"fmt"
	"strings"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/email"
)

// Completer is what a recipient field completes from: the contact book, the
// addresses seen in mail, and the senders never to suggest.
type Completer struct {
	Book      *contacts.Book
	History   *contacts.HistoryBook
	Blacklist []string
}

// completionLimit is how many suggestions Tab cycles through.
const completionLimit = 10

// Candidates is what Tab offers for query in a recipient field, best first,
// each as it lands in the field.
func (c Completer) Candidates(query string) []string {
	suggestions := contacts.Suggest(c.Book, c.History, c.Blacklist, query, completionLimit)
	out := make([]string, 0, len(suggestions))
	for _, sc := range suggestions {
		if r := Recipient(sc); r != "" {
			out = append(out, r)
		}
	}
	return out
}

// Expand is item as the first Tab on it leaves it, for a recipient given
// where there is no Tab to press -- `feral write bogi`. A name, an alias or
// part of an address becomes the best suggestion. A whole address is kept as
// typed and only gains its contact's name when a contact has exactly that
// address: Tab matches by substring, so its best suggestion for bob@x.com
// can be bob@x.company.example, which in a field the user sees is one more Tab
// away from right, and on a command line nobody sees would be a stranger. A
// recipient already written as "Name <address>", or with no suggestion, is
// kept as typed.
func (c Completer) Expand(item string) string {
	item = strings.TrimSpace(item)
	if item == "" || strings.Contains(item, "<") {
		return item
	}
	if email.IsValidEmail(item) {
		return c.named(item)
	}
	if candidates := c.Candidates(item); len(candidates) > 0 {
		return candidates[0]
	}
	return item
}

// named is addr with the name of the contact whose address it is exactly,
// or addr as typed when there is none.
func (c Completer) named(addr string) string {
	for _, sc := range contacts.Suggest(c.Book, c.History, c.Blacklist, addr, completionLimit) {
		if !sc.IsGroup() && strings.EqualFold(sc.PrimaryEmail(), addr) {
			return Recipient(sc)
		}
	}
	return addr
}

// ExpandExact resolves one recipient typed on a command line strictly: an
// explicit "Name <addr>" or a whole address is kept (an address gains its
// contact's name only on an exact match, as Expand does), and anything else
// must be exactly one contact's alias, full name, or one whole word of that
// name. Ambiguity and every other spelling are errors, never a best guess;
// the fuzzy search stays in the compose screen's Tab and F5. An unknown
// item may name the one alias containing it as a suggestion, but it is
// still an error: nothing is auto-selected.
func (c Completer) ExpandExact(item string) (string, error) {
	item = strings.TrimSpace(item)
	if item == "" || strings.Contains(item, "<") {
		return item, nil
	}
	if email.IsValidEmail(item) {
		return c.named(item), nil
	}
	stages := []func(string) []contacts.Contact{c.aliasMatches, c.fullNameMatches, c.nameWordMatches}
	for _, matchesOf := range stages {
		if out, found, err := exactOutcome(item, matchesOf(item)); found {
			return out, err
		}
	}
	return "", unknownRecipientError(c.Book, item)
}

// unknownRecipientError is ExpandExact's refusal of an item no stage
// matched: what it is not, then either the one alias containing item or the
// contacts search that would find it. The suggestion is only ever named --
// coming this far, nothing is auto-selected.
func unknownRecipientError(book *contacts.Book, item string) error {
	first := fmt.Sprintf("%q is not an alias, a contact's name or an email address.", item)
	if alias, ct, ok := aliasSuggestion(book, item); ok {
		return fmt.Errorf("%s\n%s", first, suggestionLine(alias, ct))
	}
	lookup := cfg_g.JoinCommandLine([]string{item})
	return fmt.Errorf("%s\nSearch the contacts with: feral contacts lookup %s", first, lookup)
}

// aliasSuggestion is the one contact, groups included, with an alias
// holding item as a case-insensitive substring -- aliases only, never a
// name, an address or the history, and never a contact with no recipient
// to suggest. Several contacts, or none, give ok false.
func aliasSuggestion(book *contacts.Book, item string) (string, contacts.Contact, bool) {
	needle := strings.ToLower(item)
	matches := exactBookContacts(book, func(ct contacts.Contact) bool {
		_, holds := firstContainingAlias(ct, needle)
		return holds
	})
	if len(matches) != 1 {
		return "", contacts.Contact{}, false
	}
	alias, _ := firstContainingAlias(matches[0], needle)
	return alias, matches[0], true
}

// firstContainingAlias is the first of ct's aliases, in AllAliases order,
// holding needle (already lower-cased) as a substring.
func firstContainingAlias(ct contacts.Contact, needle string) (string, bool) {
	for _, alias := range ct.AllAliases() {
		if strings.Contains(strings.ToLower(alias), needle) {
			return alias, true
		}
	}
	return "", false
}

// suggestionLine names the alias the user most likely meant, with the
// recipient it resolves to -- for a group, how many addresses it stands
// for rather than the list itself.
func suggestionLine(alias string, ct contacts.Contact) string {
	if ct.IsGroup() {
		return fmt.Sprintf("Did you mean the group alias %q (%d addresses)?", alias, len(ct.Emails))
	}
	return fmt.Sprintf("Did you mean the alias %q (%s)?", alias, exactRecipient(ct))
}

// ExpandAllExact expands every recipient in items, each of which may hold
// several separated by commas, failing on the first that ExpandExact refuses.
func (c Completer) ExpandAllExact(items []string) ([]string, error) {
	var out []string
	for _, item := range items {
		for _, part := range email.SplitAddressList(item) {
			expanded, err := c.ExpandExact(part)
			if err != nil {
				return nil, err
			}
			if expanded != "" {
				out = append(out, expanded)
			}
		}
	}
	return out, nil
}

// exactOutcome settles one stage of ExpandExact: no match passes to the next
// stage, one match is its recipient, and several name them all.
func exactOutcome(item string, matches []contacts.Contact) (string, bool, error) {
	switch len(matches) {
	case 0:
		return "", false, nil
	case 1:
		return exactRecipient(matches[0]), true, nil
	default:
		return "", true, ambiguousExactError(item, matches)
	}
}

func ambiguousExactError(item string, matches []contacts.Contact) error {
	names := make([]string, 0, len(matches))
	for _, m := range matches {
		names = append(names, exactRecipient(m))
	}
	return fmt.Errorf("%q matches %d contacts: %s; use an alias or the address", item, len(matches), strings.Join(names, ", "))
}

// aliasMatches is every contact, groups included, answering to item as an
// alias, ignoring case.
func (c Completer) aliasMatches(item string) []contacts.Contact {
	return exactBookContacts(c.Book, func(ct contacts.Contact) bool {
		for _, alias := range ct.AllAliases() {
			if strings.EqualFold(alias, item) {
				return true
			}
		}
		return false
	})
}

// fullNameMatches is every person whose whole name item is, with runs of
// whitespace collapsed, ignoring case.
func (c Completer) fullNameMatches(item string) []contacts.Contact {
	needle := collapseWhitespace(item)
	return exactBookContacts(c.Book, func(ct contacts.Contact) bool {
		return !ct.IsGroup() && strings.EqualFold(collapseWhitespace(ct.Name), needle)
	})
}

// nameWordMatches is every person with a whole word of their name equal to
// item, ignoring case: never a substring or prefix of a word, and never an
// address part.
func (c Completer) nameWordMatches(item string) []contacts.Contact {
	needle := collapseWhitespace(item)
	return exactBookContacts(c.Book, func(ct contacts.Contact) bool {
		if ct.IsGroup() {
			return false
		}
		for _, word := range strings.Fields(ct.Name) {
			if strings.EqualFold(strings.TrimSuffix(word, ","), needle) {
				return true
			}
		}
		return false
	})
}

// exactBookContacts is the book contacts keep holds, in book order, with the
// addressless dropped: a group with no emails and a person with no address
// cannot be a recipient, so they count as no match.
func exactBookContacts(book *contacts.Book, keep func(contacts.Contact) bool) []contacts.Contact {
	if book == nil {
		return nil
	}
	var out []contacts.Contact
	for _, ct := range book.Contacts {
		if keep(ct) && exactRecipient(ct) != "" {
			out = append(out, ct)
		}
	}
	return out
}

func exactRecipient(ct contacts.Contact) string {
	return Recipient(contacts.ScoredContact{Contact: ct})
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// ExpandAll expands every recipient in items, each of which may hold several
// separated by commas.
func (c Completer) ExpandAll(items []string) []string {
	var out []string
	for _, item := range items {
		for _, part := range email.SplitAddressList(item) {
			if expanded := c.Expand(part); expanded != "" {
				out = append(out, expanded)
			}
		}
	}
	return out
}
