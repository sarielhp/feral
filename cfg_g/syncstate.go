package cfg_g

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/sarielhp/feral/fileformat"
)

// What a sync carries from one run to the next beside the base, and the
// rules for a first contact (plans/config_sync.md §5a, §9).

// SyncConflictsFile is the record of the open conflicts, in the base's
// directory: each one's two values, as the last sync left them.
const SyncConflictsFile = "conflicts.json"

// syncConflictsFormat is conflicts.json's own format.
const syncConflictsFormat = 1

// storedConflict is an open conflict with its two values as JSON values;
// absent when a side has none.
type storedConflict struct {
	local, remote any
}

// readSyncConflicts reads the open conflicts the last sync recorded. A
// damaged record is refused: read as empty, a conflict would stay open
// against an edit meant to settle it.
func readSyncConflicts(baseDir string) (map[string]storedConflict, error) {
	p := filepath.Join(baseDir, SyncConflictsFile)
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v, err := decodeJSONValue(data)
	if err != nil {
		return nil, damagedFile(p, err)
	}
	doc, isObj := v.(map[string]any)
	if !isObj {
		return nil, damagedFile(p, fmt.Errorf("not a JSON object"))
	}
	format, _ := doc["format"].(json.Number)
	n, err := format.Int64()
	if err != nil {
		return nil, damagedFile(p, fmt.Errorf("no format"))
	}
	if err = fileformat.CheckAt(p, int(n), syncConflictsFormat); err != nil {
		return nil, err
	}
	list, isList := doc["conflicts"].([]any)
	if !isList {
		return nil, damagedFile(p, fmt.Errorf("conflicts is not a list"))
	}
	out := map[string]storedConflict{}
	for _, e := range list {
		c, _ := e.(map[string]any)
		path, _ := c["path"].(string)
		if path == "" {
			return nil, damagedFile(p, fmt.Errorf("a conflict without a path"))
		}
		out[path] = storedConflict{local: lookup(c, "local"), remote: lookup(c, "remote")}
	}
	return out, nil
}

