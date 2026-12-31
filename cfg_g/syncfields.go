package cfg_g

import (
	"maps"
	"path"
	"slices"
	"strings"
)

// The field table: for every key of the shared files, how it travels between
// machines (plans/config_sync.md §5). It is the one list that the canonical
// layout (which arrays are sets), the save's merge, `config pull` (what stays
// on this machine, what is a secret) and the sync export read, so a key is
// classified once. TestSyncFieldsCoverEveryKey fails on a key of FileConfig,
// LLMConfig or AccountConfig the table does not name, so a new field is never
// exported, or left out, by accident.
//
// The export is an allowlist: only a key named here with an exported policy
// leaves the machine. cfg_g keeps keys it does not know (keepUnknownKeys), and
// a key a newer build added may be a secret.

// syncPolicy is how one key travels.
type syncPolicy int

const (
	// syncValue is one value: the side that changed it wins; both, differently,
	// is a conflict.
	syncValue syncPolicy = iota
	// syncSet is an array of strings whose order means nothing: merged element
	// by element, and sorted in the canonical layout.
	syncSet
	// syncOrdered is an array whose order means something (rules: the first
	// that matches fires), merged as one value.
	syncOrdered
	// syncKeyed is a collection of records matched by key -- accounts by name,
	// links by their name, list views by their name, the LLM settings by
	// field -- then merged inside.
	syncKeyed
	// syncIdentity names a record in its collection (an account's name).
	syncIdentity
	// syncLocal describes this machine -- a path, a program, a choice that is
	// not the same everywhere -- and is never exported.
	syncLocal
	// syncSecret is never exported, and never printed in a report.
	syncSecret
	// syncFileMeta describes the file rather than a setting (format), or is
	// a key a build reads and never writes (config.json's global lists, which
	// moved to the accounts). Never exported.
	syncFileMeta
)

// exported reports whether a key of this policy is written to sync_dir.
func (p syncPolicy) exported() bool {
	return p != syncLocal && p != syncSecret && p != syncFileMeta
}

// configFields are config.json's keys.
var configFields = map[string]syncPolicy{
	"format":               syncFileMeta,
	"username":             syncValue,
	"password":             syncSecret,
	"imap_host":            syncLocal,
	"download_dir":         syncLocal,
	"limit":                syncValue,
	"score_threshold":      syncValue,
	"spam_folder":          syncValue,
	"received_folder":      syncValue,
	"spam_learn":           syncValue,
	"unspam_learn":         syncValue,
	"allowed_languages":    syncSet,
	"block_political":      syncValue,
	"auto_unsubscribe":     syncValue,
	"whitelist":            syncFileMeta,
	"blacklist":            syncFileMeta,
	"rules":                syncFileMeta,
	"accounts":             syncKeyed,
	"browser":              syncLocal,
	"editor":               syncLocal,
	"editor_args":          syncLocal,
	"read_only":            syncLocal,
	"llm":                  syncKeyed,
	"attachment_save_dir":  syncLocal,
	"save_locations":       syncLocal,
	"save_sent_copy":       syncValue,
	"github_url":           syncValue,
	"tui_watch":            syncLocal,
	"tui_key_hints":        syncLocal,
	"detach_unread":        syncValue,
	"mutt_aliases":         syncValue,
	"default_send_account": syncValue,
	"my_emails":            syncSet,
	"default_account":      syncLocal,
	"sync_dir":             syncLocal,
	"machines":             syncLocal,
	"this_machine":         syncLocal,
	"links":                syncKeyed,
	"list_views":           syncKeyed,
}

// Service addresses stay with their credentials. Importing an endpoint
// could send both a local key and mail to an unapproved provider.
var llmFields = map[string]syncPolicy{
	"endpoint":         syncLocal,
	"api_key":          syncSecret,
	"model":            syncValue,
	"temperature":      syncValue,
	"max_tokens":       syncValue,
	"system_prompt":    syncValue,
	"reasoning_effort": syncValue,
	"auto_summary":     syncValue,
	"auto_subject":     syncValue,
}

// accountFields are the keys of an account: its entry in config.json's
// accounts and its account.json. read_only, calendar_manager and
// account_type are this machine's choices (account_type "test" is what lets
// the mutating live tests at an account), and path names a file here.
var accountFields = map[string]syncPolicy{
	"format":            syncFileMeta,
	"name":              syncIdentity,
	"display_name":      syncValue,
	"user_name":         syncValue,
	"user_email":        syncValue,
	"type":              syncValue,
	"username":          syncValue,
	"password":          syncSecret,
	"imap_host":         syncLocal,
	"jmap_session_url":  syncLocal,
	"spam_folder":       syncValue,
	"received_folder":   syncValue,
	"spam_learn":        syncValue,
	"unspam_learn":      syncValue,
	"aliases":           syncSet,
	"whitelist":         syncSet,
	"blacklist":         syncSet,
	"rules":             syncOrdered,
	"approved_senders":  syncSet,
	"screener":          syncValue,
	"calendar_manager":  syncLocal,
	"account_type":      syncLocal,
	"read_only":         syncLocal,
	"read_only_folders": syncSet,
	"save_sent_copy":    syncValue,
	"pgp_key_id":        syncValue,
	"badge":             syncValue,
	"inbox_max_age":     syncValue,
	"path":              syncLocal,
	// send_as is an account-level list of objects keyed by address.
	// No existing policy merges an account-level list of objects
	// element by element -- accounts key by name at the top level and
	// links merge whole -- so send_as uses the closest declaration,
	// syncKeyed, and merge3/syncmerge merge it by address (see
	// mergeByAddress there): entries both sides added differently
	// conflict as values under an address, and pull only adds.
	"send_as": syncKeyed,
}

