package cfg_g

import (
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
)

// SyncAliasesFile holds the contact aliases in sync_dir and the base: a JSON
// object keyed by the alias folded to lower case -- the book matches aliases
// regardless of case -- each entry {alias, address, name} and merged whole,
// as a link is: one side's address with the other's spelling is an alias
// nobody gave. Its live side is the contacts book, which this package cannot
// read (contacts imports cfg_g), so the caller supplies it as a SyncBook.
const SyncAliasesFile = "aliases.json"

// SyncBook is the live side of the aliases: what the contacts book exports,
// and how a merged result is put back into it.
type SyncBook interface {
	// View is the book's entries. base is the base's, nil when there is
	// none: an entry that still means what the base says is given back
	// exactly, so a contact's other address or name is not an edit.
	View(base map[string]any) (map[string]any, error)
	// Apply changes the book from the entries from to the entries to, and
	// returns each entry it refused, with why. Under dryRun it changes a
	// copy and writes nothing.
	Apply(from, to map[string]any, dryRun bool) (refused map[string]string, err error)
}

// readAliases adds the aliases to the three trees: sync_dir's and the
// base's from their files, this machine's from the book. An empty view is
// no file, so a machine with no aliases exports none.
func (r *syncRun) readAliases(book SyncBook) error {
	for _, side := range []struct {
		dir  string
		tree syncFiles
	}{{r.syncDir, r.remote}, {r.baseDir, r.base}} {
		v, err := readSyncDoc(filepath.Join(side.dir, SyncAliasesFile))
		if err != nil {
			return err
		}
		if v != absent {
			side.tree[SyncAliasesFile] = v
		}
	}
	base, _ := r.mergeBase[SyncAliasesFile].(map[string]any)
	view, err := book.View(base)
	if err != nil {
		return err
	}
	if len(view) > 0 {
		r.local[SyncAliasesFile] = view
	}
	// Once either side has aliases, a side with none has an empty list, not
	// no file: a machine that removed its last alias would otherwise meet
	// the other's list as one value, a conflict over the whole file.
	_, here := r.local[SyncAliasesFile]
	_, there := r.remote[SyncAliasesFile]
	if here || there {
		for _, t := range []syncFiles{r.local, r.remote} {
			if _, ok := t[SyncAliasesFile]; !ok {
				t[SyncAliasesFile] = map[string]any{}
			}
		}
	}
	return nil
}

// applyAliases puts the merged aliases into the book, before anything else
// is written, and holds each entry the book refused -- an alias another
// contact answers to here, an address that is not one -- at this machine's
// value with the base held back, as a link naming an absent account is
// held, so the next sync meets it again. It returns why each was held.
func (r *syncRun) applyAliases(out *syncOutcome, book SyncBook) ([]string, error) {
	if book == nil {
		return nil, nil
	}
	from, _ := r.local[SyncAliasesFile].(map[string]any)
	to, _ := out.local[SyncAliasesFile].(map[string]any)
	if reflect.DeepEqual(from, to) || len(from)+len(to) == 0 {
		return nil, nil
	}
	refused, err := book.Apply(from, to, configWritesForbidden.Load())
	if err != nil || len(refused) == 0 {
		return nil, err
	}
	oldBase, _ := r.mergeBase[SyncAliasesFile].(map[string]any)
	held, heldBase := maps.Clone(to), map[string]any{}
	if b, ok := out.base[SyncAliasesFile].(map[string]any); ok {
		heldBase = maps.Clone(b)
	}
	if held == nil {
		held = map[string]any{}
	}
	var reasons []string
	for _, key := range slices.Sorted(maps.Keys(refused)) {
		restore(held, key, lookup(from, key))
		restore(heldBase, key, lookup(oldBase, key))
		reasons = append(reasons, fmt.Sprintf("alias %s: %s; kept this machine's", key, refused[key]))
	}
	out.local, out.base = maps.Clone(out.local), maps.Clone(out.base)
	setOrDrop(out.local, held)
	setOrDrop(out.base, heldBase)
	return reasons, nil
}

// setOrDrop sets the aliases of t, or leaves it without the file when there
// are none.
func setOrDrop(t syncFiles, entries map[string]any) {
	if len(entries) == 0 {
		delete(t, SyncAliasesFile)
		return
	}
	t[SyncAliasesFile] = entries
}
