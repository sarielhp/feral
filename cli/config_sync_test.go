package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
)

const syncSecret = "SYNC-E2E-SECRET-5d1"

// syncHost is one machine in the end-to-end sync: its configuration
// directory and its clone of the shared repository, under one temporary
// home -- git, run plainly, stands in for sync_all.
type syncHost struct {
	t         *testing.T
	configDir string
	clone     string
	out       *bytes.Buffer
	session   *Session
}

// gitEnv isolates git from the user's configuration: no global or system
// file, no signing, an author on a reserved domain.
func gitEnv(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "Sync Test")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "sync@feral.example")
	}
	t.Cleanup(func() {
		flagSyncInit, flagSyncTake = "", ""
		cfg_g.ForbidConfigWrites(false)
	})
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func newSyncHost(t *testing.T, name, bare, config string) *syncHost {
	t.Helper()
	h := &syncHost{t: t, configDir: t.TempDir(), clone: filepath.Join(os.Getenv("HOME"), "sync-"+name), out: &bytes.Buffer{}}
	writeTree(t, h.configDir, map[string]string{"config.json": config})
	git(t, os.Getenv("HOME"), "clone", "-q", bare, h.clone)
	h.session = &Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: h.configDir}}, Out: h.out, Err: h.out}
	return h
}

// sync pulls, runs `config sync`, and pushes what it exported.
func (h *syncHost) sync(init bool, take string, paths ...string) string {
	h.t.Helper()
	if _, err := os.Stat(filepath.Join(h.clone, "config.json")); err == nil {
		git(h.t, h.clone, "pull", "-q", "--rebase", "origin", "main")
	}
	h.out.Reset()
	flagSyncInit, flagSyncTake = "", take
	if init {
		flagSyncInit = h.clone
	}
	if err := runConfigSync(h.session, nil, paths); err != nil {
		h.t.Fatalf("config sync: %v\n%s", err, h.out)
	}
	git(h.t, h.clone, "add", "-A")
	if git(h.t, h.clone, "status", "--porcelain") != "" {
		git(h.t, h.clone, "commit", "-q", "-m", "sync")
		git(h.t, h.clone, "push", "-q", "origin", "HEAD:main")
	}
	return h.out.String()
}

func (h *syncHost) config() map[string]any {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join(h.configDir, "config.json"))
	if err != nil {
		h.t.Fatal(err)
	}
	var v map[string]any
	if err = json.Unmarshal(data, &v); err != nil {
		h.t.Fatal(err)
	}
	return v
}

func (h *syncHost) set(key string, value any) {
	h.t.Helper()
	v := h.config()
	v[key] = value
	data, err := json.Marshal(v)
	if err != nil {
		h.t.Fatal(err)
	}
	writeTree(h.t, h.configDir, map[string]string{"config.json": string(data)})
}

func accountNames(v map[string]any) []string {
	list, _ := v["accounts"].([]any)
	var out []string
	for _, e := range list {
		acc, _ := e.(map[string]any)
		name, _ := acc["name"].(string)
		out = append(out, name)
	}
	return out
}