// setFiles are the shared files that are themselves one set.
var setFiles = []string{"whitelist.json", "blacklist.json"}

// setKeys are the keys, in config.json and account.json, whose arrays are
// sets: their order means nothing, so it is sorted away.
var setKeys = keysWith(func(p syncPolicy) bool { return p == syncSet }, configFields, accountFields)

// pullLocalKeys are config.json's keys that `config pull` never takes: this
// machine's settings, the file's format and the global lists. The account
// references are left to pullDefaultKeys, which takes them when this machine
// has no accounts yet.
var pullLocalKeys = slices.DeleteFunc(
	keysWith(func(p syncPolicy) bool { return p == syncLocal || p == syncFileMeta }, configFields),
	func(k string) bool { return slices.Contains(pullDefaultKeys, k) })

// pullAccountLocalKeys are an account's keys a pull leaves alone in an
// account both machines have: its name, its format and this machine's
// choices. read_only and calendar_manager are written only when true, so
// their absence here is a setting that a pull must not read as missing.
var pullAccountLocalKeys = keysWith(func(p syncPolicy) bool {
	return p == syncLocal || p == syncFileMeta || p == syncIdentity
}, accountFields)

// pullSecretKeys are keys whose values a report never prints, at any depth.
var pullSecretKeys = keysWith(func(p syncPolicy) bool { return p == syncSecret }, configFields, llmFields, accountFields)

// keysWith is the sorted, distinct keys of the tables whose policy matches.
func keysWith(match func(syncPolicy) bool, tables ...map[string]syncPolicy) []string {
	var out []string
	for _, table := range tables {
		for k, p := range table {
			if match(p) && !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	slices.Sort(out)
	return out
}

// syncTextFiles are the files of an account's directory that are exported
// as text, not JSON: the signature, as the user wrote it. An empty one is a
// signature set to nothing, which differs from none.
var syncTextFiles = []string{SignatureFile}

// isSyncText reports whether rel, a path in a sync tree, is a text file.
func isSyncText(rel string) bool {
	return slices.Contains(syncTextFiles, path.Base(rel))
}

// exportedKeys are the dotted paths of every exported key, sorted: what a
// change to must raise SyncFormat.
func exportedKeys() []string {
	var out []string
	add := func(prefix string, table map[string]syncPolicy) {
		for _, k := range slices.Sorted(maps.Keys(table)) {
			if table[k].exported() {
				out = append(out, prefix+k)
			}
		}
	}
	add("", configFields)
	add("llm.", llmFields)
	add("accounts[].", accountFields)
	for _, name := range syncTextFiles {
		out = append(out, "accounts[]/"+name)
	}
	slices.Sort(out)
	return out
}

// syncView is the part of a shared file that is exported: of an object, the
// keys the table exports, recursing into the accounts and the LLM settings;
// of a set or rules file, all of it. An mbox account -- a file on one machine
// -- is left out whole. name is the file's base name; v is the decoded
// document, which syncView does not change.
func syncView(name string, v any) any {
	switch name {
	case "config.json":
		return viewObject(v, configFields)
	case "account.json":
		return viewObject(v, accountFields)
	}
	return v
}

// viewObject keeps the exported keys of obj, by table.
func viewObject(v any, table map[string]syncPolicy) any {
	obj, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := map[string]any{}
	for k, e := range obj {
		// A null is no setting: the struct saves one for a pointer never set.
		if p, known := table[k]; !known || !p.exported() || e == nil {
			continue
		}
		switch {
		case k == "accounts" && isConfigTable(table):
			out[k] = viewAccounts(e)
		case k == "llm" && isConfigTable(table):
			out[k] = viewObject(e, llmFields)
		default:
			out[k] = e
		}
	}
	return out
}

func isConfigTable(table map[string]syncPolicy) bool {
	_, ok := table["links"]
	return ok
}

// viewAccounts is config.json's accounts without the mbox accounts, each
// reduced to its exported keys.
func viewAccounts(v any) any {
	list, ok := v.([]any)
	if !ok {
		return v
	}
	out := make([]any, 0, len(list))
	for _, e := range list {
		if acc, isObj := e.(map[string]any); isObj && isMboxAccount(acc) {
			continue
		}
		out = append(out, viewObject(e, accountFields))
	}
	return out
}

func isMboxAccount(acc map[string]any) bool {
	t, _ := acc["type"].(string)
	return strings.EqualFold(t, "mbox")
}
