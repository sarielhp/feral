package cfg_g

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
)

// pullFixture decodes a FileConfig from JSON, accounts with their lists
// inline, as LoadConfigFile would hold it.
func pullFixture(t *testing.T, body string) *FileConfig {
	t.Helper()
	var fc FileConfig
	if err := json.Unmarshal([]byte(body), &fc); err != nil {
		t.Fatal(err)
	}
	if fc.Accounts == nil {
		fc.Accounts = &[]cfg_acc.AccountConfig{}
	}
	return &fc
}

func hasLine(lines []string, part string) bool {
	return slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, part) })
}

func accountNamed(t *testing.T, fc *FileConfig, name string) cfg_acc.AccountConfig {
	t.Helper()
	for _, acc := range *fc.Accounts {
		if acc.Name == name {
			return acc
		}
	}
	t.Fatalf("no account %q after the pull", name)
	return cfg_acc.AccountConfig{}
}

func TestPullConfigTakesOnlyWhatIsMissing(t *testing.T) {
	local := pullFixture(t, `{
		"download_dir": "/here/cache", "editor": "vi", "spam_folder": "Spam", "limit": null,
		"my_emails": ["a@x.example"],
		"accounts": [{"name": "work", "type": "jmap", "username": "u",
			"whitelist": ["w1"], "rules": [{"sender": "boss@x.example", "label": "Boss"}]}]}`)
	remote := pullFixture(t, `{
		"download_dir": "/there/cache", "editor": "emacs", "spam_folder": "Junk", "limit": 50,
		"my_emails": ["b@x.example", "a@x.example"], "mutt_aliases": "~/.mutt/aliases",
		"accounts": [{"name": "work", "type": "jmap", "username": "u", "spam_folder": "Junk",
			"read_only": true, "calendar_manager": true,
			"whitelist": ["w2"], "blacklist": ["b1"],
			"rules": [{"sender": "BOSS@x.example", "label": "Elsewhere"}, {"subject": "[list]", "label": "Lists"}]}]}`)

	rep, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	if local.DownloadDir != "/here/cache" || local.Editor != "vi" {
		t.Errorf("a setting of this machine was taken: download_dir %q, editor %q", local.DownloadDir, local.Editor)
	}
	if local.SpamFolder != "Spam" || !hasLine(rep.Kept, `spam_folder: here "Spam", there "Junk"`) {
		t.Errorf("a setting both have: spam_folder %q, kept %v", local.SpamFolder, rep.Kept)
	}
	if local.Limit == nil || *local.Limit != 50 || local.MuttAliases != "~/.mutt/aliases" {
		t.Errorf("unset settings were not taken: limit %v, mutt_aliases %q", local.Limit, local.MuttAliases)
	}
	if !slices.Equal(local.MyEmails, []string{"a@x.example", "b@x.example"}) {
		t.Errorf("my_emails = %v, want the union", local.MyEmails)
	}
	work := accountNamed(t, local, "work")
	if work.SpamFolder != "Junk" || !slices.Equal(work.Whitelist, []string{"w1", "w2"}) || !slices.Equal(work.Blacklist, []string{"b1"}) {
		t.Errorf("account work: %+v", work)
	}
	if work.ReadOnly || work.CalendarManager {
		t.Errorf("an omitted bool was read as missing: read_only %v, calendar_manager %v", work.ReadOnly, work.CalendarManager)
	}
	wantRules := []cfg_acc.Rule{{Sender: "boss@x.example", Label: "Boss"}, {Subject: "[list]", Label: "Lists"}}
	if !slices.Equal(work.Rules, wantRules) {
		t.Errorf("rules = %+v, want %+v", work.Rules, wantRules)
	}
	if !hasLine(rep.Kept, "accounts.work.rules") {
		t.Errorf("a rule that files elsewhere there was not reported: %v", rep.Kept)
	}

	again, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Added) != 0 {
		t.Errorf("a second pull added %v", again.Added)
	}
}

