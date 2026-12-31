package cfg_g

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/fileformat"
)

// The screener setting rides in account.json; the approved senders ride
// in approved_senders.json, an object carrying its format, in the same
// canonical layout as every shared file.
func TestScreenerAndApprovedSendersRoundTrip(t *testing.T) {
	ForbidConfigWrites(false)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	writeTestFile(t, configPath, `{"accounts": [{"name": "work", "type": "jmap"}]}`)
	writeTestFile(t, filepath.Join(AccountDir(dir, "work"), "account.json"),
		`{"format":1,"name":"work","type":"jmap","screener":true}`)
	approvedPath := filepath.Join(AccountDir(dir, "work"), ApprovedSendersFile)
	writeTestFile(t, approvedPath, `{"approved_senders":["b@x.example","a@x.example"],"format":1}`)

	loadAndSave(t, configPath)

	fc, err := LoadConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	acc := (*fc.Accounts)[0]
	if !acc.Screener {
		t.Error("the screener setting did not load")
	}
	if !slices.Equal(acc.ApprovedSenders, []string{"a@x.example", "b@x.example"}) {
		t.Errorf("approved senders = %v", acc.ApprovedSenders)
	}
	accountJSON, err := os.ReadFile(filepath.Join(AccountDir(dir, "work"), "account.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(accountJSON), `"screener": true`) {
		t.Errorf("account.json lacks the screener setting:\n%s", accountJSON)
	}
	if strings.Contains(string(accountJSON), "approved_senders") {
		t.Errorf("account.json holds the approved senders, which have their own file:\n%s", accountJSON)
	}
	approved, err := os.ReadFile(approvedPath)
	if err != nil {
		t.Fatal(err)
	}
	wantApproved := "{\n  \"approved_senders\": [\n    \"a@x.example\",\n    \"b@x.example\"\n  ],\n  \"format\": 1\n}\n"
	if string(approved) != wantApproved {
		t.Errorf("approved_senders.json =\n%s\nwant:\n%s", approved, wantApproved)
	}

	first := sharedFileBytes(t, dir)
	loadAndSave(t, configPath)
	assertSameFiles(t, "a second load and save", first, sharedFileBytes(t, dir))
}

// A damaged approved-senders file stops the config load, as a damaged
// white list does: loading it as empty and saving back would lose it.
func TestLoadRefusesDamagedApprovedSenders(t *testing.T) {
	cases := map[string]string{
		"damaged":    `{"format":1,"approved_senders":[`,
		"newer":      `{"format":99,"approved_senders":[]}`,
		"bare array": `["a@x.example"]`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			configPath := filepath.Join(dir, "config.json")
			writeTestFile(t, configPath, `{"accounts": [{"name": "work", "type": "jmap"}]}`)
			writeTestFile(t, filepath.Join(AccountDir(dir, "work"), "account.json"),
				`{"format":1,"name":"work","type":"jmap"}`)
			writeTestFile(t, filepath.Join(AccountDir(dir, "work"), ApprovedSendersFile), content)

			if _, err := LoadConfigFile(configPath); err == nil {
				t.Fatalf("a %s approved_senders.json loaded", name)
			} else if name == "newer" {
				var tooNew *fileformat.TooNewError
				if !errors.As(err, &tooNew) {
					t.Errorf("a newer approved_senders.json = %v, want a TooNewError", err)
				}
			}
		})
	}
}

// A pull takes a screener setting this machine lacks and unions the
// approved senders, and takes neither from another account of the name.
func TestPullConfigScreenerAndApprovedSenders(t *testing.T) {
	local := pullFixture(t, `{"accounts": [{"name": "work", "type": "jmap", "username": "u@x.example",
		"approved_senders": ["a@x.example"]}]}`)
	remote := pullFixture(t, `{"accounts": [{"name": "work", "type": "jmap", "username": "u@x.example",
		"screener": true, "approved_senders": ["b@x.example", "a@x.example"]}]}`)

	rep, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	work := accountNamed(t, local, "work")
	if !work.Screener {
		t.Errorf("the screener setting was not taken: %+v, %v", work, rep.Added)
	}
	if !slices.Equal(work.ApprovedSenders, []string{"a@x.example", "b@x.example"}) {
		t.Errorf("approved senders = %v, want the union", work.ApprovedSenders)
	}
	if again, pullErr := PullConfig(local, remote); pullErr != nil || len(again.Added) != 0 {
		t.Errorf("a second pull added %v, %v", again.Added, pullErr)
	}

	other := pullFixture(t, `{"accounts": [{"name": "work", "type": "gmail",
		"screener": true, "approved_senders": ["theirs@x.example"]}]}`)
	local2 := pullFixture(t, `{"accounts": [{"name": "work", "type": "jmap", "username": "u@x.example",
		"approved_senders": ["mine@x.example"]}]}`)
	rep, err = PullConfig(local2, other)
	if err != nil {
		t.Fatal(err)
	}
	work = accountNamed(t, local2, "work")
	if work.Screener || !slices.Equal(work.ApprovedSenders, []string{"mine@x.example"}) {
		t.Errorf("took from another account of the name: %+v, mismatched %v", work, rep.Mismatched)
	}
}

// The screener setting travels as a value and the approved senders as a
// set: both sides adding a sender merges, and turning the setting off on
// one side is a deletion that travels, which a pull cannot do.
func TestSyncScreenerAndApprovedSendersTravel(t *testing.T) {
	syncDir := t.TempDir()
	a := newSyncMachine(t, `{"format":1,"accounts":[{"name":"work","type":"jmap"}]}`,
		map[string]string{"work": `{"format":1,"name":"work","type":"jmap","username":"work@example.org","screener":true}`})
	a.put("accounts/work/"+ApprovedSendersFile, `{"format":1,"approved_senders":["shared@x.example"]}`)
	a.sync(syncDir, SyncOptions{})

	b := newSyncMachine(t, `{"format":1,"download_dir":"/b/cache","accounts":[]}`, nil)
	rep := b.sync(syncDir, SyncOptions{})
	if got := b.doc("accounts/work/account.json")["screener"]; got != true {
		t.Errorf("B's screener = %v, want true (imported %v)", got, rep.Imported)
	}
	if got := b.doc("accounts/work/" + ApprovedSendersFile)["approved_senders"]; !slices.Equal(toStrings(got),
		[]string{"shared@x.example"}) {
		t.Errorf("B's approved senders = %v", got)
	}

	a.put("accounts/work/"+ApprovedSendersFile, `{"format":1,"approved_senders":["shared@x.example","from-a@x.example"]}`)
	b.put("accounts/work/"+ApprovedSendersFile, `{"format":1,"approved_senders":["shared@x.example","from-b@x.example"]}`)
	a.sync(syncDir, SyncOptions{})
	rep = b.sync(syncDir, SyncOptions{})
	if len(rep.Conflicts) != 0 {
		t.Fatalf("approved senders conflicted: %v", rep.Conflicts)
	}
	wantApproved := []string{"from-a@x.example", "from-b@x.example", "shared@x.example"}
	if got := b.doc("accounts/work/" + ApprovedSendersFile)["approved_senders"]; !slices.Equal(toStrings(got), wantApproved) {
		t.Errorf("B's approved senders after the merge = %v, want %v", got, wantApproved)
	}

	b.edit("accounts/work/account.json", func(v map[string]any) { delete(v, "screener") })
	b.sync(syncDir, SyncOptions{})
	a.sync(syncDir, SyncOptions{})
	if got := a.doc("accounts/work/account.json")["screener"]; got != nil {
		t.Errorf("A's screener = %v, want it removed by the sync", got)
	}
}
