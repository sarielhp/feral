package contactsui

import (
	"strings"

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