func TestPullConfigAccounts(t *testing.T) {
	local := pullFixture(t, `{"accounts": [
		{"name": "work", "type": "jmap", "display_name": "Job", "aliases": ["w"]}]}`)
	remote := pullFixture(t, `{"default_account": "home", "default_send_account": "gone",
		"accounts": [
		{"name": "work", "type": "jmap", "aliases": ["w", "office"]},
		{"name": "home", "type": "gmail", "aliases": ["w", "h", "job"], "whitelist": ["x"]},
		{"name": "job", "type": "jmap"},
		{"name": "other", "type": "jmap", "display_name": "Work"},
		{"name": "box", "type": "mbox", "path": "/there/mbox"},
		{"name": "default", "type": "jmap"}]}`)

	rep, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, acc := range *local.Accounts {
		names = append(names, acc.Name)
	}
	if !slices.Equal(names, []string{"work", "home"}) {
		t.Fatalf("accounts = %v, want work and home", names)
	}
	for _, refused := range []string{"account job", "account other", "account box", "account default"} {
		if !hasLine(rep.Kept, refused) {
			t.Errorf("%s was not reported as left out: %v", refused, rep.Kept)
		}
	}
	home := accountNamed(t, local, "home")
	if !slices.Equal(home.Aliases, []string{"h"}) || !slices.Equal(home.Whitelist, []string{"x"}) {
		t.Errorf("home = %+v: want alias h only (w is work's) and its list", home)
	}
	if work := accountNamed(t, local, "work"); !slices.Equal(work.Aliases, []string{"w", "office"}) {
		t.Errorf("work's aliases = %v: h is home's", work.Aliases)
	}
	// Unset here means the first account: a setting, which a pull keeps.
	if local.DefaultAccount != "" || home.IsDefault || !hasLine(rep.Kept, "default_account") {
		t.Errorf("default_account %q was taken by a machine that has accounts", local.DefaultAccount)
	}
	if local.DefaultSendAccount != "" || !hasLine(rep.Kept, "default_send_account") {
		t.Errorf("default_send_account was taken: %q", local.DefaultSendAccount)
	}
}

// An account the other machine names as one here is, but of another type or
// username, is another account: nothing of it is taken.
func TestPullConfigLeavesAnotherAccountOfTheSameName(t *testing.T) {
	local := pullFixture(t, `{"accounts": [{"name": "work", "type": "jmap", "username": "me@a.example"},
		{"name": "lab", "type": "jmap", "username": "me@lab.example", "account_type": ""}]}`)
	remote := pullFixture(t, `{"accounts": [
		{"name": "work", "type": "jmap", "username": "someone@b.example", "password": "theirs", "jmap_session_url": "https://b.example"},
		{"name": "lab", "type": "gmail", "password": "theirs"}]}`)
	rep, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"work", "lab"} {
		acc := accountNamed(t, local, name)
		if acc.Password != "" || acc.SessionURL != "" || acc.Type != "jmap" {
			t.Errorf("account %s took from another account: %+v", name, acc)
		}
		if !slices.Contains(rep.Mismatched, name) {
			t.Errorf("account %s is not reported as another account: %v", name, rep.Mismatched)
		}
	}
	test := pullFixture(t, `{"accounts": [{"name": "lab", "type": "jmap", "account_type": "test"}]}`)
	if _, err := PullConfig(local, test); err != nil {
		t.Fatal(err)
	}
	if accountNamed(t, local, "lab").AccountType != "" {
		t.Error("a pull made an account here a test account")
	}
}

// A machine only just set up holds what a first run writes; the other
// machine's settings replace those defaults, and its default account is
// taken.
func TestPullConfigFreshMachine(t *testing.T) {
	local := SeedFileConfig()
	remote := pullFixture(t, `{"spam_folder": "Junk", "block_political": false, "default_account": "home",
		"accounts": [{"name": "home", "type": "jmap", "username": "me@x.example"}]}`)
	rep, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	if local.SpamFolder != "Junk" || local.BlockPolitical == nil || *local.BlockPolitical {
		t.Errorf("a default stood against the other machine's setting: spam_folder %q, block_political %v; kept %v",
			local.SpamFolder, local.BlockPolitical, rep.Kept)
	}
	if local.DefaultAccount != "home" || !accountNamed(t, local, "home").IsDefault {
		t.Errorf("default_account %q", local.DefaultAccount)
	}
	if again, _ := PullConfig(local, remote); len(again.Added) != 0 {
		t.Errorf("a second pull added %v", again.Added)
	}
}