// Two machines meet through a bare repository: each one's account and
// settings reach the other, an edit travels, a conflict is reported and
// settled with --take, and no secret or machine path ever enters git.
func TestConfigSyncEndToEnd(t *testing.T) {
	gitEnv(t)
	bare := filepath.Join(t.TempDir(), "shared.git")
	git(t, filepath.Dir(bare), "init", "-q", "--bare", bare)

	a := newSyncHost(t, "a", bare, `{"format":1,"download_dir":"/a/cache","password":"`+syncSecret+`","limit":50,
		"llm":{"model":"m1","api_key":"`+syncSecret+`"},
		"machines":{"tvalis":{"ssh":"tvalis"}},"this_machine":"a",
		"accounts":[{"name":"work","type":"jmap","username":"u@example.com","password":"`+syncSecret+`"}]}`)
	writeTree(t, a.configDir, map[string]string{"contacts.json": `{"contacts":[{"id":"manual:noa@haifa.example",
		"name":"Noa","emails":["noa@haifa.example"],"aliases":["noa"],"source":"manual"}]}`})
	a.sync(true, "")
	if got := a.config()["sync_dir"]; got != "~/sync-a" {
		t.Fatalf("A's sync_dir = %v; want it home-relative", got)
	}
	if _, err := os.Stat(filepath.Join(a.clone, cfg_g.SyncAliasesFile)); err == nil {
		t.Error("config sync wrote aliases.json; contact aliases no longer travel there")
	}

	b := newSyncHost(t, "b", bare, `{"format":1,"download_dir":"/b/cache","limit":1000,
		"machines":{"laptop":{}},"this_machine":"b",
		"accounts":[{"name":"home","type":"gmail","username":"h@example.com"}]}`)
	out := b.sync(true, "")
	if !strings.Contains(out, "Account work arrived: sign in here with feral account login work") {
		t.Errorf("B's report lacks the sign-in hint:\n%s", out)
	}
	if got := accountNames(b.config()); !slices.Contains(got, "work") || !slices.Contains(got, "home") {
		t.Fatalf("B's accounts = %v; want work and home", got)
	}
	if got := b.config()["limit"]; got != float64(50) {
		t.Errorf("B's limit = %v; B held the seed's 1000, so A's 50 should arrive", got)
	}
	if book, err := contacts.LoadBook(filepath.Join(b.configDir, "contacts.json")); err != nil ||
		contacts.FindByAddress(book, "noa@haifa.example") != nil {
		t.Errorf("A's contact alias must not reach B through config sync: %v, %+v", err, book)
	}
	if _, err := os.Stat(filepath.Join(b.clone, cfg_g.SyncAliasesFile)); err == nil {
		t.Error("B's sync wrote aliases.json; contact aliases no longer travel there")
	}
	if got := b.config()["download_dir"]; got != "/b/cache" {
		t.Errorf("B's download_dir = %v; a machine path never travels", got)
	}
	if got := b.config()["this_machine"]; got != "b" {
		t.Errorf("B's this_machine = %v; A's registry must not travel", got)
	}
	if machines, _ := b.config()["machines"].(map[string]any); len(machines) != 1 || machines["laptop"] == nil {
		t.Errorf("B's machines = %v; only its own laptop must remain", machines)
	}

	a.sync(false, "")
	if got := accountNames(a.config()); !slices.Contains(got, "home") {
		t.Fatalf("A's accounts = %v; B's home should arrive", got)
	}

	a.set("limit", 60)
	a.sync(false, "")
	b.sync(false, "")
	if got := b.config()["limit"]; got != float64(60) {
		t.Fatalf("B's limit = %v; A's edit should arrive", got)
	}

	a.set("limit", 70)
	a.sync(false, "")
	b.set("limit", 80)
	if out = b.sync(false, ""); !strings.Contains(out, "limit: here 80, sync_dir 70") {
		t.Fatalf("B's report lacks the conflict:\n%s", out)
	}
	b.sync(false, "remote", "limit")
	a.sync(false, "")
	if a.config()["limit"] != float64(70) || b.config()["limit"] != float64(70) {
		t.Fatalf("limits A %v, B %v; want A's 70 on both", a.config()["limit"], b.config()["limit"])
	}

	history := git(t, a.clone, "log", "-p", "--all")
	for _, leak := range []string{syncSecret, "/a/cache", "/b/cache", "tvalis", "this_machine"} {
		if strings.Contains(history, leak) {
			t.Errorf("the shared repository's history holds %q", leak)
		}
	}
}

