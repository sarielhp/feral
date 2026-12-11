package cfg_g

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sarielhp/feral/cfg_acc"
)

// A pull takes from another machine's configuration whatever this one is
// missing (`config pull`). It is a merge with no common ancestor, so it can
// only add: a value set there and unset here is taken, a set is united, an
// account, a link, a list view or a rule that exists only there is added -- and a value
// both machines set, differently, keeps this machine's and is reported. A
// deletion never travels: what was removed here comes back from a machine
// that still has it. plans/config_sync.md is the merge that knows better.
//
// The settings that describe this machine -- where its cache and downloads
// go, its editor and browser -- are never taken.

// PullReport is what a pull did, one line per change: Added what was taken
// from the other machine, Kept what both set differently and this machine
// kept.
type PullReport struct {
	Added []string
	Kept  []string
	// Mismatched are the accounts both machines name that are not the same
	// account -- another type, or another username -- of which nothing was
	// taken; the caller takes none of their files either.
	Mismatched []string
}

// pullDefaultKeys name an account, and are taken only when they name one.
var pullDefaultKeys = []string{"default_account", "default_send_account"}

// puller is one pull: the accounts of both machines, which decide whether a
// name is free, and the report so far.
type puller struct {
	local  []cfg_acc.AccountConfig
	all    []cfg_acc.AccountConfig
	report PullReport
}

// PullConfig adds to local what remote has and local lacks, in memory; the
// caller saves local with SaveConfigFile.
func PullConfig(local, remote *FileConfig) (PullReport, error) {
	DropPlaceholders(local)
	lt, err := configTree(local)
	if err != nil {
		return PullReport{}, err
	}
	rt, err := configTree(remote)
	if err != nil {
		return PullReport{}, err
	}
	p := &puller{}
	if local.Accounts != nil {
		p.local = *local.Accounts
	}
	p.all = slices.Clone(p.local)
	if remote.Accounts != nil {
		p.all = append(p.all, *remote.Accounts...)
	}
	if accounts := p.accounts(lookup(lt, "accounts"), lookup(rt, "accounts")); accounts != absent {
		lt["accounts"] = accounts
	}
	seed, err := configTree(SeedFileConfig())
	if err != nil {
		return PullReport{}, err
	}
	p.settings(lt, rt, seed)
	return p.report, replaceFileConfig(local, lt)
}

// settings pulls config.json's keys other than the accounts into lt. A value
// here that is what a first run writes (seed) counts as unset: a machine
// that was only just set up holds the defaults, not choices.
func (p *puller) settings(lt, rt, seed map[string]any) {
	for _, key := range slices.Sorted(maps.Keys(rt)) {
		if key == "accounts" || slices.Contains(pullLocalKeys, key) {
			continue
		}
		l := lookup(lt, key)
		if reflect.DeepEqual(l, rt[key]) {
			continue
		}
		if reflect.DeepEqual(l, lookup(seed, key)) {
			l = absent
		}
		var v any
		switch {
		case key == "links":
			v = p.links(l, rt[key], lt["accounts"])
		case key == "list_views":
			v = p.listViews(l, rt[key])
		case slices.Contains(pullDefaultKeys, key):
			v = p.accountReference(key, l, rt[key], lt["accounts"])
		default:
			v = p.value(key, l, rt[key])
		}
		if v != absent {
			lt[key] = v
		}
	}
}

// configTree is fc as JSON values, every account with its lists inline.
func configTree(fc *FileConfig) (map[string]any, error) {
	data, err := json.Marshal(fc)
	if err != nil {
		return nil, fmt.Errorf("marshalling the configuration: %w", err)
	}
	v, err := decodeJSONValue(data)
	if err != nil {
		return nil, err
	}
	tree, _ := v.(map[string]any)
	return tree, nil
}

// replaceFileConfig sets fc to what tree holds, keeping what fc saw on disk,
// so a save of it still merges with a change made underneath.
func replaceFileConfig(fc *FileConfig, tree map[string]any) error {
	data, err := json.Marshal(tree)
	if err != nil {
		return fmt.Errorf("marshalling the pulled configuration: %w", err)
	}
	var out FileConfig
	if err := json.Unmarshal(data, &out); err != nil {
		return fmt.Errorf("reading the pulled configuration: %w", err)
	}
	if out.Accounts == nil {
		out.Accounts = &[]cfg_acc.AccountConfig{}
	}
	out.loaded = fc.loaded
	markDefault(*out.Accounts, out.DefaultAccount)
	*fc = out
	return nil
}