func TestPullConfigLinks(t *testing.T) {
	local := pullFixture(t, `{"accounts": [{"name": "work", "type": "jmap"}],
		"links": {"mt": {"args": ["tui"]}}}`)
	remote := pullFixture(t, `{"accounts": [{"name": "work", "type": "jmap"}],
		"links": {"mt": {"account": "work", "args": ["tui"]}, "wk": {"account": "work"},
			"gone": {"account": "nobody"}, "../x": {"args": ["tui"]}}}`)
	rep, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	links := *local.Links
	if links["mt"].Account != "" {
		t.Errorf("a link both have became the other machine's: %+v", links["mt"])
	}
	if links["wk"].Account != "work" {
		t.Errorf("a new link was not added: %+v", links)
	}
	for _, name := range []string{"gone", "../x"} {
		if _, ok := links[name]; ok || !hasLine(rep.Kept, "links."+name) {
			t.Errorf("link %q: taken %v, kept %v", name, ok, rep.Kept)
		}
	}
}

// A secret is never printed: not when a value differs, and not inside an
// object taken whole.
func TestPullConfigReportHidesSecrets(t *testing.T) {
	const marker = "SECRET-MARKER"
	local := pullFixture(t, `{"password": "mine", "accounts": [{"name": "work", "type": "jmap", "password": "mine"}]}`)
	remote := pullFixture(t, `{"password": "`+marker+`", "llm": {"api_key": "`+marker+`", "model": "m"},
		"accounts": [{"name": "work", "type": "jmap", "password": "`+marker+`"},
			{"name": "home", "type": "jmap", "password": "`+marker+`"}]}`)
	rep, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(append(rep.Added, rep.Kept...), "\n")
	if strings.Contains(all, marker) {
		t.Errorf("the report shows a secret:\n%s", all)
	}
	if local.LLM == nil || local.LLM.APIKey != marker || local.Password != "mine" {
		t.Errorf("llm %+v, password %q: want the missing llm taken and the password kept", local.LLM, local.Password)
	}
}

// A pulled configuration saves and loads as what was pulled, keeping a key
// this build does not know.
func TestPullConfigSavesAndLoads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"download_dir": "/here", "future_key": 7, "links": {},
		"accounts": [{"name": "work", "type": "jmap"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	local, err := LoadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	remote := pullFixture(t, `{"accounts": [{"name": "home", "type": "jmap", "blacklist": ["spam@x.example"]}],
		"links": {"hm": {"account": "home"}}}`)
	if _, err = PullConfig(local, remote); err != nil {
		t.Fatal(err)
	}
	if err = SaveConfigFile(path, local); err != nil {
		t.Fatal(err)
	}
	back, err := LoadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	home := accountNamed(t, back, "home")
	if !slices.Equal(home.Blacklist, []string{"spam@x.example"}) || (*back.Links)["hm"].Account != "home" || back.DownloadDir != "/here" {
		t.Errorf("after save and load: home %+v, links %v, download_dir %q", home, *back.Links, back.DownloadDir)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "future_key") {
		t.Errorf("a key this build does not know was dropped:\n%s", data)
	}
}

// read_only, tui_watch, machines and this_machine are this machine's own: a
// machine that runs the watcher, is kept read-only or lists the machines does
// not make another one do the same.
func TestPullConfigLeavesThisMachinesChoices(t *testing.T) {
	local := pullFixture(t, `{"accounts": []}`)
	remote := pullFixture(t, `{"read_only": true, "tui_watch": false,
		"machines": {"tvalis": {"ssh": "tvalis"}}, "this_machine": "tvalis", "accounts": []}`)

	rep, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	if local.ReadOnly != nil || local.TuiWatch != nil {
		t.Errorf("pulled read_only %v, tui_watch %v; want neither", local.ReadOnly, local.TuiWatch)
	}
	if len(local.Machines) != 0 || local.ThisMachine != "" {
		t.Errorf("pulled machines %v, this_machine %q; want neither", local.Machines, local.ThisMachine)
	}
	for _, key := range []string{"read_only", "tui_watch", "machines", "this_machine"} {
		if hasLine(rep.Added, key) {
			t.Errorf("report %q lists a machine-local key %s", rep.Added, key)
		}
	}
}
