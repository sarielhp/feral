package interactive

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/clihelp"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/outbox"
)

// home is a user's whole world for one run of the program: a private HOME, a
// PATH that holds only recording stubs, and a mail server of its own.
type home struct {
	*session
	fake       *fakeJMAP
	vars       map[string]string
	sandboxDir string
	template   []templateEntry
}

type templateEntry struct {
	rel       string
	isDir     bool
	isSymlink bool
	link      string
	data      []byte
	outbox    bool
}

func (h *home) path(parts ...string) string {
	return filepath.Join(append([]string{h.dir}, parts...)...)
}

// run runs the program with args and returns what it printed. No terminal, no
// input, and a proxy that answers nothing, so only the fake server is reached.
func (h *home) run(t *testing.T, input string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary(t), args...)
	env := cleanEnv(h.path("home"), h.dir)
	sandboxDir := h.sandboxDir
	if sandboxDir == "" {
		sandboxDir = h.path("sandbox-bin")
	}
	env[0] = "PATH=" + sandboxDir
	env = append(env, "FERAL_SANDBOX_LOG="+h.toolLog, "HTTPS_PROXY=http://127.0.0.1:1", "TERM=dumb", "EDITOR=ed", "TZ=UTC")
	cmd.Env = env
	cmd.Dir = h.path("home")
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("feral %s did not end", strings.Join(args, " "))
	}
	return string(out), err
}

// fakeBogofilter calls all mail ham, and keeps the words it is taught as lines
// of the word list, so that training shows as a changed file.
const fakeBogofilter = `#!/bin/sh
case "$1" in
-v) echo "X-Bogosity: Ham, tests=bogofilter, spamicity=0.100000, version=1.2.5" ;;
-V) echo "bogofilter version 1.2.5" ;;
*) echo "$1" >> "$HOME/.bogofilter/wordlist.db" ;;
esac
`

func (h *home) sandbox(t *testing.T) {
	t.Helper()
	dir := h.buildSandbox()
	_ = os.Remove(filepath.Join(dir, "bogofilter"))
	if err := os.WriteFile(filepath.Join(dir, "bogofilter"), []byte(fakeBogofilter), 0o700); err != nil {
		t.Fatal(err)
	}
	h.sandboxDir = dir
}

