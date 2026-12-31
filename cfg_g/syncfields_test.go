package cfg_g

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
)

// jsonKeys are the JSON names of t's fields, "-" left out.
func jsonKeys(t reflect.Type) []string {
	var out []string
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		out = append(out, name)
	}
	return out
}

// Every key of the shared files has a policy, and the table names no key
// the structs lack: a new field is never exported, or kept back, by default.
func TestSyncFieldsCoverEveryKey(t *testing.T) {
	tables := []struct {
		name  string
		typ   reflect.Type
		table map[string]syncPolicy
	}{
		{"FileConfig", reflect.TypeFor[FileConfig](), configFields},
		{"LLMConfig", reflect.TypeFor[LLMConfig](), llmFields},
		{"AccountConfig", reflect.TypeFor[cfg_acc.AccountConfig](), accountFields},
	}
	for _, tc := range tables {
		keys := jsonKeys(tc.typ)
		for _, k := range keys {
			if _, ok := tc.table[k]; !ok {
				t.Errorf("%s.%s has no sync policy: add it to the field table in syncfields.go", tc.name, k)
			}
		}
		for k := range tc.table {
			if !slices.Contains(keys, k) {
				t.Errorf("the field table names %s.%s, which %s does not have", tc.name, k, tc.name)
			}
		}
	}
}

// exportedAtFormat pins what each export format carries. A change to what is
// exported -- a key added, or one that stops or starts travelling -- raises
// SyncFormat and adds its list here: an older build importing a newer export
// would drop what it does not know and export the loss back.
// sendAsKeys are the keys format 6 exports: format 5's, plus each
// account's send_as list.
var sendAsKeys = func() []string {
	out := slices.Clone(screenerKeys)
	at := slices.Index(out, "accounts[].spam_folder")
	return slices.Insert(out, at, "accounts[].send_as")
}()

// listViewKeys are the keys format 7 exports: format 6's, plus the user
// list views.
var listViewKeys = func() []string {
	out := slices.Clone(sendAsKeys)
	at := slices.Index(out, "links")
	return slices.Insert(out, at+1, "list_views")
}()

// noAliasKeys are the keys format 8 exports: format 7's, without the contact
// aliases, which now travel in the contacts book's stamp table.
var noAliasKeys = slices.DeleteFunc(slices.Clone(listViewKeys), func(k string) bool {
	return k == SyncAliasesFile
})

// screenerKeys are the keys format 4 exports, and format 5 too: format
// 5 changed what a rule holds, not which keys travel.
var screenerKeys = []string{
	"accounts", "accounts[].aliases", "accounts[].approved_senders", "accounts[].badge",
	"accounts[].blacklist", "accounts[].display_name", "accounts[].imap_host",
	"accounts[].inbox_max_age", "accounts[].jmap_session_url", "accounts[].name",
	"accounts[].pgp_key_id", "accounts[].read_only_folders", "accounts[].received_folder",
	"accounts[].rules", "accounts[].save_sent_copy", "accounts[].screener",
	"accounts[].spam_folder", "accounts[].spam_learn", "accounts[].type",
	"accounts[].unspam_learn", "accounts[].user_email", "accounts[].user_name",
	"accounts[].username", "accounts[].whitelist",
	"accounts[]/signature.txt", "aliases.json",
	"allowed_languages", "auto_unsubscribe", "block_political", "default_send_account",
	"detach_unread", "github_url", "imap_host", "limit", "links", "llm",
	"llm.auto_subject", "llm.auto_summary", "llm.endpoint", "llm.max_tokens",
	"llm.model", "llm.reasoning_effort", "llm.system_prompt", "llm.temperature",
	"mutt_aliases", "my_emails", "received_folder", "save_sent_copy",
	"score_threshold", "spam_folder", "spam_learn", "unspam_learn", "username",
}

