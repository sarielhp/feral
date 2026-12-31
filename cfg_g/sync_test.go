package cfg_g

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const syncMarker = "SYNC-SECRET-91c2"

// syncMachine is one machine's configuration directory.
type syncMachine struct {
	t   *testing.T
	dir string
}

func newSyncMachine(t *testing.T, config string, accounts map[string]string) syncMachine {
	t.Helper()
	m := syncMachine{t: t, dir: t.TempDir()}
	m.put("config.json", config)
	for name, account := range accounts {
		m.put("accounts/"+name+"/account.json", account)
	}
	return m
}

func (m syncMachine) put(rel, content string) {
	m.t.Helper()
	p := filepath.Join(m.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		m.t.Fatal(err)
	}
}

// doc is a live file, decoded; nil when it is not there.
func (m syncMachine) doc(rel string) map[string]any {
	m.t.Helper()
	return readDoc(m.t, filepath.Join(m.dir, filepath.FromSlash(rel)))
}

func readDoc(t *testing.T, p string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err = json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return v
}

// edit changes one live file through a function of its document.
func (m syncMachine) edit(rel string, change func(map[string]any)) {
	m.t.Helper()
	v := m.doc(rel)
	change(v)
	data, err := json.Marshal(v)
	if err != nil {
		m.t.Fatal(err)
	}
	m.put(rel, string(data))
}

func (m syncMachine) sync(syncDir string, opts SyncOptions) SyncReport {
	m.t.Helper()
	rep, err := SyncConfig(m.dir, syncDir, opts)
	if err != nil {
		m.t.Fatalf("SyncConfig: %v", err)
	}
	return rep
}

func accountsOf(doc map[string]any) []string {
	list, _ := doc["accounts"].([]any)
	var out []string
	for _, e := range list {
		out = append(out, entryName(e))
	}
	return out
}

const machineA = `{"format":1,"download_dir":"/a/cache","editor":"vim","password":"` + syncMarker + `",
	"limit":50,"my_emails":["me@example.com"],"llm":{"model":"m1","api_key":"` + syncMarker + `"},
	"machines":{"tvalis":{"ssh":"tvalis"}},"this_machine":"a",
	"accounts":[{"name":"work","type":"jmap","username":"u@example.com","password":"` + syncMarker + `"},
		{"name":"box","type":"mbox","path":"/a/mail.mbox"}]}`

const workAccount = `{"format":1,"name":"work","type":"jmap","username":"u@example.com","password":"` + syncMarker + `",
	"spam_folder":"Junk","read_only":true,"blacklist":["spam1@example.com","spam2@example.com"]}`

// twoMachines are machine A, exported first, and machine B, empty but for
// its own paths, synced from it.
func twoMachines(t *testing.T) (a, b syncMachine, syncDir string) {
	t.Helper()
	syncDir = t.TempDir()
	a = newSyncMachine(t, machineA, map[string]string{"work": workAccount})
	a.sync(syncDir, SyncOptions{})
	b = newSyncMachine(t, `{"format":1,"download_dir":"/b/cache","editor":"emacs","accounts":[]}`, nil)
	b.sync(syncDir, SyncOptions{})
	return a, b, syncDir
}

func TestSync_FirstExportCarriesNoSecretOrMachineKey(t *testing.T) {
	syncDir := t.TempDir()
	a := newSyncMachine(t, machineA, map[string]string{"work": workAccount})
	before, _ := os.ReadFile(filepath.Join(a.dir, "config.json"))
	rep := a.sync(syncDir, SyncOptions{})

	if len(rep.Imported) != 0 || len(rep.Conflicts) != 0 {
		t.Errorf("first export imported %v, conflicts %v", rep.Imported, rep.Conflicts)
	}
	if after, _ := os.ReadFile(filepath.Join(a.dir, "config.json")); string(after) != string(before) {
		t.Errorf("the first export rewrote the live config.json")
	}
	_ = filepath.WalkDir(syncDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, _ := os.ReadFile(p)
		for _, banned := range []string{syncMarker, "/a/cache", "vim", "read_only", "mail.mbox", `"box"`,
			"tvalis", "this_machine"} {
			if strings.Contains(string(data), banned) {
				t.Errorf("%s holds %q", p, banned)
			}
		}
		return nil
	})
	if got := readDoc(t, filepath.Join(syncDir, "accounts/work/account.json")); got["spam_folder"] != "Junk" {
		t.Errorf("exported account = %v", got)
	}
	if data, _ := os.ReadFile(filepath.Join(syncDir, SyncFormatFile)); string(data) != string(SyncFormatBytes()) {
		t.Errorf("format file = %q", data)
	}
	if readDoc(t, filepath.Join(a.dir, SyncBaseDir, "config.json")) == nil {
		t.Error("no base written")
	}
}