// value is the pull of one value: remote's where local has none, a union of
// two string lists, an object key by key, and otherwise local's.
func (p *puller) value(path string, l, r any) any {
	switch {
	case isUnset(r), reflect.DeepEqual(l, r):
		return l
	case isUnset(l):
		p.added(path, r)
		return r
	}
	if lm, ok := l.(map[string]any); ok {
		if rm, isMap := r.(map[string]any); isMap {
			return p.object(path, lm, rm)
		}
	}
	ls, lok := asStrings(l)
	rs, rok := asStrings(r)
	if lok && rok {
		return p.union(path, ls, rs)
	}
	p.kept(path, l, r)
	return l
}

// object pulls rm's keys into lm.
func (p *puller) object(path string, lm, rm map[string]any) map[string]any {
	for _, key := range slices.Sorted(maps.Keys(rm)) {
		if key == "format" {
			continue
		}
		if v := p.value(path+"."+key, lookup(lm, key), rm[key]); v != absent {
			lm[key] = v
		}
	}
	return lm
}

// union is ls with what rs has and it lacks added at its end.
func (p *puller) union(path string, ls, rs []string) []any {
	out := make([]any, 0, len(ls)+len(rs))
	for _, s := range ls {
		out = append(out, s)
	}
	for _, s := range rs {
		if !slices.Contains(ls, s) {
			p.report.Added = append(p.report.Added, fmt.Sprintf("%s += %q", path, s))
			out = append(out, s)
			ls = append(ls, s)
		}
	}
	return out
}

// accounts pulls the account list, matching accounts by name: one only
// remote has is added whole, unless its name already means another account
// here; one both have is pulled key by key.
func (p *puller) accounts(l, r any) any {
	lList, _ := l.([]any)
	rList, ok := r.([]any)
	if !ok {
		return l
	}
	for _, re := range rList {
		rm, isMap := re.(map[string]any)
		name := entryName(rm)
		if !isMap || name == "" {
			continue
		}
		if i := indexByName(lList, name); i >= 0 {
			lm, isLocal := lList[i].(map[string]any)
			if why := otherAccount(lm, rm); why != "" {
				p.report.Kept = append(p.report.Kept, fmt.Sprintf("account %s: %s there, so nothing of it was taken", name, why))
				p.report.Mismatched = append(p.report.Mismatched, name)
			} else if isLocal {
				lList[i] = p.account(lm, rm)
			}
			continue
		}
		if why := p.refuseAccount(name, rm); why != "" {
			p.report.Kept = append(p.report.Kept, fmt.Sprintf("account %s: %s", name, why))
			continue
		}
		if aliases, has := rm["aliases"]; has {
			rm["aliases"] = p.freeAliases(name, aliases)
		}
		p.report.Added = append(p.report.Added, fmt.Sprintf("account %s (%v)", name, rm["type"]))
		lList = append(lList, rm)
	}
	return lList
}

// otherAccount says how the account rm, named as lm is, is another account
// than lm, or "" when it may be the same one: another type, or another
// username where both have one.
func otherAccount(lm, rm map[string]any) string {
	lt, _ := lm["type"].(string)
	rt, _ := rm["type"].(string)
	if lt != "" && rt != "" && !strings.EqualFold(lt, rt) {
		return fmt.Sprintf("it is a %s account", rt)
	}
	lu, _ := lm["username"].(string)
	ru, _ := rm["username"].(string)
	if lu != "" && ru != "" && !strings.EqualFold(lu, ru) {
		return fmt.Sprintf("its username is %q", ru)
	}
	return ""
}

// refuseAccount says why an account only remote has is not added, or "".
// Its name passes what every new account passes; its display name, which
// -A accepts too, must name nothing here; and an mbox account is a file on
// the other machine.
func (p *puller) refuseAccount(name string, rm map[string]any) string {
	if err := CheckNewAccountName(p.local, name, -1); err != nil {
		return err.Error()
	}
	if display, _ := rm["display_name"].(string); display != "" && NamesAccount(p.local, display) {
		return fmt.Sprintf("its display name %q already means another account here", display)
	}
	if typ, _ := rm["type"].(string); strings.EqualFold(typ, "mbox") {
		return "an mbox account is a file on the other machine; add it here with `feral account add mbox`"
	}
	return ""
}

