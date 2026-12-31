package cfg_g

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cfg_acc"
)

// SyncConfig keeps this machine's configuration and sync_dir in step
// (plans/config_sync.md §3): what changed on one side since the last sync
// is copied to the other, what changed on both is merged, and a setting
// both changed differently is a conflict left open on both sides. The base
// -- the exported state as of the last sync -- lives in SyncBaseDir and is
// written last, so a sync cut short is repeated rather than lost.
//
// Only what the field table exports travels (syncView); every other key of
// a live file is kept as it is, and an mbox account stays on its machine.
// An account removed on the other side leaves this machine's config; its
// settings directory, token and cache stay and are reported. Under
// --dry-run (ForbidConfigWrites) it reports and writes nothing.

// SyncBaseDir is the base's directory in the configuration directory.
const SyncBaseDir = "sync_base"

// syncAccountFiles are the files of an account directory that are exported.
var syncAccountFiles = SharedFiles[1:]

// SyncOptions are the conflicts the user settled -- Take by path, TakeAll
// every one -- and Init, a first contact: the base is not merged against
// (a new sync_dir is another history), and the open conflicts are dropped.
type SyncOptions struct {
	Take    map[string]SyncSide
	TakeAll *SyncSide
	Init    bool
	// Aliases is the contacts book, whose aliases the sync carries
	// (SyncAliasesFile); nil leaves them out.
	Aliases SyncBook
}

// SyncReport is what a sync did, or would do under --dry-run.
type SyncReport struct {
	// Imported and Exported name the values changed here and in sync_dir.
	Imported, Exported []string
	Conflicts          []SyncConflict
	// AddedAccounts arrived from sync_dir; each still needs a sign-in here.
	// RemovedAccounts left this machine's config, removed elsewhere.
	AddedAccounts, RemovedAccounts []string
	// AddedLinks arrived, and need their symlinks made here; RemovedLinks
	// were removed elsewhere, and their symlinks here stay.
	AddedLinks, RemovedLinks []string
	// Skipped are the accounts sync_dir has that were not added here, and why.
	Skipped []string
}

// SyncConfig runs one sync between configDir and syncDir.
func SyncConfig(configDir, syncDir string, opts SyncOptions) (SyncReport, error) {
	if err := checkSyncDirPlace(configDir, syncDir); err != nil {
		return SyncReport{}, err
	}
	// Under --dry-run it only reads -- the live files are replaced whole --
	// so it takes no lock, whose file would be a write.
	if !configWritesForbidden.Load() {
		configPath := filepath.Join(configDir, "config.json")
		release, err := dirlock.GuardFile(configPath)
		defer release()
		if err != nil {
			return SyncReport{}, fmt.Errorf("locking %s: %w", configPath, err)
		}
	}
	if err := checkNoPendingRename(configDir); err != nil {
		return SyncReport{}, err
	}
	if err := checkSyncDirFormat(syncDir); err != nil {
		return SyncReport{}, err
	}
	run := syncRun{configDir: configDir, syncDir: syncDir, baseDir: filepath.Join(configDir, SyncBaseDir)}
	if err := run.read(opts.Init); err != nil {
		return SyncReport{}, err
	}
	if opts.Aliases != nil {
		if err := run.readAliases(opts.Aliases); err != nil {
			return SyncReport{}, err
		}
	}
	return run.sync(opts)
}

// syncRun is one sync: the three trees as read, and the base the merge
// runs against -- the one read, or for a first contact the seed's.
type syncRun struct {
	configDir, syncDir, baseDir string
	base, local, remote         syncFiles
	mergeBase                   syncFiles
	prior                       map[string]storedConflict
	mismatched                  []string
}

func (r *syncRun) read(init bool) error {
	var err error
	if r.base, err = readSyncTree(r.baseDir); err != nil {
		return err
	}
	if r.local, err = liveSyncFiles(r.configDir); err != nil {
		return err
	}
	if r.remote, err = readSyncTree(r.syncDir); err != nil {
		return err
	}
	if r.prior, err = readSyncConflicts(r.baseDir); err != nil {
		return err
	}
	r.mergeBase = r.base
	if init {
		r.mergeBase, r.prior = syncFiles{}, nil
	} else if _, synced := r.base["config.json"]; synced {
		if err = checkSyncOrigin(r.baseDir, r.syncDir); err != nil {
			return err
		}
	}
	return checkSidesPresent(r.mergeBase, r.local, r.remote, r.syncDir)
}

