package cli

import (
	"archive/tar"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
)

// pullEnv is a pull between two machines on one disk: this one's
// configuration directory and bin directory, and the other's home, read by
// running the real fetch script there with sh instead of over ssh.
type pullEnv struct {
	session    *Session
	configDir  string
	binDir     string
	remoteHome string
	buf        *bytes.Buffer
}

func newPullEnv(t *testing.T) *pullEnv {
	t.Helper()
	for _, tool := range []string{"sh", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	e := &pullEnv{configDir: t.TempDir(), binDir: t.TempDir(), remoteHome: t.TempDir(), buf: &bytes.Buffer{}}
	writeTree(t, e.configDir, map[string]string{
		"config.json": `{"download_dir": "/here", "links": {},
			"machines": {"laptop": {"ssh": "laptop"}}, "this_machine": "laptop",
			"accounts": [{"name": "work", "type": "jmap"}]}`,
	})
	exe := filepath.Join(e.binDir, "feral")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gmailToken := func(dir string, acc cfg_acc.AccountConfig) []string {
		if acc.Type != "gmail" {
			return nil
		}
		p := filepath.Join(dir, "token_"+acc.Name+".json")
		return []string{p, p + setAsideSuffix}
	}
	e.session = &Session{
		Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: e.configDir}},
		Out:    e.buf, Err: e.buf,
		Deps: Deps{Accounts: stubAccounts{TokenFilesFn: gmailToken}},
	}
	oldFetch, oldPlace := pullFetch, symlinkPlacement
	pullFetch = func(_, dest string) error { return fetchWithSh(e.remoteHome, dest) }
	symlinkPlacement = func(name string) (linkPlace, error) { return linkPlacementFor(exe, "", name) }
	t.Cleanup(func() {
		pullFetch, symlinkPlacement = oldFetch, oldPlace
		cfg_g.ForbidConfigWrites(false)
	})
	return e
}