// writeSyncConflicts records the open conflicts, or removes the record when
// there are none.
func writeSyncConflicts(baseDir string, open map[string]storedConflict) error {
	p := filepath.Join(baseDir, SyncConflictsFile)
	if len(open) == 0 {
		if configWritesForbidden.Load() {
			return ErrConfigWriteForbidden
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	list := make([]any, 0, len(open))
	for _, path := range slices.Sorted(maps.Keys(open)) {
		c := map[string]any{"path": path}
		if open[path].local != absent {
			c["local"] = open[path].local
		}
		if open[path].remote != absent {
			c["remote"] = open[path].remote
		}
		list = append(list, c)
	}
	data, err := json.MarshalIndent(map[string]any{"format": syncConflictsFormat, "conflicts": list}, "", "  ")
	if err != nil {
		return err
	}
	return writeSyncCopy(p, append(data, '\n'))
}

// settledByEdit is the value of a conflict that one side edited since the
// last sync recorded it, the other side unchanged: the edit settles it
// (§5a). ok is false while it stays open.
func settledByEdit(prior storedConflict, ours, theirs any) (any, bool) {
	oursKept, theirsKept := reflect.DeepEqual(ours, prior.local), reflect.DeepEqual(theirs, prior.remote)
	switch {
	case oursKept && !theirsKept:
		return theirs, true
	case theirsKept && !oursKept:
		return ours, true
	}
	return nil, false
}

// checkTaken refuses a --take of a path that is not an open conflict: the
// merge applies a take before it looks for a conflict, so taking a path
// that is not one would force that side's value over a change the other
// side made.
func checkTaken(take map[string]SyncSide, open []SyncConflict) error {
	var openPaths []string
	for _, c := range open {
		openPaths = append(openPaths, c.Path)
	}
	for _, path := range slices.Sorted(maps.Keys(take)) {
		if slices.Contains(openPaths, path) {
			continue
		}
		if len(openPaths) == 0 {
			return fmt.Errorf("%s is not an open conflict; there are none", path)
		}
		return fmt.Errorf("%s is not an open conflict; open: %s", path, strings.Join(openPaths, ", "))
	}
	return nil
}

// firstContactBase is the base a first contact merges against: config.json's
// settings as a first run writes them, for the keys both sides have. A value
// equal to the seed counts as unset, as `config pull` counts it, so a machine
// just set up takes the other's settings rather than conflicting on every
// default. Only keys both sides have: a key one side lacks is added, never
// read as deleted.
func firstContactBase(local, remote syncFiles) (syncFiles, error) {
	l, lok := local["config.json"].(map[string]any)
	r, rok := remote["config.json"].(map[string]any)
	if !lok || !rok {
		return syncFiles{}, nil
	}
	seedTree, err := configTree(SeedFileConfig())
	if err != nil {
		return nil, err
	}
	seed, _ := syncView("config.json", seedTree).(map[string]any)
	base := map[string]any{}
	for k, v := range seed {
		_, inL := l[k]
		_, inR := r[k]
		if inL && inR && k != "accounts" && k != "links" && k != "list_views" {
			base[k] = v
		}
	}
	return syncFiles{"config.json": base}, nil
}

// syncIdentityRecord mirrors loadAccountJSON: after a normal save the
// root entry carries only the account name and backend. Its principal is
// in the separate account file. Inline accounts have no such file.
func (t syncFiles) syncIdentityRecord(entry map[string]any) map[string]any {
	if child, ok := t[accountSyncDir(entryName(entry))+"/account.json"].(map[string]any); ok {
		return child
	}
	return entry
}

// Never merge any of an account's files across principals. Recheck on
// every sync because an account name can be reused after first contact.
func mismatchedAccounts(base, local, remote syncFiles) ([]string, []string) {
	here := byName(accountList(local))
	previous := byName(accountList(base))
	var names, reasons []string
	for _, e := range accountList(remote) {
		key := accountKey(entryName(e))
		lm, both := here[key].(map[string]any)
		if !both {
			continue
		}
		rm, _ := e.(map[string]any)
		l, r := local.syncIdentityRecord(lm), remote.syncIdentityRecord(rm)
		why := otherAccount(l, r)
		if prior, ok := previous[key].(map[string]any); ok && why == "" {
			why = otherAccount(base.syncIdentityRecord(prior), l)
		}
		if why == "" && (isUnset(lookup(l, "username")) || isUnset(lookup(r, "username")) ||
			isUnset(lookup(l, "type")) || isUnset(lookup(r, "type"))) {
			why = "missing account identity"
		}
		if why != "" {
			// The spelling written out is this machine's.
			name := entryName(lm)
			names = append(names, name)
			reasons = append(reasons, fmt.Sprintf("account %s: another account in sync_dir (%s); each machine keeps its own", name, why))
		}
	}
	return names, reasons
}

func accountList(t syncFiles) []any {
	top, _ := t["config.json"].(map[string]any)
	list, _ := top["accounts"].([]any)
	return list
}

// withAccountsFrom is t with the named accounts of src, and their files,
// added back.
func (t syncFiles) withAccountsFrom(src syncFiles, names []string) syncFiles {
	if len(names) == 0 {
		return t
	}
	out := maps.Clone(t)
	top, _ := out["config.json"].(map[string]any)
	top = maps.Clone(top)
	list := slices.Clone(accountList(out))
	for _, e := range accountList(src) {
		if hasAccountName(names, entryName(e)) {
			list = append(list, e)
		}
	}
	top["accounts"] = list
	out["config.json"] = top
	for rel, v := range src {
		for _, name := range names {
			if strings.HasPrefix(rel, accountSyncDir(name)+"/") {
				out[rel] = v
			}
		}
	}
	return out
}

// holdReferences keeps this machine's value of a setting that names an
// account -- default_send_account, a link's account -- when the merged one
// names an account this machine does not have, as `config pull` leaves it.
// The base keeps its old value too, so the next sync, once the account is
// here, takes the new one instead of reading this machine's as an edit.
func holdReferences(out *syncOutcome, local, base syncFiles, here []string) []string {
	merged, _ := out.local["config.json"].(map[string]any)
	if merged == nil {
		return nil
	}
	l, _ := local["config.json"].(map[string]any)
	b, _ := base["config.json"].(map[string]any)
	top, newBase := maps.Clone(merged), cloneTop(out.base)
	var reasons []string
	if name, _ := top["default_send_account"].(string); name != "" && !hasAccountName(here, name) &&
		!reflect.DeepEqual(top["default_send_account"], lookup(l, "default_send_account")) {
		restore(top, "default_send_account", lookup(l, "default_send_account"))
		restore(newBase, "default_send_account", lookup(b, "default_send_account"))
		reasons = append(reasons, fmt.Sprintf("default_send_account: %s is not an account here; kept this machine's", name))
	}
	if links, isMap := top["links"].(map[string]any); isMap {
		reasons = append(reasons, holdLinks(top, newBase, links, l, b, here)...)
	}
	if len(reasons) > 0 {
		out.local = maps.Clone(out.local)
		out.local["config.json"] = top
		out.base = maps.Clone(out.base)
		out.base["config.json"] = newBase
	}
	return reasons
}

// holdLinks is holdReferences for each link whose account is not here.
func holdLinks(top, newBase, links, l, b map[string]any, here []string) []string {
	lLinks, _ := lookup(l, "links").(map[string]any)
	bLinks, _ := lookup(b, "links").(map[string]any)
	var reasons []string
	held, heldBase := maps.Clone(links), map[string]any{}
	if bl, ok := newBase["links"].(map[string]any); ok {
		heldBase = maps.Clone(bl)
	}
	for _, name := range slices.Sorted(maps.Keys(links)) {
		if reflect.DeepEqual(links[name], lookup(lLinks, name)) {
			continue
		}
		why := linkHeld(name, links[name], here)
		if why == "" {
			continue
		}
		restore(held, name, lookup(lLinks, name))
		restore(heldBase, name, lookup(bLinks, name))
		reasons = append(reasons, fmt.Sprintf("link %s: %s; kept this machine's", name, why))
	}
	if len(reasons) > 0 {
		top["links"] = held
		newBase["links"] = heldBase
	}
	return reasons
}

// linkHeld says why a link that arrived or changed is not taken here, or
// "": a name this machine refuses as a link (`config pull` refuses it too),
// or an account this machine does not have.
func linkHeld(name string, link any, here []string) string {
	if err := ValidateLinkName(name); err != nil {
		return err.Error()
	}
	m, _ := link.(map[string]any)
	if account, _ := m["account"].(string); account != "" && !hasAccountName(here, account) {
		return fmt.Sprintf("account %s is not here", account)
	}
	return ""
}

// linkChanges are the links next has that local lacks, and those it lost.
func linkChanges(local, next syncFiles) (added, removed []string) {
	l, _ := lookup(cloneTop(local), "links").(map[string]any)
	n, _ := lookup(cloneTop(next), "links").(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(n)) {
		if _, had := l[name]; !had {
			added = append(added, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(l)) {
		if _, has := n[name]; !has {
			removed = append(removed, name)
		}
	}
	return added, removed
}

func cloneTop(t syncFiles) map[string]any {
	top, _ := t["config.json"].(map[string]any)
	if top == nil {
		return map[string]any{}
	}
	return maps.Clone(top)
}

// restore sets key in m to v, or removes it when v is absent.
func restore(m map[string]any, key string, v any) {
	if v == absent {
		delete(m, key)
		return
	}
	m[key] = v
}

// checkSyncDirPlace refuses a sync_dir that is the configuration directory,
// inside it, or holds it: the export is the shared state without its
// secrets, and written there it would replace the live files.
func checkSyncDirPlace(configDir, syncDir string) error {
	c, s := resolvedPath(configDir), resolvedPath(syncDir)
	if c == s || isWithin(s, c) || isWithin(c, s) {
		return fmt.Errorf("sync_dir %s overlaps the configuration directory %s; choose a directory of its own", syncDir, configDir)
	}
	return nil
}

func isWithin(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolvedPath is p absolute, with the symlinks of the longest part of it
// that exists resolved: the configuration directory is often reached through
// one (~/.config/mail_cli).
func resolvedPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	rest := ""
	for dir := abs; ; dir = filepath.Dir(dir) {
		if resolved, evalErr := filepath.EvalSymlinks(dir); evalErr == nil {
			return filepath.Join(resolved, rest)
		}
		if filepath.Dir(dir) == dir {
			return abs
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

// SyncOriginFile is the file in the base's directory that names the sync_dir
// the base was made against. Against another one the base is another history:
// what that directory lacks would read as deleted, so a sync there needs --init.
const SyncOriginFile = "sync_dir"

// checkSyncOrigin refuses a sync_dir other than the one the base was made
// against.
func checkSyncOrigin(baseDir, syncDir string) error {
	data, err := os.ReadFile(filepath.Join(baseDir, SyncOriginFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if was := strings.TrimSpace(string(data)); was != resolvedPath(syncDir) {
		return fmt.Errorf("this machine last synced with %s, not %s; to start over with the new one, run with --init", was, syncDir)
	}
	return nil
}

func writeSyncOrigin(baseDir, syncDir string) error {
	return writeSyncCopy(filepath.Join(baseDir, SyncOriginFile), []byte(resolvedPath(syncDir)+"\n"))
}