// --dry-run reports and changes nothing: not the live files, not sync_dir,
// not the base, not sync_dir's setting.
func TestConfigSyncDryRunWritesNothing(t *testing.T) {
	gitEnv(t)
	bare := filepath.Join(t.TempDir(), "shared.git")
	git(t, filepath.Dir(bare), "init", "-q", "--bare", bare)
	h := newSyncHost(t, "a", bare, `{"format":1,"limit":50,"accounts":[]}`)
	h.session.Config.DryRun = true
	cfg_g.ForbidConfigWrites(true)
	before := snapshot(t, h.configDir, h.clone)

	flagSyncInit = h.clone
	if err := runConfigSync(h.session, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.out.String(), "[DRY-RUN] Would sync with") || !strings.Contains(h.out.String(), "Sent to sync_dir:\n  config.json") {
		t.Errorf("report:\n%s", h.out)
	}
	if !mapsEqual(before, snapshot(t, h.configDir, h.clone)) {
		t.Fatal("--dry-run changed files")
	}
}

func TestConfigSyncRefuses(t *testing.T) {
	gitEnv(t)
	h := &syncHost{t: t, configDir: t.TempDir(), out: &bytes.Buffer{}}
	writeTree(t, h.configDir, map[string]string{"config.json": `{"format":1,"accounts":[]}`})
	h.session = &Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: h.configDir}}, Out: h.out, Err: h.out}
	for _, c := range []struct {
		name     string
		init     string
		take     string
		paths    []string
		readOnly bool
		want     string
	}{
		{name: "no sync_dir", want: "no sync_dir is set"},
		{name: "a path without --take", paths: []string{"limit"}, want: "give it with --take"},
		{name: "a side that is not one", take: "mine", want: "say local"},
		{name: "read-only", readOnly: true, want: "--read-only"},
		{name: "the configuration directory", init: h.configDir, want: "overlaps"},
	} {
		flagSyncInit, flagSyncTake = c.init, c.take
		h.session.Config.ReadOnly = c.readOnly
		if err := runConfigSync(h.session, nil, c.paths); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v; want %q", c.name, err, c.want)
		}
	}
}

// A link that arrives gets its symlink beside feral, as `config pull` makes
// it; one removed elsewhere is reported and its symlink left.
func TestConfigSyncMakesTheSymlinksOfArrivingLinks(t *testing.T) {
	gitEnv(t)
	shared, bin := t.TempDir(), t.TempDir()
	exe := filepath.Join(bin, "feral")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldPlace := symlinkPlacement
	symlinkPlacement = func(name string) (linkPlace, error) { return linkPlacementFor(exe, "", name) }
	t.Cleanup(func() { symlinkPlacement = oldPlace })
	host := func(config string) *syncHost {
		h := &syncHost{t: t, configDir: t.TempDir(), out: &bytes.Buffer{}}
		writeTree(t, h.configDir, map[string]string{"config.json": config})
		h.session = &Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: h.configDir}}, Out: h.out, Err: h.out}
		return h
	}
	run := func(h *syncHost, init bool) string {
		t.Helper()
		h.out.Reset()
		flagSyncInit, flagSyncTake = "", ""
		if init {
			flagSyncInit = shared
		}
		if err := runConfigSync(h.session, nil, nil); err != nil {
			t.Fatalf("config sync: %v\n%s", err, h.out)
		}
		return h.out.String()
	}
	a := host(`{"format":1,"links":{"mt":{"account":"work","args":["tui"]}},"accounts":[{"name":"work","type":"jmap"}]}`)
	b := host(`{"format":1,"accounts":[]}`)
	run(a, true)
	link := filepath.Join(bin, "mt")
	if out := run(b, true); !strings.Contains(out, "Made symlink "+link) {
		t.Fatalf("B's report:\n%s", out)
	}
	if target, err := os.Readlink(link); err != nil || target != "feral" {
		t.Fatalf("symlink %s -> %q, %v; want feral", link, target, err)
	}

	a.set("links", map[string]any{})
	run(a, false)
	if out := run(b, false); !strings.Contains(out, "Link mt was removed elsewhere") {
		t.Fatalf("B's report:\n%s", out)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("the symlink of a link removed elsewhere was deleted: %v", err)
	}
}
