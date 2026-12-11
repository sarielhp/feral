package cfg_g

import (
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"
)

// The sync's merge (plans/config_sync.md §3, §5, §5a): three trees of the
// exported shared state -- the base (the state as of the last sync), this
// machine's live configuration and sync_dir -- merged file by file with the
// save's merge (mergeValues), which knows the sets and the accounts. Where
// the save's merge would keep this run's value, a sync records a conflict and
// keeps each side's value: the merge runs once for each output, and a
// conflict keeps the local value in the live configuration, the remote value
// in sync_dir and the old value in the base, so the base does not advance for
// it and the next sync finds it again -- until it is taken (Take) or one side
// is edited to match the other.

// SyncSide is one side of a sync.
type SyncSide int

const (
	// SyncLocal is this machine's live configuration.
	SyncLocal SyncSide = iota
	// SyncRemote is sync_dir.
	SyncRemote
	// syncBase is the base: a conflict leaves it as it was.
	syncBase
)

// SyncConflict is a setting both sides changed, differently, since the last
// sync. Path is how `config sync --take` names it: a key of config.json
// ("limit", "accounts.work.spam_folder"), else the file under sync_dir and
// the key in it ("accounts/work/account.json:spam_folder").
type SyncConflict struct {
	Path   string
	Local  string
	Remote string
}

// syncFiles is a tree of exported state: each file's path under sync_dir,
// with '/', and its decoded view.
type syncFiles map[string]any

// syncMerge is how one pass of the sync's merge settles a conflict.
type syncMerge struct {
	// tie is the side an open conflict keeps in this pass's output.
	tie SyncSide
	// take settles the conflicts it names; takeAll, when set, every one.
	take    map[string]SyncSide
	takeAll *SyncSide
	// prior are the conflicts the last sync left open, with their values.
	prior map[string]storedConflict
	// conflicts are the open conflicts this pass met; stored, their values.
	conflicts []SyncConflict
	stored    map[string]storedConflict
}

// taken is the side c's value is taken from, when the user settled it.
func (m *syncMerge) taken(c mergeContext) (SyncSide, bool) {
	if m == nil {
		return 0, false
	}
	side, ok := m.take[syncPath(c)]
	return side, ok
}

// conflict settles, or records, a value both sides changed differently.
func (m *syncMerge) conflict(c mergeContext, base, ours, theirs any) any {
	if m.takeAll != nil {
		return pick(*m.takeAll, base, ours, theirs)
	}
	path := syncPath(c)
	if prior, open := m.prior[path]; open {
		if v, settled := settledByEdit(prior, ours, theirs); settled {
			return v
		}
	}
	m.conflicts = append(m.conflicts, SyncConflict{Path: path, Local: renderSide(ours), Remote: renderSide(theirs)})
	m.stored[path] = storedConflict{local: ours, remote: theirs}
	return pick(m.tie, base, ours, theirs)
}

// pick is the value of one side.
func pick(side SyncSide, base, ours, theirs any) any {
	switch side {
	case SyncLocal:
		return ours
	case SyncRemote:
		return theirs
	}
	return base
}

// syncPath names the value at c the way SyncConflict.Path does.
func syncPath(c mergeContext) string {
	switch {
	case c.file == "config.json" && c.key != "":
		return c.key
	case c.key == "":
		return c.file
	}
	return c.file + ":" + c.key
}

func renderSide(v any) string {
	if v == absent {
		return "(absent)"
	}
	return render(v)
}

// mergeTrees is one pass of the sync's merge over every file of the three
// trees, without the files of an account the merged config.json lacks.
func mergeTrees(base, local, remote syncFiles, m *syncMerge) syncFiles {
	out := syncFiles{}
	for _, rel := range treePaths(base, local, remote) {
		v := mergeValues(mergeContext{file: rel, sync: m}, treeGet(base, rel), treeGet(local, rel), treeGet(remote, rel))
		if v != absent {
			out[rel] = v
		}
	}
	return out.pruned()
}

// syncOutcome is the three trees a sync leaves, and its open conflicts.
type syncOutcome struct {
	local, remote, base syncFiles
	conflicts           []SyncConflict
	stored              map[string]storedConflict
}

