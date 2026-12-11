package cfg_g

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

// A save that finds a shared file changed since it was loaded -- another
// feral process saved in between -- merges instead of overwriting: base is
// what this run loaded, ours what it holds now, theirs what is on disk. A
// value this run did not change is taken from disk, so the other process's
// edit stands; a value this run changed is written. What the plan's later
// field policy (plans/config_sync.md §5) will refine, this does in its
// simplest form:
//
//   - an object merges key by key, at every depth, a key absent on one side
//     being a deletion when the base has it and an addition otherwise;
//   - a set (setKeys, setFiles) merges element by element: an element either
//     side added stays, one either side removed goes;
//   - accounts merge by name, so two runs that each add an account keep both;
//   - anything else -- a scalar, an ordered list such as the rules -- is one
//     value: when both sides changed it, differently, this run's change wins
//     and the conflict is logged. Before this merge the whole file was this
//     run's, so nothing is lost that was not lost before.

// absentValue stands for a key or file that is not there.
type absentValue struct{}

var absent any = absentValue{}

// mergeContext is where in which file a merge is, and -- for a sync, which
// keeps a conflict open rather than deciding it -- how one is settled.
type mergeContext struct {
	file string
	key  string
	sync *syncMerge
}

func (c mergeContext) at(key string) mergeContext {
	if c.key == "" {
		return mergeContext{file: c.file, key: key, sync: c.sync}
	}
	return mergeContext{file: c.file, key: c.key + "." + key, sync: c.sync}
}

// mergeValues is the three-way merge of one value.
func mergeValues(c mergeContext, base, ours, theirs any) any {
	if side, taken := c.sync.taken(c); taken {
		return pick(side, base, ours, theirs)
	}
	switch {
	case reflect.DeepEqual(ours, base):
		return theirs
	case reflect.DeepEqual(theirs, base), reflect.DeepEqual(ours, theirs):
		return ours
	}
	if merged, ok := mergeStructured(c, base, ours, theirs); ok {
		return merged
	}
	if c.sync != nil {
		return c.sync.conflict(c, base, ours, theirs)
	}
	slog.Warn("config: this run and another both changed a setting; keeping this run's",
		slog.String("file", c.file), slog.String("key", c.key))
	return ours
}

// mergeStructured merges what has structure to merge by: two objects, two
// sets, two account lists. ok is false for anything else.
func mergeStructured(c mergeContext, base, ours, theirs any) (any, bool) {
	if filepath.Base(c.file) == "config.json" && (strings.HasPrefix(c.key, "links.") || strings.HasPrefix(c.key, "list_views.")) {
		// A link is one preset: one side's account with the other's
		// arguments is a command nobody wrote. A list view is likewise
		// one layout: one side's columns with the other's sender width
		// is a view nobody wrote.
		return nil, false
	}
	if c.file == SyncAliasesFile && c.key != "" {
		return nil, false // an alias merges whole, as a link does
	}
	if isSet(c) {
		if b, o, th, ok := stringLists(base, ours, theirs); ok {
			return mergeSets(b, o, th), true
		}
	}
	if (c.key == "accounts" || c.key == "list_views") && filepath.Base(c.file) == "config.json" {
		// Both are collections of objects named by their "name" field,
		// matched ignoring case (accountKey, as everywhere): accounts
		// merge inside, list views whole under their name (above).
		if b, o, th, ok := objectLists(base, ours, theirs); ok {
			return mergeByName(c, b, o, th), true
		}
	}
	if isSendAsKey(c.key) {
		if b, o, th, ok := objectLists(base, ours, theirs); ok {
			return mergeByAddress(c, b, o, th), true
		}
	}
	b, bok := asObject(base)
	o, ook := ours.(map[string]any)
	th, tok := theirs.(map[string]any)
	if !bok || !ook || !tok {
		return nil, false
	}
	return mergeObjects(c, b, o, th), true
}

// isSet reports whether the value at c is a set: a whole set file, or a
// set key at the top of config.json or account.json.
func isSet(c mergeContext) bool {
	if c.key == "" {
		return slices.Contains(setFiles, filepath.Base(c.file))
	}
	return slices.Contains(setKeys, c.key)
}

// asObject is v as an object, an absent base counting as an empty one: two
// runs that each add the same object merge its keys.
func asObject(v any) (map[string]any, bool) {
	if v == absent {
		return map[string]any{}, true
	}
	m, ok := v.(map[string]any)
	return m, ok
}

func mergeObjects(c mergeContext, base, ours, theirs map[string]any) map[string]any {
	keys := map[string]bool{}
	for _, m := range []map[string]any{base, ours, theirs} {
		for k := range m {
			keys[k] = true
		}
	}
	out := map[string]any{}
	for k := range keys {
		merged := mergeValues(c.at(k), lookup(base, k), lookup(ours, k), lookup(theirs, k))
		if merged != absent {
			out[k] = merged
		}
	}
	return out
}

func lookup(m map[string]any, key string) any {
	if v, ok := m[key]; ok {
		return v
	}
	return absent
}

// stringLists is the three values as lists of strings, an absent one empty.
func stringLists(vals ...any) (base, ours, theirs []string, ok bool) {
	lists := make([][]string, len(vals))
	for i, v := range vals {
		if v == absent {
			continue
		}
		raw, isList := v.([]any)
		if !isList {
			return nil, nil, nil, false
		}
		for _, e := range raw {
			s, isString := e.(string)
			if !isString {
				return nil, nil, nil, false
			}
			lists[i] = append(lists[i], s)
		}
	}
	return lists[0], lists[1], lists[2], true
}

