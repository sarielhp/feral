package contacts

import (
	"fmt"
	"io"
	"net/mail"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// The book's sanity check. An importer that misreads its source -- two mutt
// alias lines run together, a list of addresses with no commas -- leaves a
// contact whose name holds addresses and whose address is someone else's.
// Check finds such contacts; Fix repairs the ones whose intent is plain,
// through the same edits the contacts manager makes, so a repair to an
// imported contact is an overlay that survives every re-import of the
// source that still says the wrong thing.

// Problem is one thing wrong in the book.
type Problem struct {
	ID    string `json:"id,omitempty"`  // the contact; empty for a book-wide problem
	Label string `json:"label"`         // what the contact is shown as
	What  string `json:"problem"`       // what is wrong
	Fix   string `json:"fix,omitempty"` // what Fix does; empty when only the user can decide
	// repair applies Fix to a book; nil when the problem is report-only.
	repair func(*Book) error
}

// Fixable reports whether Fix can repair p.
func (p Problem) Fixable() bool { return p.repair != nil }

// Outcome is what Fix did about one problem.
type Outcome struct {
	Problem
	Fixed bool  `json:"fixed"`
	Err   error `json:"-"`
}

var (
	addrInNameRe  = regexp.MustCompile(`<\s*([^<>\s]+@[^<>\s]+)\s*>`)
	runTogetherRe = regexp.MustCompile(`^alias\s+(\S+)\s+(.+)$`)
)

// Check lists what is wrong with the contacts in book. Hidden contacts are
// not checked: they are out of the book.
func Check(book *Book) []Problem {
	if book == nil {
		return nil
	}
	var out []Problem
	for _, c := range book.Contacts {
		if p, ok := checkName(c); ok {
			out = append(out, p)
		}
		out = append(out, checkAddresses(c)...)
	}
	return append(out, sharedAliases(book)...)
}

// Fix checks book and repairs every fixable problem, each one whole or not
// at all: a repair that fails leaves the book as it was before it.
func Fix(book *Book) []Outcome {
	problems := Check(book)
	outcomes := make([]Outcome, 0, len(problems))
	for _, p := range problems {
		o := Outcome{Problem: p}
		if p.Fixable() {
			o.Err = repairWhole(book, p.repair)
			o.Fixed = o.Err == nil
		}
		outcomes = append(outcomes, o)
	}
	return outcomes
}

// repairWhole runs repair on book and restores book if it fails. The
// contacts are copied by value and every edit replaces a contact's slices
// rather than writing into them, so copies of the two lists are a snapshot.
func repairWhole(book *Book, repair func(*Book) error) error {
	contacts, hidden := slices.Clone(book.Contacts), slices.Clone(book.Hidden)
	if err := repair(book); err != nil {
		book.Contacts, book.Hidden = contacts, hidden
		return err
	}
	return nil
}

// checkName finds a name that holds addresses or stray spaces and quotes.
func checkName(c Contact) (Problem, bool) {
	found := addrInNameRe.FindAllStringSubmatch(c.Name, -1)
	if len(found) == 0 {
		clean := cleanName(c.Name)
		if clean == c.Name || clean == "" {
			return Problem{}, false
		}
		return Problem{ID: c.ID, Label: c.Name, What: "the name has stray spaces or quotes",
			Fix: fmt.Sprintf("name it %q", clean), repair: editName(c, clean, c.Emails)}, true
	}
	inName := make([]string, 0, len(found))
	for _, m := range found {
		inName = append(inName, strings.ToLower(m[1]))
	}
	inName = unionFold(inName)
	before, _, _ := strings.Cut(c.Name, "<")
	head := cleanName(before)
	tail := strings.TrimSpace(c.Name[strings.LastIndex(c.Name, ">")+1:])
	p := Problem{ID: c.ID, Label: c.Name}
	if m := runTogetherRe.FindStringSubmatch(tail); m != nil && !c.IsGroup() {
		return runTogether(p, c, head, inName, m[1], cleanName(m[2])), true
	}
	switch {
	case tail != "" || c.IsGroup():
		p.What = "the name holds addresses and other text"
	case head == "" && len(unionFold(slices.Concat(inName, c.Emails))) > 1:
		return addressList(p, c, inName), true
	default:
		name := nameOr(head, c)
		emails := unionFold(slices.Concat(c.Emails, inName))
		p.What = "the name holds an address"
		p.Fix = fmt.Sprintf("name it %q", name)
		if added := missingFrom(emails, c.Emails); len(added) > 0 {
			p.Fix += ", adding " + strings.Join(added, ", ")
		}
		p.repair = editName(c, name, emails)
	}
	return p, true
}

// runTogether is the problem of two mutt aliases read as one: the contact
// is the first (head and the addresses in the name), and its addresses are
// the second's, which is named key and called name.
func runTogether(p Problem, c Contact, head string, inName []string, key, name string) Problem {
	p.What = fmt.Sprintf("two aliases run together: this one and %q", key)
	own := nameOr(head, c)
	theirs := missingFrom(c.Emails, inName)
	p.Fix = fmt.Sprintf("name it %q with %s", own, strings.Join(inName, ", "))
	for _, addr := range theirs {
		p.Fix += fmt.Sprintf("; alias %s for %s", key, formatPerson(name, addr))
	}
	edit := editName(c, own, inName)
	p.repair = func(book *Book) error {
		if err := edit(book); err != nil {
			return err
		}
		for _, addr := range theirs {
			if _, _, err := SetAlias(book, addr, name, "", key); err != nil {
				return err
			}
		}
		return nil
	}
	return p
}

// addressList is the problem of a list of addresses with no commas, read as
// one person: it was meant as a group, addressed by the contact's alias.
func addressList(p Problem, c Contact, inName []string) Problem {
	members := unionFold(slices.Concat(inName, c.Emails))
	p.What = fmt.Sprintf("a list of %d addresses read as one person", len(members))
	key := c.DisplayAlias()
	if key == "" {
		return p
	}
	p.Fix = fmt.Sprintf("make it the group %q of all %d", key, len(members))
	p.repair = func(book *Book) error {
		if _, err := Remove(book, c.ID); err != nil {
			return err
		}
		g, err := AddGroup(book, key, members)
		if err != nil {
			return err
		}
		g.Aliases = cleanList(slices.Concat(g.Aliases, c.Aliases))
		g.Notes = c.Notes
		return nil
	}
	return p
}

// editName is the repair that gives the contact c the name and addresses,
// keeping everything else the user gave it.
func editName(c Contact, name string, emails []string) func(*Book) error {
	return func(book *Book) error {
		cur := FindByID(book, c.ID)
		if cur == nil {
			return fmt.Errorf("no contact %q", c.ID)
		}
		_, err := Edit(book, c.ID, Change{Name: name, Emails: emails, Groups: cur.Groups,
			Aliases: cur.Aliases, Notes: cur.Notes})
		return err
	}
}

// checkAddresses finds a person with no address and an address that does
// not parse. Neither is repaired: only the user knows the right one.
func checkAddresses(c Contact) []Problem {
	if len(c.Emails) == 0 {
		return []Problem{{ID: c.ID, Label: c.Label(), What: "it has no address"}}
	}
	var out []Problem
	for _, e := range c.Emails {
		if a, err := mail.ParseAddress(e); err != nil || !strings.EqualFold(a.Address, e) {
			out = append(out, Problem{ID: c.ID, Label: c.Label(), What: fmt.Sprintf("%q is not an address", e)})
		}
	}
	return out
}

// sharedAliases finds an alias that names more than one contact: mail to it
// goes to whichever comes first in the book.
func sharedAliases(book *Book) []Problem {
	holders := map[string][]string{}
	for _, c := range book.Contacts {
		for _, a := range cleanList(c.AllAliases()) {
			key := strings.ToLower(a)
			holders[key] = append(holders[key], c.Label())
		}
	}
	keys := make([]string, 0, len(holders))
	for k, who := range holders {
		if len(who) > 1 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := make([]Problem, 0, len(keys))
	for _, k := range keys {
		out = append(out, Problem{Label: k,
			What: fmt.Sprintf("the alias names %d contacts: %s", len(holders[k]), strings.Join(holders[k], "; "))})
	}
	return out
}

// cleanName is name with its spaces collapsed and one pair of surrounding
// quotes removed.
func cleanName(name string) string {
	s := strings.TrimSpace(name)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		s = s[1 : len(s)-1]
	}
	return strings.Join(strings.Fields(s), " ")
}

// nameOr is name, or when it is empty, the contact's alias, else its address:
// an empty name would not override what the source says.
func nameOr(name string, c Contact) string {
	if name != "" {
		return name
	}
	if a := c.DisplayAlias(); a != "" {
		return a
	}
	return c.PrimaryEmail()
}

// formatPerson is "Name <addr>", or addr alone.
func formatPerson(name, addr string) string {
	if name == "" {
		return addr
	}
	return fmt.Sprintf("%s <%s>", name, addr)
}

// CheckMode says what FormatCheck is reporting on.
type CheckMode int

const (
	// CheckReport is a check that changed nothing.
	CheckReport CheckMode = iota
	// CheckPreview is a fix worked out but not saved.
	CheckPreview
	// CheckApplied is a fix that was saved.
	CheckApplied
)

// FormatCheck writes each problem, what was or would be done about it, and a
// closing count.
func FormatCheck(w io.Writer, outcomes []Outcome, mode CheckMode) {
	if len(outcomes) == 0 {
		fmt.Fprintln(w, "No problems found.")
		return
	}
	fixable, fixed := 0, 0
	for _, o := range outcomes {
		if o.ID != "" {
			fmt.Fprintf(w, "%q  (%s)\n", o.Label, o.ID)
		} else {
			fmt.Fprintf(w, "alias %s\n", o.Label)
		}
		fmt.Fprintf(w, "  problem: %s\n", o.What)
		fmt.Fprintf(w, "  %s\n", checkVerdict(o, mode))
		fmt.Fprintln(w)
		if o.Fixable() {
			fixable++
		}
		if o.Fixed {
			fixed++
		}
	}
	byHand := len(outcomes) - fixable
	switch mode {
	case CheckApplied:
		fmt.Fprintf(w, "%d problems: fixed %d, %d to fix by hand (feral contacts tui).\n", len(outcomes), fixed, len(outcomes)-fixed)
	case CheckPreview:
		fmt.Fprintf(w, "%d problems: %d would be fixed, %d to fix by hand; nothing saved.\n", len(outcomes), fixed, len(outcomes)-fixed)
	default:
		fmt.Fprintf(w, "%d problems: %d fixable with --fix, %d to fix by hand (feral contacts tui).\n", len(outcomes), fixable, byHand)
	}
}

// checkVerdict is the line saying what happens to the problem o.
func checkVerdict(o Outcome, mode CheckMode) string {
	switch {
	case !o.Fixable():
		return "fix:     by hand"
	case o.Err != nil:
		return fmt.Sprintf("not fixed (%v): %s", o.Err, o.Fix)
	case mode == CheckApplied:
		return "fixed:   " + o.Fix
	case mode == CheckPreview:
		return "would:   " + o.Fix
	}
	return "fix:     " + o.Fix
}