func (r *syncRun) sync(opts SyncOptions) (SyncReport, error) {
	out, reasons, err := r.merge(opts)
	if err != nil {
		return SyncReport{}, err
	}
	plan, err := planLive(r.configDir, r.local, out.local)
	if err != nil {
		return SyncReport{}, err
	}
	here, err := r.accountsHere(out.local, slices.Concat(plan.skipped, r.mismatched))
	if err != nil {
		return SyncReport{}, err
	}
	if held := holdReferences(&out, r.local, r.mergeBase, here); len(held) > 0 {
		reasons = append(reasons, held...)
		if plan, err = planLive(r.configDir, r.local, out.local); err != nil {
			return SyncReport{}, err
		}
	}
	heldAliases, err := r.applyAliases(&out, opts.Aliases)
	if err != nil {
		return SyncReport{}, err
	}
	reasons = append(reasons, heldAliases...)
	addedLinks, removedLinks := linkChanges(r.local, out.local)
	rep := SyncReport{
		AddedLinks:      addedLinks,
		RemovedLinks:    removedLinks,
		Imported:        diffTrees(r.local, out.local.withoutAccounts(plan.skipped)),
		Exported:        diffTrees(r.remote, out.remote),
		Conflicts:       out.conflicts,
		AddedAccounts:   addedAccounts(r.local, out.local, plan.skipped),
		RemovedAccounts: plan.removed,
		Skipped:         append(reasons, plan.reasons...),
	}
	if configWritesForbidden.Load() {
		return rep, nil
	}
	if err = plan.write(); err != nil {
		return rep, err
	}
	if err = writeSyncTree(r.syncDir, r.remote, out.remote, true); err != nil {
		return rep, err
	}
	if err = writeSyncTree(r.baseDir, r.base, out.base.withoutAccounts(plan.skipped), false); err != nil {
		return rep, err
	}
	if err = writeSyncConflicts(r.baseDir, out.stored); err != nil {
		return rep, err
	}
	return rep, writeSyncOrigin(r.baseDir, r.syncDir)
}

// merge runs the sync's merge: accounts that meet for the first time and
// are not the same account are left out of it and kept on each side; a
// first contact merges against the seed; a --take is first checked
// against the open conflicts.
func (r *syncRun) merge(opts SyncOptions) (syncOutcome, []string, error) {
	mismatched, reasons := mismatchedAccounts(r.mergeBase, r.local, r.remote)
	r.mismatched = mismatched
	base := r.mergeBase.withoutAccounts(mismatched)
	local, remote := r.local.withoutAccounts(mismatched), r.remote.withoutAccounts(mismatched)
	if _, synced := base["config.json"]; !synced {
		var err error
		if base, err = firstContactBase(local, remote); err != nil {
			return syncOutcome{}, nil, err
		}
	}
	if len(opts.Take) > 0 {
		probe := mergeSync(base, local, remote, SyncOptions{}, r.prior)
		if err := checkTaken(opts.Take, probe.conflicts); err != nil {
			return syncOutcome{}, nil, err
		}
	}
	out := mergeSync(base, local, remote, opts, r.prior)
	out.local = out.local.withAccountsFrom(r.local, mismatched)
	out.remote = out.remote.withAccountsFrom(r.remote, mismatched)
	return out, reasons, nil
}

// accountsHere are the accounts this machine will have after the sync: the
// merged ones it takes, and its mbox accounts, which a sync never moves.
func (r *syncRun) accountsHere(next syncFiles, skipped []string) ([]string, error) {
	full, err := readSyncDoc(filepath.Join(r.configDir, "config.json"))
	if err != nil {
		return nil, err
	}
	var here []string
	for _, name := range next.accountNames() {
		if !hasAccountName(skipped, name) {
			here = append(here, name)
		}
	}
	top, _ := full.(map[string]any)
	list, _ := lookup(top, "accounts").([]any)
	for _, e := range list {
		if acc, _ := e.(map[string]any); isMboxAccount(acc) {
			here = append(here, entryName(e))
		}
	}
	return here, nil
}