func indexByName(list []any, name string) int {
	return slices.IndexFunc(list, func(e any) bool { return strings.EqualFold(entryName(e), name) })
}

// account pulls one account both machines have.
func (p *puller) account(lm, rm map[string]any) map[string]any {
	name := entryName(lm)
	path := "accounts." + name
	for _, key := range slices.Sorted(maps.Keys(rm)) {
		var v any
		switch {
		case slices.Contains(pullAccountLocalKeys, key):
			continue
		case key == "rules":
			v = p.rules(path+".rules", lookup(lm, key), rm[key])
		case key == "send_as":
			v = p.sendAs(path+".send_as", lookup(lm, key), rm[key])
		case key == "aliases":
			v = p.value(path+".aliases", lookup(lm, key), p.freeAliases(name, rm[key]))
		default:
			v = p.value(path+"."+key, lookup(lm, key), rm[key])
		}
		if v != absent {
			lm[key] = v
		}
	}
	return lm
}

// freeAliases is the aliases in r that no other account, on either machine,
// answers to; an alias that would mean two accounts is reported and left.
func (p *puller) freeAliases(account string, r any) any {
	rs, ok := asStrings(r)
	if !ok {
		return r
	}
	var others []cfg_acc.AccountConfig
	for _, acc := range p.all {
		if !strings.EqualFold(acc.Name, account) {
			others = append(others, acc)
		}
	}
	out := []any{}
	for _, alias := range rs {
		if NamesAccount(others, alias) {
			p.report.Kept = append(p.report.Kept,
				fmt.Sprintf("accounts.%s.aliases: %q already means another account", account, alias))
			continue
		}
		out = append(out, alias)
	}
	return out
}

// rules pulls an account's rules. A rule is known by what it matches, its
// sender, subject and list: one only remote has is added at the end, and one
// both have, filing differently, keeps this machine's.
func (p *puller) rules(path string, l, r any) any {
	lList, _ := l.([]any)
	rList, ok := r.([]any)
	if !ok {
		return l
	}
	for _, rr := range rList {
		key := ruleKey(rr)
		i := slices.IndexFunc(lList, func(lr any) bool { return ruleKey(lr) == key })
		switch {
		case i < 0:
			p.added(path, rr)
			lList = append(lList, rr)
		case !reflect.DeepEqual(lList[i], rr):
			p.kept(path, lList[i], rr)
		}
	}
	return lList
}

// ruleKey is what a rule matches, as MatchRules compares it.
func ruleKey(rule any) string {
	m, _ := rule.(map[string]any)
	sender, _ := m["sender"].(string)
	subject, _ := m["subject"].(string)
	list, _ := m["list"].(string)
	return strings.ToLower(strings.TrimSpace(sender)) + "\x00" +
		strings.ToLower(strings.TrimSpace(subject)) + "\x00" +
		cfg_acc.NormalizeListID(list)
}

// sendAs pulls an account's send-as addresses, keyed by address:
// one only remote has is added at the end, one both have keeps this
// machine's entry (its verified date and name are this machine's proof),
// and nothing is ever removed -- a deletion never travels in a pull.
func (p *puller) sendAs(path string, l, r any) any {
	lList, _ := l.([]any)
	rList, ok := r.([]any)
	if !ok {
		return l
	}
	for _, rr := range rList {
		key := sendAsKey(rr)
		if key == "" {
			continue
		}
		i := slices.IndexFunc(lList, func(lr any) bool { return sendAsKey(lr) == key })
		switch {
		case i < 0:
			p.added(path, rr)
			lList = append(lList, rr)
		case !reflect.DeepEqual(lList[i], rr):
			p.kept(path, lList[i], rr)
		}
	}
	return lList
}

// sendAsKey is a send_as entry's address, lower-cased: the collection's key.
func sendAsKey(entry any) string {
	m, _ := entry.(map[string]any)
	addr, _ := m["address"].(string)
	return strings.ToLower(strings.TrimSpace(addr))
}

