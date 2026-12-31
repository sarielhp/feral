package contacts

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/sarielhp/feral/cfg_g"
)

// AliasSync is the book at Path as `config sync` carries it
// (cfg_g.SyncBook): the aliases the user gave, keyed by the alias folded to
// lower case, each {alias, address, name}. Only Aliases travel -- not a
// source's Nicknames, which each machine imports for itself, and not group
// aliases, which come from a mutt file.
type AliasSync struct {
	Path string
}

var _ cfg_g.SyncBook = AliasSync{}

// View is the book's aliases. An alias whose base entry names an address
// its contact still holds is given back as the base has it, so neither a
// contact's other address nor its name reads as an edit -- the name is a hint
// for creating a contact, nothing more.
func (s AliasSync) View(base map[string]any) (map[string]any, error) {
	book, err := LoadBook(s.Path)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	for i := range book.Contacts {
		c := &book.Contacts[i]
		if c.IsGroup() || c.PrimaryEmail() == "" {
			continue
		}
		for _, alias := range c.Aliases {
			key := strings.ToLower(alias)
			if _, seen := out[key]; seen {
				continue
			}
			if b, ok := base[key].(map[string]any); ok && b["alias"] == alias {
				if addr, _ := b["address"].(string); holdsPerson(c, normalizeAliasAddr(addr)) {
					out[key] = b
					continue
				}
			}
			out[key] = aliasEntry(alias, c.PrimaryEmail(), c.Name)
		}
	}
	return out, nil
}

func aliasEntry(alias, address, name string) map[string]any {
	e := map[string]any{"alias": alias, "address": address}
	if name != "" {
		e["name"] = name
	}
	return e
}

// Apply changes the book's aliases from the entries from to the entries to,
// through SetAlias, under the book's lock (Update). An entry the book
// refuses -- an alias a contact here answers to, an address that is not
// one -- leaves the book as it was for that alias and is returned with why.
// Under dryRun it works on a copy and writes nothing, not even the lock.
func (s AliasSync) Apply(from, to map[string]any, dryRun bool) (map[string]string, error) {
	var refused map[string]string
	change := func(book *Book) error {
		refused = applyAliases(book, from, to)
		return nil
	}
	if dryRun {
		book, err := LoadBook(s.Path)
		if err != nil {
			return nil, err
		}
		return refused, change(book)
	}
	_, err := Update(s.Path, change)
	return refused, err
}

// applyAliases is Apply on a book in memory.
func applyAliases(book *Book, from, to map[string]any) map[string]string {
	refused := map[string]string{}
	union := maps.Clone(from)
	if union == nil {
		union = map[string]any{}
	}
	maps.Copy(union, to)
	for _, key := range slices.Sorted(maps.Keys(union)) {
		if reflect.DeepEqual(from[key], to[key]) {
			continue
		}
		before := cloneContacts(book.Contacts)
		if err := moveAlias(book, from[key], to[key]); err != nil {
			book.Contacts = before
			refused[key] = err.Error()
		}
	}
	return refused
}

// moveAlias takes the alias of entry old off whoever holds it and gives
// entry next's to the contact holding its address, or to a new one.
func moveAlias(book *Book, old, next any) error {
	if o, ok := old.(map[string]any); ok {
		alias, _ := o["alias"].(string)
		dropAlias(book, alias)
	}
	if next == nil {
		return nil
	}
	n, ok := next.(map[string]any)
	if !ok {
		return errors.New("not an alias entry")
	}
	alias, _ := n["alias"].(string)
	addr, _ := n["address"].(string)
	name, _ := n["name"].(string)
	if _, _, err := SetAlias(book, addr, name, "", alias); err != nil {
		var taken *AliasTakenError
		if errors.As(err, &taken) {
			return fmt.Errorf("%w here", err)
		}
		return err
	}
	return nil
}

// dropAlias removes alias from every person's own aliases. A group's name is
// local and is never removed from outside.
func dropAlias(book *Book, alias string) {
	for i := range book.Contacts {
		c := &book.Contacts[i]
		if c.IsGroup() {
			continue
		}
		c.Aliases = slices.DeleteFunc(c.Aliases, func(a string) bool { return sameAliasKey(a, alias) })
	}
}

func cloneContacts(list []Contact) []Contact {
	out := slices.Clone(list)
	for i := range out {
		out[i].Aliases = slices.Clone(out[i].Aliases)
		out[i].Emails = slices.Clone(out[i].Emails)
	}
	return out
}