var exportedAtFormat = map[int][]string{
	1: {
		"accounts", "accounts[].aliases", "accounts[].badge", "accounts[].blacklist",
		"accounts[].display_name", "accounts[].imap_host", "accounts[].inbox_max_age",
		"accounts[].jmap_session_url", "accounts[].name", "accounts[].pgp_key_id",
		"accounts[].read_only_folders", "accounts[].received_folder", "accounts[].rules",
		"accounts[].save_sent_copy", "accounts[].spam_folder", "accounts[].spam_learn",
		"accounts[].type", "accounts[].unspam_learn", "accounts[].user_email",
		"accounts[].user_name", "accounts[].username", "accounts[].whitelist",
		"allowed_languages", "auto_unsubscribe", "block_political", "default_send_account",
		"detach_unread", "github_url", "imap_host", "limit", "links", "llm",
		"llm.auto_subject", "llm.auto_summary", "llm.endpoint", "llm.max_tokens",
		"llm.model", "llm.reasoning_effort", "llm.system_prompt", "llm.temperature",
		"mutt_aliases", "my_emails", "received_folder", "save_sent_copy",
		"score_threshold", "spam_folder", "spam_learn", "unspam_learn", "username",
	},
	// 2: each account's signature, as text.
	2: {
		"accounts", "accounts[].aliases", "accounts[].badge", "accounts[].blacklist",
		"accounts[].display_name", "accounts[].imap_host", "accounts[].inbox_max_age",
		"accounts[].jmap_session_url", "accounts[].name", "accounts[].pgp_key_id",
		"accounts[].read_only_folders", "accounts[].received_folder", "accounts[].rules",
		"accounts[].save_sent_copy", "accounts[].spam_folder", "accounts[].spam_learn",
		"accounts[].type", "accounts[].unspam_learn", "accounts[].user_email",
		"accounts[].user_name", "accounts[].username", "accounts[].whitelist",
		"accounts[]/signature.txt",
		"allowed_languages", "auto_unsubscribe", "block_political", "default_send_account",
		"detach_unread", "github_url", "imap_host", "limit", "links", "llm",
		"llm.auto_subject", "llm.auto_summary", "llm.endpoint", "llm.max_tokens",
		"llm.model", "llm.reasoning_effort", "llm.system_prompt", "llm.temperature",
		"mutt_aliases", "my_emails", "received_folder", "save_sent_copy",
		"score_threshold", "spam_folder", "spam_learn", "unspam_learn", "username",
	},
	// 3: the contact aliases.
	3: {
		"accounts", "accounts[].aliases", "accounts[].badge", "accounts[].blacklist",
		"accounts[].display_name", "accounts[].imap_host", "accounts[].inbox_max_age",
		"accounts[].jmap_session_url", "accounts[].name", "accounts[].pgp_key_id",
		"accounts[].read_only_folders", "accounts[].received_folder", "accounts[].rules",
		"accounts[].save_sent_copy", "accounts[].spam_folder", "accounts[].spam_learn",
		"accounts[].type", "accounts[].unspam_learn", "accounts[].user_email",
		"accounts[].user_name", "accounts[].username", "accounts[].whitelist",
		"accounts[]/signature.txt", "aliases.json",
		"allowed_languages", "auto_unsubscribe", "block_political", "default_send_account",
		"detach_unread", "github_url", "imap_host", "limit", "links", "llm",
		"llm.auto_subject", "llm.auto_summary", "llm.endpoint", "llm.max_tokens",
		"llm.model", "llm.reasoning_effort", "llm.system_prompt", "llm.temperature",
		"mutt_aliases", "my_emails", "received_folder", "save_sent_copy",
		"score_threshold", "spam_folder", "spam_learn", "unspam_learn", "username",
	},
	// 4: the screener setting and each account's approved senders.
	4: screenerKeys,
	// 5: a rule's list criterion. The exported keys are the same -- rules
	// travel as one ordered value -- but the rule objects inside it gained
	// the `list` field, which an older build would drop and export back.
	5: screenerKeys,
	// 6: each account's verified send_as addresses.
	6: sendAsKeys,
	// 7: the user's list views, merged whole by name as links are.
	7: listViewKeys,
	// 8: contact aliases leave the export; they travel in the book's stamps.
	8: noAliasKeys,
	// 9: service addresses stay with their local credentials.
	9: slices.DeleteFunc(slices.Clone(noAliasKeys), func(k string) bool {
		return slices.Contains([]string{"imap_host", "accounts[].imap_host", "accounts[].jmap_session_url", "llm.endpoint"}, k)
	}),
}

func TestSyncFormatCoversTheExportedKeys(t *testing.T) {
	want, ok := exportedAtFormat[SyncFormat]
	if !ok {
		t.Fatalf("SyncFormat %d has no entry in exportedAtFormat", SyncFormat)
	}
	if got := exportedKeys(); !slices.Equal(got, want) {
		t.Errorf("the exported keys changed without raising SyncFormat (%d):\n got %q\nwant %q", SyncFormat, got, want)
	}
}

// A view of files with every secret set to a marker, every machine-local
// field set and a key no build knows, holds none of them.
func TestSyncView_HoldsNoSecretLocalOrUnknownKey(t *testing.T) {
	const marker = "SECRET-MARKER-7f3a"
	config := `{"format":2,"password":"` + marker + `","download_dir":"/local/dl","editor":"vim",
		"browser":"firefox","editor_args":["-n"],"save_locations":["/x"],"attachment_save_dir":"/y",
		"read_only":true,"tui_watch":false,"tui_key_hints":false,"default_account":"a","future_token":"` + marker + `",
		"machines":{"tvalis":{"ssh":"tvalis","description":"` + marker + `"}},"this_machine":"a",
		"limit":50,"my_emails":["me@example.com"],
		"llm":{"api_key":"` + marker + `","model":"m","future_secret":"` + marker + `"},
		"links":{"mt":{"account":"a","args":["tui"]}},
		"accounts":[{"name":"a","type":"jmap","password":"` + marker + `","read_only":true,
			"account_type":"test","calendar_manager":true,"spam_folder":"Junk","new_key":"` + marker + `"},
			{"name":"box","type":"mbox","path":"/home/u/mbox"}]}`
	account := `{"format":1,"name":"a","password":"` + marker + `","path":"/p","read_only":true,
		"account_type":"test","whitelist":["x@example.com"],"unknown":"` + marker + `"}`
	views := map[string]string{"config.json": config, "account.json": account}
	for name, doc := range views {
		var v any
		if err := json.Unmarshal([]byte(doc), &v); err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(syncView(name, v))
		if err != nil {
			t.Fatal(err)
		}
		text := string(out)
		for _, banned := range []string{marker, "/local/dl", "vim", "firefox", "read_only\"", "tui_watch", "tui_key_hints",
			"default_account", "account_type", "calendar_manager", "\"format\"", "/home/u/mbox", "\"box\"", "\"/p\"",
			"machines", "this_machine", "tvalis"} {
			if strings.Contains(text, banned) {
				t.Errorf("%s view holds %q: %s", name, banned, text)
			}
		}
	}
	var v any
	_ = json.Unmarshal([]byte(config), &v)
	view := syncView("config.json", v).(map[string]any)
	for _, kept := range []string{"limit", "my_emails", "links", "llm", "accounts"} {
		if _, ok := view[kept]; !ok {
			t.Errorf("config view lost %s: %v", kept, view)
		}
	}
	if accts := view["accounts"].([]any); len(accts) != 1 || accts[0].(map[string]any)["spam_folder"] != "Junk" {
		t.Errorf("accounts view = %v; want account a with its spam folder, no mbox account", accts)
	}
}