// fetchWithSh runs pullScript in home, as ssh would run it there.
func fetchWithSh(home, dest string) error {
	cmd := exec.Command("sh", "-c", pullScript)
	cmd.Dir = home
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 3 {
		return errNoRemoteConfig
	}
	if err != nil {
		return err
	}
	return extractConfigTar(bytes.NewReader(out), dest)
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// snapshot is every file and symlink under the roots, by path.
func snapshot(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if d.Type()&fs.ModeSymlink != 0 {
				target, _ := os.Readlink(path)
				out[path] = "-> " + target
				return nil
			}
			data, err := os.ReadFile(path)
			out[path] = string(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// remoteFixture is the other machine's configuration: an account this one
// lacks, with its lists, token and a link; a signature; the OAuth app; a
// hand-made contact; and a symlink a pull must not follow.
func (e *pullEnv) remoteFixture(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(e.remoteHome, ".config", "feral")
	writeTree(t, dir, map[string]string{
		"config.json": `{"download_dir": "/there", "my_emails": ["me@x.example"],
			"machines": {"tvalis": {"ssh": "tvalis"}}, "this_machine": "tvalis",
			"links": {"hm": {"account": "home", "args": ["tui"]}},
			"accounts": [{"name": "work", "type": "jmap"}, {"name": "home", "type": "gmail"}]}`,
		"accounts/home/account.json":   `{"name": "home", "type": "gmail", "username": "h@x.example"}`,
		"accounts/home/blacklist.json": `["spam@x.example"]`,
		"accounts/work/signature.txt":  "Work Sig\n",
		"token_home.json":              `{"refresh_token": "t"}`,
		"token_home.json.prev":         `{"refresh_token": "old"}`,
		"credentials.json":             `{"installed": {}}`,
		"contacts.json": `{"contacts": [{"id": "manual:cy@x.example", "name": "Cy",
			"emails": ["cy@x.example"], "aliases": ["cy"], "source": "manual"}]}`,
	})
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "accounts", "home", "whitelist.json")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestConfigPullDryRunWritesNothing(t *testing.T) {
	e := newPullEnv(t)
	e.remoteFixture(t)
	before := snapshot(t, e.configDir, e.binDir)
	// As cliBeforeRun sets them: --dry-run implies --read-only.
	e.session.Config.DryRun, e.session.Config.ReadOnly = true, true
	cfg_g.ForbidConfigWrites(true)
	if err := runConfigPull(e.session, nil, "elsewhere"); err != nil {
		t.Fatal(err)
	}
	if after := snapshot(t, e.configDir, e.binDir); !mapsEqual(before, after) {
		t.Errorf("--dry-run changed files:\nbefore %v\nafter  %v", before, after)
	}
	out := e.buf.String()
	for _, want := range []string{"would add", "account home", "token of account home", "symlink", "contact Cy"} {
		if !strings.Contains(out, want) {
			t.Errorf("the dry run does not mention %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "alias cy") {
		t.Errorf("contact aliases no longer travel, but the dry run mentions one:\n%s", out)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func TestConfigPullAddsWhatIsMissing(t *testing.T) {
	e := newPullEnv(t)
	e.remoteFixture(t)
	if err := runConfigPull(e.session, nil, "elsewhere"); err != nil {
		t.Fatalf("%v\n%s", err, e.buf)
	}
	fc, err := cfg_g.LoadConfigFile(filepath.Join(e.configDir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fc.DownloadDir != "/here" || !slices.Equal(fc.MyEmails, []string{"me@x.example"}) {
		t.Errorf("download_dir %q, my_emails %v", fc.DownloadDir, fc.MyEmails)
	}
	if len(fc.Machines) != 1 || fc.Machines["laptop"].SSH != "laptop" || fc.ThisMachine != "laptop" {
		t.Errorf("pull took the machine registry: machines %v, this_machine %q", fc.Machines, fc.ThisMachine)
	}
	var home *cfg_acc.AccountConfig
	for i := range *fc.Accounts {
		if (*fc.Accounts)[i].Name == "home" {
			home = &(*fc.Accounts)[i]
		}
	}
	if home == nil || home.Username != "h@x.example" || !slices.Equal(home.Blacklist, []string{"spam@x.example"}) || len(home.Whitelist) != 0 {
		t.Fatalf("account home = %+v", home)
	}
	token := filepath.Join(e.configDir, "token_home.json")
	if info, statErr := os.Stat(token); statErr != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("token: %v %v", info, statErr)
	}
	if _, err = os.Stat(token + setAsideSuffix); err == nil {
		t.Error("a token set aside by a login was copied")
	}
	if _, err = os.Stat(filepath.Join(e.configDir, "credentials.json")); err != nil {
		t.Errorf("credentials.json: %v", err)
	}
	if sig, ok, _ := cfg_g.ReadSignature(e.configDir, "work"); !ok || sig != "Work Sig\n" {
		t.Errorf("signature of work = %q, %v", sig, ok)
	}
	book, err := contacts.LoadBook(filepath.Join(e.configDir, "contacts.json"))
	cy := contacts.FindByAddress(book, "cy@x.example")
	if err != nil || cy == nil || len(cy.Aliases) != 0 {
		t.Errorf("contacts: %v, %+v; want Cy without an alias", err, book)
	}
	if target, err := os.Readlink(filepath.Join(e.binDir, "hm")); err != nil || target != "feral" {
		t.Errorf("symlink hm -> %q, %v", target, err)
	}

	e.buf.Reset()
	before := snapshot(t, e.configDir, e.binDir)
	if err := runConfigPull(e.session, nil, "elsewhere"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.buf.String(), "Nothing to add") || !mapsEqual(before, snapshot(t, e.configDir, e.binDir)) {
		t.Errorf("a second pull changed something:\n%s", e.buf)
	}
}

// A token is taken only for an account with none here.
func TestConfigPullKeepsThisMachinesToken(t *testing.T) {
	e := newPullEnv(t)
	e.remoteFixture(t)
	writeTree(t, e.configDir, map[string]string{"token_home.json": "mine"})
	if err := runConfigPull(e.session, nil, "elsewhere"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(e.configDir, "token_home.json")); string(data) != "mine" {
		t.Errorf("this machine's token was replaced: %q", data)
	}
}

func TestConfigPullRefuses(t *testing.T) {
	e := newPullEnv(t)
	if err := runConfigPull(e.session, nil, "elsewhere"); err == nil || !strings.Contains(err.Error(), "has no feral configuration") {
		t.Errorf("a machine without a configuration: %v", err)
	}

	dir := e.remoteFixture(t)
	writeTree(t, dir, map[string]string{"config_meta.json": `{"version": 999, "written_by": "9.9.9"}`})
	before := snapshot(t, e.configDir, e.binDir)
	if err := runConfigPull(e.session, nil, "elsewhere"); err == nil || !strings.Contains(err.Error(), "9.9.9") {
		t.Errorf("a configuration a newer feral wrote: %v", err)
	}
	if !mapsEqual(before, snapshot(t, e.configDir, e.binDir)) {
		t.Error("a refused pull wrote")
	}

	if err := runConfigPull(e.session, nil, "-oProxyCommand=x"); err == nil {
		t.Error("a target starting with - was accepted")
	}
}

// Only the regular files of the archive are written, and only inside the
// destination.
func TestExtractConfigTarStaysInside(t *testing.T) {
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	entries := []tar.Header{
		{Name: "config.json", Typeflag: tar.TypeReg, Size: 2, Mode: 0o600},
		{Name: "../escape.json", Typeflag: tar.TypeReg, Size: 2, Mode: 0o600},
		{Name: "/abs.json", Typeflag: tar.TypeReg, Size: 2, Mode: 0o600},
		{Name: "accounts/../../up.json", Typeflag: tar.TypeReg, Size: 2, Mode: 0o600},
		{Name: "link.json", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
	}
	for _, h := range entries {
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			_, _ = tw.Write([]byte("{}"))
		}
	}
	_ = tw.Close()
	parent := t.TempDir()
	dest := filepath.Join(parent, "dest")
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := extractConfigTar(&archive, dest); err != nil {
		t.Fatal(err)
	}
	got := snapshot(t, parent)
	want := map[string]string{filepath.Join(dest, "config.json"): "{}"}
	if !mapsEqual(got, want) {
		t.Errorf("extracted %v, want only config.json", got)
	}
}

// fakeSSH runs `ssh -- TARGET COMMAND` the way ssh runs it on the other
// machine: COMMAND handed to that user's login shell, in their home.
const fakeSSH = `#!/bin/sh
shift 2
cd "$FAKE_HOME" || exit 255
exec "$FAKE_SHELL" -c "$1"
`

// The real fetch -- the quoting of its script, the pipe and the exit status
// that says there is no configuration -- under a login shell that is sh and
// one that is fish.
func TestFetchRemoteConfigThroughSSH(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("no tar")
	}
	for _, shell := range []string{"sh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			shellPath, err := exec.LookPath(shell)
			if err != nil {
				t.Skipf("no %s", shell)
			}
			bin, home := t.TempDir(), t.TempDir()
			if err = os.WriteFile(filepath.Join(bin, "ssh"), []byte(fakeSSH), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("FAKE_HOME", home)
			t.Setenv("FAKE_SHELL", shellPath)
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			t.Setenv("XDG_DATA_HOME", t.TempDir())

			if err = fetchRemoteConfig("host", t.TempDir()); !errors.Is(err, errNoRemoteConfig) {
				t.Fatalf("a machine without a configuration: %v", err)
			}
			writeTree(t, filepath.Join(home, ".config", "feral"), map[string]string{
				"config.json":              `{}`,
				"accounts/a/account.json":  `{"name": "a"}`,
				"token_a.json":             `{}`,
				"token_a.json.prev":        `{}`,
				"outlook_token_b_123.json": `{}`,
				"logs/feral.log":           "not taken",
			})
			dest := t.TempDir()
			if err = fetchRemoteConfig("host", dest); err != nil {
				t.Fatal(err)
			}
			var got []string
			for path := range snapshot(t, dest) {
				rel, _ := filepath.Rel(dest, path)
				got = append(got, filepath.ToSlash(rel))
			}
			slices.Sort(got)
			want := []string{"accounts/a/account.json", "config.json", "outlook_token_b_123.json", "token_a.json"}
			if !slices.Equal(got, want) {
				t.Errorf("fetched %v, want %v", got, want)
			}
		})
	}
}

// A machine with no config.json yet -- under --dry-run the first run writes
// none -- pulls into what a first run would write.
func TestConfigPullFreshMachine(t *testing.T) {
	e := newPullEnv(t)
	e.remoteFixture(t)
	if err := os.Remove(filepath.Join(e.configDir, "config.json")); err != nil {
		t.Fatal(err)
	}
	e.session.Config.DryRun, e.session.Config.ReadOnly = true, true
	cfg_g.ForbidConfigWrites(true)
	if err := runConfigPull(e.session, nil, "elsewhere"); err != nil {
		t.Fatalf("%v\n%s", err, e.buf)
	}
	if len(snapshot(t, e.configDir, e.binDir)) != 1 || !strings.Contains(e.buf.String(), "account home") {
		t.Errorf("dry run on a fresh machine:\n%s", e.buf)
	}

	e.session.Config.DryRun, e.session.Config.ReadOnly = false, false
	cfg_g.ForbidConfigWrites(false)
	if err := runConfigPull(e.session, nil, "elsewhere"); err != nil {
		t.Fatalf("%v\n%s", err, e.buf)
	}
	fc, err := cfg_g.LoadConfigFile(filepath.Join(e.configDir, "config.json"))
	if err != nil || len(*fc.Accounts) != 2 {
		t.Fatalf("after the pull: %v, %+v", err, fc)
	}
}