// checkSidesPresent refuses a sync where a side that has synced before holds
// no configuration at all. Against the base, a missing config.json reads as
// every setting and account deleted: an empty sync_dir -- a wrong path, a
// fresh clone -- would strip the live configuration, and a missing live one
// would export the deletion to every machine. Only an absent base is a first
// contact.
func checkSidesPresent(base, local, remote syncFiles, syncDir string) error {
	if _, synced := base["config.json"]; !synced {
		return nil
	}
	if _, ok := remote["config.json"]; !ok {
		return fmt.Errorf("%s holds no config.json, but this machine has synced before; check sync_dir, or start over with --init", syncDir)
	}
	if _, ok := local["config.json"]; !ok {
		return errors.New("this machine has no config.json, but has synced before; restore it, or start over with --init")
	}
	return nil
}

// checkSyncDirFormat refuses a sync_dir a newer feral exported.
func checkSyncDirFormat(syncDir string) error {
	data, err := os.ReadFile(filepath.Join(syncDir, SyncFormatFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	found, err := ParseSyncFormat(data)
	if err != nil {
		return err
	}
	return CheckSyncFormat(found)
}

// readSyncDoc decodes one shared file, absent when it is not there. A
// damaged file, or one in a newer format, is refused, as the loader
// refuses it.
func readSyncDoc(p string) (any, error) {
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return absent, nil
	}
	if err != nil {
		return nil, err
	}
	if err = checkSharedFormat(p, data); err != nil {
		return nil, err
	}
	// A wrong shape -- a config.json whose accounts is a string, a list file
	// that is an object -- reads as empty through the generic decode below
	// and a sync would merge that emptiness over the live files. Refuse it
	// as the loader refuses it.
	if err = checkSharedShape(p, data); err != nil {
		return nil, err
	}
	v, err := decodeJSONValue(data)
	if err != nil {
		return nil, damagedFile(p, err)
	}
	if v == nil {
		return nil, damagedFile(p, errors.New("null document"))
	}
	if filepath.Base(p) == "config.json" {
		if err := checkSyncAccounts(v); err != nil {
			return nil, damagedFile(p, err)
		}
	}
	return v, nil
}

// Only an explicit empty array can express removal of every account.
func checkSyncAccounts(doc any) error {
	top, _ := doc.(map[string]any)
	list, ok := top["accounts"].([]any)
	if !ok {
		return errors.New("accounts must be an array")
	}
	seen := make(map[string]bool)
	for _, e := range list {
		key := accountKey(entryName(e))
		if key == "" || seen[key] {
			return fmt.Errorf("missing or duplicate account name %q", key)
		}
		seen[key] = true
	}
	return nil
}

// readTree reads config.json under dir and the files of each account it
// lists, each through view.
func readTree(dir string, view func(name string, v any) any) (syncFiles, error) {
	t := syncFiles{}
	top, err := readSyncDoc(filepath.Join(dir, "config.json"))
	if err != nil || top == absent {
		return t, err
	}
	t["config.json"] = view("config.json", top)
	for _, name := range t.accountNames() {
		for _, f := range syncAccountFiles {
			rel := accountSyncDir(name) + "/" + f
			v, readErr := readSyncDoc(filepath.Join(dir, filepath.FromSlash(rel)))
			if readErr != nil {
				return nil, readErr
			}
			if v != absent {
				t[rel] = view(f, v)
			}
		}
		for _, f := range syncTextFiles {
			rel := accountSyncDir(name) + "/" + f
			data, readErr := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
			if errors.Is(readErr, fs.ErrNotExist) {
				continue
			}
			if readErr != nil {
				return nil, readErr
			}
			t[rel] = string(data)
		}
	}
	return t, nil
}

// liveSyncFiles is the exported view of this machine's configuration.
func liveSyncFiles(configDir string) (syncFiles, error) {
	return readTree(configDir, syncView)
}

// readSyncTree reads sync_dir or the base, which hold views already. It is
// viewed again all the same, so a key an export should never have carried
// is never imported.
func readSyncTree(dir string) (syncFiles, error) {
	return readTree(dir, syncView)
}

// writeSyncTree writes the files of next that differ from prev, which is
// what dir held, and removes those next lacks; withFormat writes the
// export's format as well.
func writeSyncTree(dir string, prev, next syncFiles, withFormat bool) error {
	if configWritesForbidden.Load() {
		return ErrConfigWriteForbidden
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, rel := range treePaths(prev, next) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		v, keep := next[rel]
		if !keep {
			if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			_ = os.Remove(filepath.Dir(p)) // the account's directory, once empty
			continue
		}
		if reflect.DeepEqual(prev[rel], v) {
			continue
		}
		if err := writeSyncFile(p, rel, v); err != nil {
			return err
		}
	}
	if !withFormat {
		return nil
	}
	return writeSyncCopy(filepath.Join(dir, SyncFormatFile), SyncFormatBytes())
}

// writeSyncFile writes one view in the canonical layout.
func writeSyncFile(p, rel string, v any) error {
	if isSyncText(rel) {
		text, _ := v.(string)
		return writeSyncCopy(p, []byte(text))
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	canonical, err := canonicalJSON(rel, data)
	if err != nil {
		return err
	}
	return writeSyncCopy(p, canonical)
}

// writeSyncCopy writes one file of sync_dir or the base: copies of the shared
// state, never the live files, which only writeShared writes. It refuses
// under --dry-run, as writeShared does.
func writeSyncCopy(p string, data []byte) error {
	if configWritesForbidden.Load() {
		return ErrConfigWriteForbidden
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return atomicWriteFile(p, data, 0o600)
}

// livePlan is what a sync writes into the live configuration: each file's
// whole new document, in the order written -- the accounts' files, then
// config.json.
type livePlan struct {
	writes []liveWrite
	// texts and removes are the signatures that change, and those deleted
	// elsewhere.
	texts   []liveWrite
	removes []string
	removed []string
	skipped []string
	reasons []string
}

type liveWrite struct {
	path string
	doc  any
}

func (p livePlan) write() error {
	for _, w := range p.texts {
		text, _ := w.doc.(string)
		if err := writeSignatureFile(w.path, text); err != nil {
			return err
		}
	}
	for _, rm := range p.removes {
		if err := removeSignatureFile(rm); err != nil {
			return err
		}
	}
	for _, w := range p.writes {
		data, err := json.Marshal(w.doc)
		if err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(w.path), 0o700); err != nil {
			return err
		}
		if _, err = writeShared(w.path, data); err != nil {
			return err
		}
	}
	return nil
}

// planLive works out the live files that change from local to next, each
// laid over the file on disk so that what is not exported stays.
func planLive(configDir string, local, next syncFiles) (livePlan, error) {
	var plan livePlan
	if reflect.DeepEqual(local, next) {
		return plan, nil
	}
	configPath := filepath.Join(configDir, "config.json")
	full, err := readSyncDoc(configPath)
	if err != nil {
		return plan, err
	}
	top, accepted := plan.overlayConfig(full, next["config.json"])
	next = next.withoutAccounts(plan.skipped)
	for _, rel := range treePaths(local, next) {
		v, ok := next[rel]
		if rel == "config.json" || rel == SyncAliasesFile || reflect.DeepEqual(local[rel], v) || !accepted[path.Dir(rel)] {
			continue
		}
		p := filepath.Join(configDir, filepath.FromSlash(rel))
		switch {
		case !ok && isSyncText(rel):
			plan.removes = append(plan.removes, p)
			continue
		case !ok:
			continue
		case isSyncText(rel):
			plan.texts = append(plan.texts, liveWrite{path: p, doc: v})
			continue
		}
		if path.Base(rel) == "account.json" {
			fullAcc, readErr := readSyncDoc(p)
			if readErr != nil {
				return plan, readErr
			}
			v = overlay(fullAcc, v, accountFields)
		}
		plan.writes = append(plan.writes, liveWrite{path: p, doc: v})
	}
	if !reflect.DeepEqual(local["config.json"], next["config.json"]) {
		plan.writes = append(plan.writes, liveWrite{path: configPath, doc: top})
	}
	return plan, nil
}

// overlayConfig lays config.json's merged view over the file on disk, and
// returns the directories of the accounts the result has.
func (p *livePlan) overlayConfig(full, view any) (any, map[string]bool) {
	top := overlay(full, view, configFields).(map[string]any)
	fullTop, _ := full.(map[string]any)
	viewTop, _ := view.(map[string]any)
	if llm := overlay(lookup(fullTop, "llm"), lookup(viewTop, "llm"), llmFields).(map[string]any); len(llm) > 0 {
		top["llm"] = llm
	} else {
		delete(top, "llm")
	}
	accounts := p.overlayAccounts(lookup(fullTop, "accounts"), lookup(viewTop, "accounts"))
	top["accounts"] = accounts
	dirs := map[string]bool{}
	for _, e := range accounts {
		dirs[accountSyncDir(entryName(e))] = true
	}
	return top, dirs
}

// overlay is full with each key the table exports taken from view, a key
// view lacks removed, and every other key kept. An absent full is an empty
// object.
func overlay(full, view any, table map[string]syncPolicy) any {
	f, _ := full.(map[string]any)
	v, _ := view.(map[string]any)
	out := maps.Clone(f)
	if out == nil {
		out = map[string]any{}
	}
	for k, policy := range table {
		if !policy.exported() {
			continue
		}
		if e, ok := v[k]; ok {
			out[k] = e
			continue
		}
		delete(out, k)
	}
	return out
}

// overlayAccounts is config.json's accounts after a sync: this machine's, in
// their order, each laid under its merged view, its mbox accounts as they
// are, without those the view removed, then the accounts the view added
// that this machine can take.
func (p *livePlan) overlayAccounts(full, view any) []any {
	fullList, _ := full.([]any)
	viewList, _ := view.([]any)
	viewed := byName(viewList)
	hereByKey := byName(fullList)
	out := []any{}
	for _, e := range fullList {
		name := entryName(e)
		acc, _ := e.(map[string]any)
		v, inView := viewed[accountKey(name)]
		switch {
		case isMboxAccount(acc):
			out = append(out, e)
		case inView:
			laid := overlay(e, v, accountFields)
			// The spelling written out is this machine's: the view
			// names the same account, perhaps in another case.
			if laidMap, ok := laid.(map[string]any); ok && name != "" {
				laidMap["name"] = name
			}
			out = append(out, laid)
		default:
			p.removed = append(p.removed, name)
		}
	}
	for _, e := range viewList {
		name := entryName(e)
		if hereEntry, here := hereByKey[accountKey(name)]; here {
			if acc, _ := hereEntry.(map[string]any); isMboxAccount(acc) {
				p.skip(entryName(hereEntry), "an mbox account of that name is here")
			}
			continue
		}
		if err := checkAddedAccount(out, name); err != nil {
			p.skip(name, err.Error())
			continue
		}
		out = append(out, e)
	}
	return out
}

func (p *livePlan) skip(name, why string) {
	p.skipped = append(p.skipped, name)
	p.reasons = append(p.reasons, fmt.Sprintf("account %s: %s", name, why))
}

// checkAddedAccount refuses an account name this machine cannot take: one
// CheckNewAccountName refuses beside the accounts already here.
func checkAddedAccount(here []any, name string) error {
	data, err := json.Marshal(here)
	if err != nil {
		return err
	}
	var accounts []cfg_acc.AccountConfig
	if err = json.Unmarshal(data, &accounts); err != nil {
		return err
	}
	return CheckNewAccountName(accounts, name, -1)
}

// addedAccounts are the accounts the sync brings here: in the merged view,
// not skipped, and not here before.
func addedAccounts(local, next syncFiles, skipped []string) []string {
	before := local.accountNames()
	var out []string
	for _, name := range next.accountNames() {
		if !hasAccountName(before, name) && !hasAccountName(skipped, name) {
			out = append(out, name)
		}
	}
	return out
}