// mergeSets keeps an element of the base only if neither side removed it,
// and an element not in the base if either side added it.
func mergeSets(base, ours, theirs []string) any {
	var out []string
	for _, e := range slices.Concat(ours, theirs) {
		if slices.Contains(out, e) {
			continue
		}
		inBase := slices.Contains(base, e)
		kept := slices.Contains(ours, e) && slices.Contains(theirs, e)
		if !inBase || kept {
			out = append(out, e)
		}
	}
	slices.Sort(out)
	list := make([]any, len(out))
	for i, e := range out {
		list[i] = e
	}
	return list
}

// objectLists is the three values as lists of objects, an absent one empty.
func objectLists(vals ...any) (base, ours, theirs []any, ok bool) {
	lists := make([][]any, len(vals))
	for i, v := range vals {
		if v == absent {
			continue
		}
		raw, isList := v.([]any)
		if !isList {
			return nil, nil, nil, false
		}
		for _, e := range raw {
			if _, isObject := e.(map[string]any); !isObject {
				return nil, nil, nil, false
			}
		}
		lists[i] = raw
	}
	return lists[0], lists[1], lists[2], true
}

// mergeByName merges a named collection of config.json -- its accounts,
// and its list views -- entry by entry, matched by name ignoring case
// (accountKey): "work" in the base and "Work" on disk are the one
// account, so each side's change to it lands on the one merged entry.
// The order is theirs, with this run's additions after it: both sides
// changed the list, and only an addition, not a reordering, is something
// a command does. The name field itself merges as a value for accounts,
// so a case-only rename by the one side that made it travels; a list
// view merges whole under its name, above, so its name there is the key
// it was matched by.
func mergeByName(c mergeContext, base, ours, theirs []any) any {
	b, o, th := byName(base), byName(ours), byName(theirs)
	var order []string
	for _, list := range [][]any{theirs, ours} {
		for _, e := range list {
			key := accountKey(entryName(e))
			if !slices.Contains(order, key) {
				order = append(order, key)
			}
		}
	}
	out := []any{}
	for _, key := range order {
		merged := mergeValues(c.at(key), lookup(b, key), lookup(o, key), lookup(th, key))
		if merged != absent {
			out = append(out, merged)
		}
	}
	return out
}

// isSendAsKey reports whether a merge key names an account's send_as
// list: the key itself in account.json, or accounts.<name>.send_as in
// config.json's exported view.
func isSendAsKey(key string) bool {
	return key == "send_as" || strings.HasSuffix(key, ".send_as")
}

// mergeByAddress merges an account's send_as entries by address, as
// mergeByName merges accounts: each entry merges as a value under its
// address (so both sides changing one address differently conflicts in a
// sync), entries only one side added are kept, and an entry one side
// removed while the other left it alone goes. The order is theirs, with
// this run's additions after it.
func mergeByAddress(c mergeContext, base, ours, theirs []any) any {
	b, o, th := byAddress(base), byAddress(ours), byAddress(theirs)
	var order []string
	for _, list := range [][]any{theirs, ours} {
		for _, e := range list {
			key := sendAsKey(e)
			if key != "" && !slices.Contains(order, key) {
				order = append(order, key)
			}
		}
	}
	out := []any{}
	for _, key := range order {
		merged := mergeValues(c.at(key), lookup(b, key), lookup(o, key), lookup(th, key))
		if merged != absent {
			out = append(out, merged)
		}
	}
	return out
}

// byAddress is list by sendAsKey: the map send_as merges go through.
func byAddress(list []any) map[string]any {
	m := map[string]any{}
	for _, e := range list {
		m[sendAsKey(e)] = e
	}
	return m
}

// byName is list by accountKey(entryName): the map every account-name
// lookup in the sync and merge code goes through.
func byName(list []any) map[string]any {
	m := map[string]any{}
	for _, e := range list {
		m[accountKey(entryName(e))] = e
	}
	return m
}

func entryName(e any) string {
	obj, _ := e.(map[string]any)
	name, _ := obj["name"].(string)
	return name
}

// mergeSharedFile merges the three versions of one shared file: base and
// ours as this build renders them, theirs as read from disk (nil when the
// file is gone). A file that does not parse is refused rather than
// overwritten, as the loader refuses it.
func mergeSharedFile(path string, base, ours, theirs []byte) ([]byte, error) {
	values := make([]any, 3)
	for i, data := range [][]byte{base, ours, theirs} {
		if data == nil {
			values[i] = absent
			continue
		}
		v, err := decodeJSONValue(data)
		if err != nil {
			return nil, damagedFile(path, err)
		}
		values[i] = v
	}
	merged := mergeValues(mergeContext{file: path}, values[0], values[1], values[2])
	if merged == absent {
		merged = values[1]
	}
	return json.Marshal(merged)
}

// accountNames is the names in a config.json's accounts list, lower-cased.
func accountNames(configJSON []byte) map[string]bool {
	var top struct {
		Accounts []struct {
			Name string `json:"name"`
		} `json:"accounts"`
	}
	names := map[string]bool{}
	if json.Unmarshal(configJSON, &top) != nil {
		return names
	}
	for _, a := range top.Accounts {
		names[accountKey(a.Name)] = true
	}
	return names
}