func TestSync_AnotherMachineTakesTheSharedStateAndKeepsItsOwn(t *testing.T) {
	_, b, _ := twoMachines(t)

	top := b.doc("config.json")
	if top["download_dir"] != "/b/cache" || top["editor"] != "emacs" {
		t.Errorf("machine B's own settings changed: %v", top)
	}
	if top["machines"] != nil || top["this_machine"] != nil {
		t.Errorf("machine A's registry travelled to B: %v", top)
	}
	if top["limit"] != float64(50) || !slices.Equal(accountsOf(top), []string{"work"}) {
		t.Errorf("machine B config = %v; want limit 50 and account work, no mbox account", top)
	}
	acc := b.doc("accounts/work/account.json")
	if acc["spam_folder"] != "Junk" || acc["read_only"] != nil || acc["password"] != nil {
		t.Errorf("machine B's work account = %v; want the spam folder, no read_only, no password", acc)
	}
}

// Every row of the §3 table: one side changed, the other, both in different
// places -- and a deletion travels, which config pull cannot do.
func TestSync_ChangesAndDeletionsTravelBothWays(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	a.edit("accounts/work/account.json", func(v map[string]any) {
		v["blacklist"] = []any{"spam1@example.com"} // spam2 removed on A
	})
	b.edit("config.json", func(v map[string]any) { v["limit"] = 80 })

	if rep := a.sync(syncDir, SyncOptions{}); len(rep.Exported) == 0 {
		t.Fatalf("A exported nothing: %+v", rep)
	}
	rep := b.sync(syncDir, SyncOptions{})
	if len(rep.Conflicts) != 0 {
		t.Fatalf("conflicts %v", rep.Conflicts)
	}
	if got := b.doc("accounts/work/account.json")["blacklist"]; !slices.Equal(toStrings(got), []string{"spam1@example.com"}) {
		t.Errorf("B's blacklist = %v; the removal of spam2 did not travel", got)
	}
	a.sync(syncDir, SyncOptions{})
	if got := a.doc("config.json")["limit"]; got != float64(80) {
		t.Errorf("A's limit = %v; B's edit did not travel", got)
	}
	if got := a.doc("config.json")["password"]; got != syncMarker {
		t.Errorf("A's own password was touched: %v", got)
	}
}

func toStrings(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, e := range list {
		s, _ := e.(string)
		out = append(out, s)
	}
	return out
}

// A setting both machines changed differently stays open on both sides,
// sync after sync, until one side is taken.
func TestSync_ConflictStaysOpenUntilTaken(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	a.edit("config.json", func(v map[string]any) { v["limit"] = 60 })
	a.sync(syncDir, SyncOptions{})
	b.edit("config.json", func(v map[string]any) { v["limit"] = 70 })

	for range 2 {
		rep := b.sync(syncDir, SyncOptions{})
		if len(rep.Conflicts) != 1 || rep.Conflicts[0].Path != "limit" || rep.Conflicts[0].Local != "70" || rep.Conflicts[0].Remote != "60" {
			t.Fatalf("conflicts = %+v; want limit, here 70, there 60", rep.Conflicts)
		}
		if got := b.doc("config.json")["limit"]; got != float64(70) {
			t.Fatalf("B's limit = %v; a conflict must keep this machine's value", got)
		}
	}
	local := SyncLocal
	if rep := b.sync(syncDir, SyncOptions{Take: map[string]SyncSide{"limit": local}}); len(rep.Conflicts) != 0 {
		t.Fatalf("taking limit left conflicts %v", rep.Conflicts)
	}
	if rep := a.sync(syncDir, SyncOptions{}); len(rep.Conflicts) != 0 {
		t.Fatalf("A still conflicts: %v", rep.Conflicts)
	}
	if got := a.doc("config.json")["limit"]; got != float64(70) {
		t.Errorf("A's limit = %v; want B's 70, taken", got)
	}
}

