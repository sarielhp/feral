package contacts

import (
	"maps"
	"slices"
)

// StampChange is one difference between two alias stamp tables, as the sync
// and import report it. Kind is "add", "delete", "repoint" or "respell".
type StampChange struct {
	Key  string
	Kind string
	Old  AliasStamp
	New  AliasStamp
}

// ExportStamps works out the book's stamp table in memory, without a lock and
// without writing anything: a missing table is seeded at time zero and a book
// changed outside Update is reconciled, exactly as Update would. It returns
// the table's Entries.
func ExportStamps(path string) (map[string]AliasStamp, error) {
	book, err := LoadBook(path)
	if err != nil {
		return nil, err
	}
	if ensureStamps(book) {
		reconcileStamps(book)
	}
	return maps.Clone(book.AliasStamps.Entries), nil
}

// PreviewStamps returns what UpdateWithStamps(path, incoming) would change in
// the book, worked out on an in-memory copy and writing nothing. A key whose
// winner differs only in Name, Host or Time is not a change.
func PreviewStamps(path string, incoming map[string]AliasStamp) ([]StampChange, error) {
	book, err := LoadBook(path)
	if err != nil {
		return nil, err
	}
	if ensureStamps(book) {
		reconcileStamps(book)
	}
	current := book.AliasStamps.Entries
	return TableChanges(current, MergeStamps(current, incoming)), nil
}

// TableChanges classifies the effective differences between two stamp tables,
// sorted by key: an absent or deleted live winner is an add, a live entry
// deleted is a delete, a changed address is a repoint and a changed spelling
// only is a respell. Differences in Name, Host or Time only are not changes.
func TableChanges(from, to map[string]AliasStamp) []StampChange {
	keys := make(map[string]bool, len(from)+len(to))
	for key := range from {
		keys[key] = true
	}
	for key := range to {
		keys[key] = true
	}
	out := make([]StampChange, 0)
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		old, hasOld := from[key]
		cur, hasCur := to[key]
		if change, ok := classifyStampChange(key, old, hasOld, cur, hasCur); ok {
			out = append(out, change)
		}
	}
	return out
}

func classifyStampChange(key string, old AliasStamp, hasOld bool, cur AliasStamp, hasCur bool) (StampChange, bool) {
	oldLive := hasOld && !old.Deleted
	curLive := hasCur && !cur.Deleted
	switch {
	case !oldLive && curLive:
		return StampChange{Key: key, Kind: "add", Old: old, New: cur}, true
	case oldLive && !curLive:
		return StampChange{Key: key, Kind: "delete", Old: old, New: cur}, true
	case !oldLive && !curLive:
		return StampChange{}, false
	case !sameAliasAddress(old.Address, cur.Address):
		return StampChange{Key: key, Kind: "repoint", Old: old, New: cur}, true
	case old.Alias != cur.Alias:
		return StampChange{Key: key, Kind: "respell", Old: old, New: cur}, true
	default:
		return StampChange{}, false
	}
}