func (h *home) mustRun(t *testing.T, args ...string) string {
	t.Helper()
	out, err := h.run(t, "", args...)
	if err != nil {
		t.Fatalf("setting up: feral %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func (h *home) write(t *testing.T, path, text string) {
	t.Helper()
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = os.WriteFile(path, []byte(text), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func rawMessage(id, from, to, subject, extra, body string) string {
	return "From: " + from + "\r\nTo: " + to + "\r\nSubject: " + subject + "\r\nMessage-ID: <" + id +
		"@example.com>\r\nDate: Mon, 23 Nov 2026 10:00:00 +0000\r\n" + extra + "MIME-Version: 1.0\r\n\r\n" + body + "\r\n"
}

// effectsHome is a home with something for every command to act on.
func effectsHome(t *testing.T) *home {
	t.Helper()
	day := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	const me, ann = "me@example.com", "Ann <ann@example.com>"
	fake := newFakeJMAP(t, me)
	fake.mailbox["mb-projects"] = "Projects"
	add := func(id, mailbox, from, subject, extra, body string) {
		fake.place(fakeMessage{id, subject, from, day}, mailbox, rawMessage(id, from, me, subject, extra, body))
	}
	leave := "List-Unsubscribe: <mailto:leave@list.example?subject=remove>\r\nList-Id: <list.example.com>\r\n"
	add("m1", "mb-inbox", ann, "Alpha one", "", "The first message.")
	add("m2", "mb-inbox", "News <news@list.example>", "Alpha news", leave, "This week.")
	add("m3", "mb-inbox", ann, "Alpha meeting", "", "BEGIN:VCALENDAR")
	add("m4", "mb-inbox", ann, "Later", "", "Not now.")
	add("m5", "mb-inbox", ann, "Noise", "", "Again.")
	add("s1", "mb-junk", "Campaign <ask@campaign.example>", "Final notice", leave, "Paid for by Campaign.")
	add("t1", "mb-sent", "Me <"+me+">", "Question", "", "Any news?")
	add("d1", "mb-drafts", "Me <"+me+">", "Unfinished", "", "Dear")
	add("d2", "mb-drafts", "Me <"+me+">", "Unfinished", "", "Dear Bob")
	fake.raws["d2"] = fake.raws["d1"]

	h := &home{session: &session{t: t, dir: t.TempDir()}, fake: fake, vars: map[string]string{}}
	h.toolLog, h.opened = h.path("tools.log"), h.path("opened")
	h.writeHome(homeSpec{accounts: []map[string]any{fake.account("alpha")}})
	config := h.path("home", ".config", "feral", "config.json")
	written, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	h.write(t, config, `{"auto_unsubscribe":true,`+string(written[1:]))
	h.sandbox(t)
	h.write(t, h.path("home", "in.mbox"), "From ann@example.com Mon Nov 23 10:00:00 2026\n"+
		strings.ReplaceAll(rawMessage("box1", ann, me, "From a file", "", "Kept."), "\r\n", "\n")+"\n")
	h.write(t, h.path("home", ".bogofilter", "wordlist.db"), "-s\n")
	h.write(t, h.path("home", "other.mbox"), "From bob@example.com Mon Nov 23 10:00:00 2026\n"+
		strings.ReplaceAll(rawMessage("box2", me, ann, "From another", "", "Kept."), "\r\n", "\n")+"\n")
	h.write(t, h.path("home", "aliases"), "alias carl Carl <carl@example.com>\n")
	h.write(t, h.path("cache", "drafts", "2026", "11", "23", "1", "draft.eml"), rawMessage("l1", me, ann, "Local", "", "Hi"))
	h.seed(t)
	h.snapshotTemplate(t)
	return h
}

var outboxID = regexp.MustCompile(`([^/]+)\.json$`)

// seed gives h the records commands list and remove, by running the program.
func (h *home) seed(t *testing.T) {
	t.Helper()
	for _, line := range []string{
		"config set badge X",
		"config add-email me@example.com", "contacts import-mutt aliases",
		"contacts alias set ann@example.com ann", "contacts alias set old@example.com old",
		"label cache update", "scan %inbox", "scan %Junk", "scan %Sent", "scan %Drafts",
		"spam allow add ok@example.com", "spam block add bad@example.com",
		"rule add ruled@example.com %Projects", "link add seeded --dir . -- msg muted",
		"config machine add this --this", "config machine add other --ssh me@other.example",
		"msg mute m5", "spam mark m4", "msg send --queue -s q1 --body x bob@example.com",
		"msg send --queue -s q2 --body x bob@example.com",
	} {
		h.mustRun(t, strings.Fields(line)...)
	}
	queued, _ := filepath.Glob(h.path("cache", "outbox", "*.json"))
	if len(queued) != 2 {
		t.Fatalf("setting up: %d queued messages, want 2", len(queued))
	}
	id := func(path string) string { return outboxID.FindStringSubmatch(path)[1] }
	for _, ext := range []string{".json", ".eml"} {
		if err := os.MkdirAll(h.path("cache", "outbox", "held"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(h.path("cache", "outbox", id(queued[0])+ext), h.path("cache", "outbox", "held", id(queued[0])+ext)); err != nil {
			t.Fatal(err)
		}
	}
	h.vars = map[string]string{
		"home": ".", "mbox": "in.mbox", "mutt": "aliases", "held": id(queued[0]), "queued": id(queued[1]), "draft": "2026/11/23/1",
		"m1": "m1", "m2": "m2", "m3": "m3", "m4": "m4", "m5": "m5", "s1": "s1", "t1": "t1", "d1": "d1",
	}
}

// snapshotTemplate captures home and cache in memory once after seeding so
// every cloned test home avoids re-walking and re-reading the base tree.
func (h *home) snapshotTemplate(t *testing.T) {
	t.Helper()
	var entries []templateEntry
	for _, top := range []string{"home", "cache"} {
		err := filepath.WalkDir(h.path(top), func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, _ := filepath.Rel(h.dir, path)
			if d.IsDir() {
				entries = append(entries, templateEntry{rel: rel, isDir: true})
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				target, linkErr := os.Readlink(path)
				if linkErr != nil {
					return linkErr
				}
				entries = append(entries, templateEntry{rel: rel, isSymlink: true, link: target})
				return nil
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			outboxFile := strings.HasPrefix(rel, "cache/outbox/") && strings.HasSuffix(rel, ".json")
			entries = append(entries, templateEntry{rel: rel, data: data, outbox: outboxFile})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	h.template = entries
}

// copyOf is h again, on disk and on a server of its own.
func (h *home) copyOf(t *testing.T) *home {
	t.Helper()
	c := &home{session: &session{t: t, dir: t.TempDir()}, fake: h.fake.clone(t), vars: h.vars, sandboxDir: h.sandboxDir}
	c.toolLog, c.opened = c.path("tools.log"), c.path("opened")
	oldDir, newDir := []byte(h.dir), []byte(c.dir)
	oldURL, newURL := []byte(h.fake.srv.URL), []byte(c.fake.srv.URL)
	oldDigest, newDigest := h.fake.senderDigest(), c.fake.senderDigest()
	for _, e := range h.template {
		dest := c.path(e.rel)
		if e.isDir {
			if err := os.MkdirAll(dest, 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if e.isSymlink {
			if err := os.Symlink(e.link, dest); err != nil {
				t.Fatal(err)
			}
			continue
		}
		data := e.data
		if e.outbox {
			data = bytes.ReplaceAll(data, oldDigest, newDigest)
		}
		data = bytes.ReplaceAll(data, oldDir, newDir)
		data = bytes.ReplaceAll(data, oldURL, newURL)
		if err := os.WriteFile(dest, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// Each cloned account talks to a fresh mock endpoint. Rebind its fixture
// queue to the same identity we put into the cloned config.
func (f *fakeJMAP) senderDigest() []byte {
	return []byte(outbox.SenderFor(cfg_acc.AccountConfig{Type: "jmap", Username: f.user, SessionURL: f.srv.URL + "/session"}))
}

// files is what every non-cache file in the home holds.
func (h *home) files(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, top := range []string{"home", "cache"} {
		err := filepath.WalkDir(h.path(top), func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, _ := filepath.Rel(h.dir, path)
			if d.IsDir() {
				if cacheFile.MatchString(rel + "/") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(path, ".lock") || strings.HasSuffix(path, ".log") {
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				target, linkErr := os.Readlink(path)
				out[rel] = target
				return linkErr
			}
			if cacheFile.MatchString(rel) {
				return nil
			}
			data, readErr := os.ReadFile(path)
			out[rel] = string(data)
			return readErr
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for id := range h.fake.messages {
		info, err := msg.GetInfo(cachedir.At(h.path("cache", "alpha")), email.ID(id))
		if err == nil && info.Override != msg.OverrideNone {
			out["decision on "+id] = fmt.Sprint(info.Override)
		}
	}
	return out
}

func changedFiles(before, after map[string]string) []string {
	var out []string
	for path, text := range after {
		if old, ok := before[path]; !ok || old != text {
			out = append(out, path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			out = append(out, "-"+path)
		}
	}
	sort.Strings(out)
	return out
}

// cacheFile matches what any run may write, --dry-run included: what the
// server said, which is found again if it is deleted, and saved listings.
var cacheFile = regexp.MustCompile(`^-?cache/(mbox_views/|\w+/(messages|indexes|virtual)/|\w+/(labels_cache|cache_meta)\.json|\w+/message_info\.bin)`)

// observed is what one run of a command changed.
type observed struct {
	files, changes, programs []string
	out                      string
	err                      error
}

func (o observed) effect() effect {
	var does effect
	if len(o.files) > 0 {
		does |= local
	}
	if len(o.changes) > 0 {
		does |= server
	}
	if len(o.programs) > 0 {
		does |= external
	}
	return does
}

func (o observed) String() string {
	return fmt.Sprintf("files %q\nserver changes %q\nprograms %q\nerror %v\noutput:\n%s", o.files, o.changes, o.programs, o.err, o.out)
}

// observe runs a command in a copy of base, with mode before it.
func observe(t *testing.T, base *home, name string, row commandEffect, mode ...string) observed {
	t.Helper()
	h := base.copyOf(t)
	if row.first != "" {
		h.mustRun(t, strings.Fields(row.first)...)
	}
	line := name + " " + row.args
	for k, v := range h.vars {
		line = strings.ReplaceAll(line, "{"+k+"}", v)
	}
	before, asked := h.files(t), len(h.fake.Changes())
	var o observed
	o.out, o.err = h.run(t, row.in, append(mode, strings.Fields(line)...)...)
	o.files = slices.DeleteFunc(changedFiles(before, h.files(t)), cacheFile.MatchString)
	o.changes = h.fake.Changes()[asked:]
	// ssh -G reads the ssh configuration and connects to nothing.
	o.programs = slices.DeleteFunc(h.Tools(), func(p string) bool { return strings.HasPrefix(p, "ssh -G ") })
	return o
}

// A failed invocation is evidence only if it reached an expected refusal.
// Exit 2 also covers panics, so accepting arbitrary nonzero exits masks bugs.
func checkPreview(t *testing.T, o observed, mode, name string) {
	t.Helper()
	if o.err == nil {
		return
	}
	exit, ok := o.err.(*exec.ExitError)
	code := 1
	if name == "account stale" {
		code = 2
	}
	if ok && exit.ExitCode() == code && expectedRefusal(name, o.out) {
		return
	}
	t.Errorf("%s unexpected failure %v: %s", mode, o.err, o.out)
}

func expectedRefusal(name, output string) bool {
	if strings.Contains(output, "Error:") && (strings.Contains(output, "read-only") || strings.Contains(output, "--dry-run")) {
		return true
	}
	// These fixtures exercise explicit errors from recording stubs and
	// unsupported services in the isolated JMAP test account.
	messages := map[string]string{
		"msg outbox flush":      "did not flush cleanly",
		"contacts sync":         "requires a gmail account",
		"contacts alias import": "no begin marker",
		"msg pipe":              "command \"less\" failed",
		"calendar week":         "no calendar manager account",
		"calendar sync":         "no calendar manager account",
		"calendar add-all":      "no calendar manager account",
		"calendar add":          "no calendar manager account",
		"config llm test":       "LLM endpoint is not configured",
		"contacts alias sync":   "machine other failed",
		"config sync":           "machine other failed",
		"account stale":         "no account has an inbox_max_age",
		"rule remote rm":        "no remote filter found",
		"config pull":           "reading the configuration of",
	}
	want := messages[name]
	return want != "" && strings.Contains(output, want)
}

// TestCommandEffects runs every command against a private home and a mail
// server of its own, three times. For real, it must change what
// commandEffects says and nothing else, so the table stays true. Under
// --read-only it may ask the server for nothing, nor record a server change
// that did not happen; under --dry-run it may change nothing at all.
func TestCommandEffects(t *testing.T) {
	base := effectsHome(t)
	for name, row := range commandEffects {
		if row.skip != "" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if o := observe(t, base, name, row); row.why == "" && (o.err != nil || o.effect() != row.does) {
				t.Errorf("run for real, its effect is %v, want %v and no error\n%v", o.effect(), row.does, o)
			}
			o := observe(t, base, name, row, "--read-only")
			checkPreview(t, o, "--read-only", name)
			if len(o.changes) > 0 || (row.does&server != 0 && len(o.files) > 0 && !row.decides) {
				t.Errorf("--read-only asked the server for a change or recorded one\n%v", o)
			}
			o = observe(t, base, name, row, "--dry-run")
			checkPreview(t, o, "--dry-run", name)
			if len(o.files)+len(o.changes) > 0 || (len(o.programs) > 0 && !row.asks) {
				t.Errorf("--dry-run changed something\n%v", o)
			}
		})
	}
}

func (e effect) String() string {
	var parts []string
	for bit, name := range map[effect]string{local: "local", server: "server", external: "external"} {
		if e&bit != 0 {
			parts = append(parts, name)
		}
	}
	sort.Strings(parts)
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "+")
}

// TestEveryCommandDeclaresItsEffect: a new command says what it changes, and
// is then held to it above; a row for a command that is gone goes too.
func TestEveryCommandDeclaresItsEffect(t *testing.T) {
	seen := map[string]bool{"version": true}
	var walk func([]clihelp.Command, string)
	walk = func(commands []clihelp.Command, prefix string) {
		for _, c := range commands {
			path := strings.TrimSpace(prefix + " " + c.Name)
			if long, ok := aliasPrefixes[path]; ok {
				path = long
			}
			walk(c.Subcommands, path)
			// clihelp's own commands print scripts or install them.
			if c.Run == nil || strings.HasPrefix(path, "utils completion") || path == "utils manpage" {
				continue
			}
			seen[path] = true
			if _, ok := commandEffects[path]; !ok {
				t.Errorf("%q is not in commandEffects: say what it changes", path)
			}
		}
	}
	walk(cli.InitCLI(&cli.Session{Config: &cfg_g.Config{}}).Commands, "")
	for path := range commandEffects {
		if !seen[path] {
			t.Errorf("commandEffects has %q, which is no command", path)
		}
	}
}