func TestSync_AccountRemovedElsewhereLeavesConfigOnly(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	a.edit("config.json", func(v map[string]any) {
		v["accounts"] = []any{map[string]any{"name": "box", "type": "mbox", "path": "/a/mail.mbox"}}
	})
	a.sync(syncDir, SyncOptions{})
	if _, err := os.Stat(filepath.Join(syncDir, "accounts/work/account.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the removed account's files are still exported: %v", err)
	}

	rep := b.sync(syncDir, SyncOptions{})
	if !slices.Equal(rep.RemovedAccounts, []string{"work"}) {
		t.Errorf("RemovedAccounts = %v", rep.RemovedAccounts)
	}
	if got := accountsOf(b.doc("config.json")); len(got) != 0 {
		t.Errorf("B's accounts = %v", got)
	}
	if b.doc("accounts/work/account.json") == nil {
		t.Error("B's settings directory for work was deleted; it must stay")
	}
	if got := accountsOf(a.doc("config.json")); !slices.Equal(got, []string{"box"}) {
		t.Errorf("A's mbox account went: %v", got)
	}
}

// An account this machine cannot take is skipped, reported every time, and
// never read as removed here -- which would delete it from sync_dir.
func TestSync_AccountThisMachineCannotTakeIsNeverDeleted(t *testing.T) {
	syncDir := t.TempDir()
	a := newSyncMachine(t, `{"format":1,"accounts":[{"name":"box","type":"jmap","username":"x"}]}`, nil)
	a.sync(syncDir, SyncOptions{})
	b := newSyncMachine(t, `{"format":1,"accounts":[{"name":"box","type":"mbox","path":"/b/x.mbox"}]}`, nil)

	for range 2 {
		rep := b.sync(syncDir, SyncOptions{})
		if len(rep.Skipped) != 1 || !strings.Contains(rep.Skipped[0], "box") {
			t.Fatalf("Skipped = %v", rep.Skipped)
		}
	}
	if got := accountsOf(readDoc(t, filepath.Join(syncDir, "config.json"))); !slices.Equal(got, []string{"box"}) {
		t.Errorf("sync_dir's accounts = %v; the account B could not take was removed", got)
	}
	if acc := b.doc("config.json")["accounts"].([]any)[0].(map[string]any); acc["type"] != "mbox" {
		t.Errorf("B's mbox account was replaced: %v", acc)
	}
}

func TestSync_DryRunWritesNothing(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	a.edit("config.json", func(v map[string]any) { v["limit"] = 90 })
	a.sync(syncDir, SyncOptions{})
	before, _ := os.ReadFile(filepath.Join(b.dir, "config.json"))
	base, _ := os.ReadFile(filepath.Join(b.dir, SyncBaseDir, "config.json"))

	ForbidConfigWrites(true)
	t.Cleanup(func() { ForbidConfigWrites(false) })
	rep := b.sync(syncDir, SyncOptions{})
	if !slices.Contains(rep.Imported, "limit") {
		t.Errorf("dry run reports %v; want limit imported", rep.Imported)
	}
	if after, _ := os.ReadFile(filepath.Join(b.dir, "config.json")); string(after) != string(before) {
		t.Error("--dry-run changed the live config")
	}
	if after, _ := os.ReadFile(filepath.Join(b.dir, SyncBaseDir, "config.json")); string(after) != string(base) {
		t.Error("--dry-run changed the base")
	}
}