// links pulls the links. A link is one whole: one only remote has is added,
// and one both have, differently, keeps this machine's rather than becoming
// half of each. A link whose name could not be a symlink here, or whose
// account is not here after the pull, is left out.
func (p *puller) links(l, r, accounts any) any {
	rm, ok := r.(map[string]any)
	if !ok {
		return l
	}
	lm, _ := asObject(l)
	if lm == nil {
		lm = map[string]any{}
	}
	list, _ := accounts.([]any)
	for _, name := range slices.Sorted(maps.Keys(rm)) {
		path := "links." + name
		lv, here := lm[name]
		switch {
		case here && !reflect.DeepEqual(lv, rm[name]):
			p.kept(path, lv, rm[name])
		case here:
		case ValidateLinkName(name) != nil:
			p.report.Kept = append(p.report.Kept, fmt.Sprintf("%s: %v", path, ValidateLinkName(name)))
		case !linkAccountHere(rm[name], list):
			p.report.Kept = append(p.report.Kept, fmt.Sprintf("%s: its account is not here", path))
		default:
			p.added(path, rm[name])
			lm[name] = rm[name]
		}
	}
	return lm
}

// listViews pulls the user list views. A view is one whole, keyed by its
// name as accounts are: one only remote has is added at the end, and one
// both have, differently, keeps this machine's rather than becoming half
// of each -- as links are pulled. A remote entry with no name is left.
func (p *puller) listViews(l, r any) any {
	rList, ok := r.([]any)
	if !ok {
		return l
	}
	lList, _ := l.([]any)
	for _, rv := range rList {
		rm, isView := rv.(map[string]any)
		name := entryName(rm)
		if !isView || name == "" {
			continue
		}
		path := "list_views." + name
		if i := indexByName(lList, name); i >= 0 {
			if !reflect.DeepEqual(lList[i], rv) {
				p.kept(path, lList[i], rv)
			}
			continue
		}
		p.added(path, rv)
		lList = append(lList, rv)
	}
	if len(lList) == 0 {
		return l
	}
	return lList
}

// linkAccountHere reports whether a link names no account, or one in list.
func linkAccountHere(link any, list []any) bool {
	m, _ := link.(map[string]any)
	account, _ := m["account"].(string)
	return account == "" || indexByName(list, account) >= 0
}

// accountReference pulls a setting that names an account. Unset, it is
// still a setting -- the first account -- so it is taken only by a machine
// that had no account, and only when the account it names is here after the
// pull.
func (p *puller) accountReference(path string, l, r, accounts any) any {
	name, _ := r.(string)
	list, _ := accounts.([]any)
	switch {
	case !isUnset(l) || name == "":
	case len(p.local) > 0:
		p.report.Kept = append(p.report.Kept, fmt.Sprintf("%s: there %q; here unset, meaning the first account", path, name))
		return l
	case indexByName(list, name) < 0:
		p.report.Kept = append(p.report.Kept, fmt.Sprintf("%s: %q names no account here", path, name))
		return l
	}
	return p.value(path, l, r)
}

func (p *puller) added(path string, v any) {
	if isSecret(path) {
		p.report.Added = append(p.report.Added, path+" (secret)")
		return
	}
	p.report.Added = append(p.report.Added, fmt.Sprintf("%s = %s", path, render(v)))
}

func (p *puller) kept(path string, l, r any) {
	if isSecret(path) {
		p.report.Kept = append(p.report.Kept, path+": differs (secret)")
		return
	}
	p.report.Kept = append(p.report.Kept, fmt.Sprintf("%s: here %s, there %s", path, render(l), render(r)))
}

func isSecret(path string) bool {
	last := path[strings.LastIndex(path, ".")+1:]
	return slices.Contains(pullSecretKeys, last)
}

// isUnset reports whether v holds no setting: absent, null, "", or an empty
// list or object.
func isUnset(v any) bool {
	switch t := v.(type) {
	case nil, absentValue:
		return true
	case string:
		return t == ""
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	}
	return false
}

// asStrings is v as a list of strings.
func asStrings(v any) ([]string, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, isString := e.(string)
		if !isString {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// render is v as compact JSON, cut to a line, every secret in it masked.
func render(v any) string {
	data, err := json.Marshal(masked(v))
	if err != nil {
		return fmt.Sprint(v)
	}
	const limit = 70
	if utf8.RuneCount(data) <= limit {
		return string(data)
	}
	return string([]rune(string(data))[:limit]) + "…"
}

// masked is v with the value of every secret key, at any depth, replaced.
func masked(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			if slices.Contains(pullSecretKeys, k) && !isUnset(e) {
				out[k] = "(secret)"
				continue
			}
			out[k] = masked(e)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = masked(e)
		}
		return out
	}
	return v
}