// mergeSync runs the merge once for each output. prior are the conflicts
// the last sync left open.
func mergeSync(base, local, remote syncFiles, opts SyncOptions, prior map[string]storedConflict) syncOutcome {
	pass := func(tie SyncSide) *syncMerge {
		return &syncMerge{tie: tie, take: opts.Take, takeAll: opts.TakeAll, prior: prior, stored: map[string]storedConflict{}}
	}
	l, r, b := pass(SyncLocal), pass(SyncRemote), pass(syncBase)
	return syncOutcome{
		local:     mergeTrees(base, local, remote, l),
		remote:    mergeTrees(base, local, remote, r),
		base:      mergeTrees(base, local, remote, b),
		conflicts: l.conflicts,
		stored:    l.stored,
	}
}

func treePaths(trees ...syncFiles) []string {
	var out []string
	for _, t := range trees {
		for rel := range t {
			if !slices.Contains(out, rel) {
				out = append(out, rel)
			}
		}
	}
	slices.Sort(out)
	return out
}

func treeGet(t syncFiles, rel string) any {
	if v, ok := t[rel]; ok {
		return v
	}
	return absent
}

// accountNames are the names of the accounts in the tree's config.json.
func (t syncFiles) accountNames() []string {
	top, _ := t["config.json"].(map[string]any)
	list, _ := top["accounts"].([]any)
	var out []string
	for _, e := range list {
		if name := entryName(e); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// pruned is t without the files of an account its config.json does not list.
func (t syncFiles) pruned() syncFiles {
	dirs := map[string]bool{}
	for _, name := range t.accountNames() {
		dirs[accountSyncDir(name)] = true
	}
	for rel := range t {
		if strings.HasPrefix(rel, "accounts/") && !dirs[path.Dir(rel)] {
			delete(t, rel)
		}
	}
	return t
}

// withoutAccounts is t without the named accounts and their files.
func (t syncFiles) withoutAccounts(names []string) syncFiles {
	if len(names) == 0 {
		return t
	}
	out := maps.Clone(t)
	if top, ok := t["config.json"].(map[string]any); ok {
		top = maps.Clone(top)
		if list, isList := top["accounts"].([]any); isList {
			top["accounts"] = slices.DeleteFunc(slices.Clone(list), func(e any) bool {
				return hasAccountName(names, entryName(e))
			})
		}
		out["config.json"] = top
	}
	return out.pruned()
}

// accountSyncDir is an account's directory under sync_dir, the same as
// under the configuration directory (AccountDir).
func accountSyncDir(name string) string {
	return "accounts/" + SanitizeLabelForCache(name)
}

// diffTrees names each value that differs between two trees, as
// SyncConflict.Path does.
func diffTrees(a, b syncFiles) []string {
	var out []string
	for _, rel := range treePaths(a, b) {
		diffValue(mergeContext{file: rel}, treeGet(a, rel), treeGet(b, rel), &out)
	}
	return out
}

func diffValue(c mergeContext, a, b any, out *[]string) {
	if reflect.DeepEqual(a, b) {
		return
	}
	if (c.key == "accounts" || c.key == "list_views") && c.file == "config.json" {
		if _, ao, bo, ok := objectLists(absent, a, b); ok {
			am, bm := byName(ao), byName(bo)
			for _, name := range slices.Sorted(maps.Keys(mergedKeys(am, bm))) {
				diffValue(c.at(name), lookup(am, name), lookup(bm, name), out)
			}
			return
		}
	}
	am, aok := asObject(a)
	bm, bok := asObject(b)
	if !aok || !bok || a == absent || b == absent {
		*out = append(*out, syncPath(c))
		return
	}
	for _, k := range slices.Sorted(maps.Keys(mergedKeys(am, bm))) {
		diffValue(c.at(k), lookup(am, k), lookup(bm, k), out)
	}
}

func mergedKeys(objects ...map[string]any) map[string]bool {
	keys := map[string]bool{}
	for _, m := range objects {
		for k := range m {
			keys[k] = true
		}
	}
	return keys
}