func TestSync_RefusesANewerExportAndAnUnfinishedRename(t *testing.T) {
	syncDir := t.TempDir()
	a := newSyncMachine(t, machineA, nil)
	if err := os.WriteFile(filepath.Join(syncDir, SyncFormatFile), []byte("99\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var tooNew *SyncFormatTooNewError
	if _, err := SyncConfig(a.dir, syncDir, SyncOptions{}); !errors.As(err, &tooNew) {
		t.Errorf("newer export: err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(syncDir, "config.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a newer export was written over")
	}

	a.put(RenameMarkerFile, "{}")
	if _, err := SyncConfig(a.dir, t.TempDir(), SyncOptions{}); err == nil || !strings.Contains(err.Error(), "rename") {
		t.Errorf("unfinished rename: err = %v", err)
	}
}

// A set both machines changed merges element by element, and a setting
// removed on one machine is removed on the other, not kept as unknown.
func TestSync_SetsMergeAndRemovedSettingsGo(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	a.edit("accounts/work/account.json", func(v map[string]any) {
		v["blacklist"] = []any{"spam1@example.com"} // spam2 removed on A
		delete(v, "spam_folder")
	})
	a.sync(syncDir, SyncOptions{})
	b.edit("accounts/work/account.json", func(v map[string]any) {
		v["blacklist"] = []any{"spam1@example.com", "spam2@example.com", "spam3@example.com"} // spam3 added on B
	})

	if rep := b.sync(syncDir, SyncOptions{}); len(rep.Conflicts) != 0 {
		t.Fatalf("conflicts %v", rep.Conflicts)
	}
	acc := b.doc("accounts/work/account.json")
	if got := toStrings(acc["blacklist"]); !slices.Equal(got, []string{"spam1@example.com", "spam3@example.com"}) {
		t.Errorf("B's blacklist = %v; want spam1 and spam3", got)
	}
	if _, ok := acc["spam_folder"]; ok {
		t.Errorf("B kept spam_folder, removed on A: %v", acc)
	}
}

// savedMachine is a configuration directory written by SaveConfigFile, as
// feral writes one: each account's rules and lists in files of their own.
func savedMachine(t *testing.T, body string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := SaveConfigFile(filepath.Join(dir, "config.json"), pullFixture(t, body)); err != nil {
		t.Fatal(err)
	}
	return dir
}

func loadSaveSync(t *testing.T, dir, syncDir string) SyncReport {
	t.Helper()
	configPath := filepath.Join(dir, "config.json")
	fc, err := LoadConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = SaveConfigFile(configPath, fc); err != nil {
		t.Fatal(err)
	}
	rep, err := SyncConfig(dir, syncDir, SyncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// Through the real saver and loader: an account's rules, whitelist and
// blacklist files arrive, load, and a load and save afterwards is no change
// to export; rules edited on both machines are one conflict, the whole file.
func TestSync_RealFilesRoundTrip(t *testing.T) {
	syncDir := t.TempDir()
	a := savedMachine(t, `{"download_dir":"/a/cache","limit":40,"accounts":[{"name":"work","type":"gmail",
		"username":"u@example.com","password":"`+syncMarker+`","whitelist":["friend@example.com"],
		"blacklist":["spam@example.com"],"rules":[{"sender":"boss@example.com","label":"Boss","exported":false}]}]}`)
	b := savedMachine(t, `{"download_dir":"/b/cache","accounts":[]}`)
	for _, dir := range []string{a, b} {
		if _, err := SyncConfig(dir, syncDir, SyncOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	fc, err := LoadConfigFile(filepath.Join(b, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	work := accountNamed(t, fc, "work")
	if len(work.Rules) != 1 || work.Rules[0].Label != "Boss" || !slices.Equal(work.Whitelist, []string{"friend@example.com"}) ||
		!slices.Equal(work.Blacklist, []string{"spam@example.com"}) || work.Password != "" {
		t.Errorf("B loaded work = %+v", work)
	}
	for _, dir := range []string{b, a, b} {
		if rep := loadSaveSync(t, dir, syncDir); len(rep.Imported)+len(rep.Exported)+len(rep.Conflicts) != 0 {
			t.Fatalf("a load and save in %s synced %+v", dir, rep)
		}
	}

	setRules := func(dir, label string) {
		configPath := filepath.Join(dir, "config.json")
		fc, loadErr := LoadConfigFile(configPath)
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		(*fc.Accounts)[0].Rules[0].Label = label
		if loadErr = SaveConfigFile(configPath, fc); loadErr != nil {
			t.Fatal(loadErr)
		}
	}
	setRules(a, "Chief")
	loadSaveSync(t, a, syncDir)
	setRules(b, "Manager")
	rep := loadSaveSync(t, b, syncDir)
	if len(rep.Conflicts) != 1 || rep.Conflicts[0].Path != "accounts/work/rules.json" {
		t.Errorf("conflicts = %+v; want the rules file, whole", rep.Conflicts)
	}
}

// After a sync, a side that holds no configuration at all is refused, not
// read as every setting deleted -- in either direction.
func TestSync_RefusesAMissingSide(t *testing.T) {
	_, b, syncDir := twoMachines(t)
	before, _ := os.ReadFile(filepath.Join(b.dir, "config.json"))
	if _, err := SyncConfig(b.dir, t.TempDir(), SyncOptions{}); err == nil {
		t.Error("an empty sync_dir was synced into a machine that synced before")
	}
	if after, _ := os.ReadFile(filepath.Join(b.dir, "config.json")); string(after) != string(before) {
		t.Error("the refused sync changed the live config")
	}

	exported, _ := os.ReadFile(filepath.Join(syncDir, "config.json"))
	if err := os.Remove(filepath.Join(b.dir, "config.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncConfig(b.dir, syncDir, SyncOptions{}); err == nil {
		t.Error("a missing live config.json was synced")
	}
	if after, _ := os.ReadFile(filepath.Join(syncDir, "config.json")); string(after) != string(exported) {
		t.Error("the refused sync changed sync_dir")
	}
}
