package cli

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"

	"github.com/sarielhp/clihelp"
)

// `config pull` takes from another machine's configuration, over ssh,
// whatever this one lacks: settings, accounts with their lists and rules,
// account aliases, links (and their symlinks here), contact aliases and the
// contacts made by hand, signatures, and -- for an account with none here --
// its OAuth token. It only adds; see cfg_g.PullConfig for what it takes and
// what it leaves.

// pullFiles are the entries of the other machine's configuration directory
// a pull reads.
const pullFiles = "config_meta.json config.json contacts.json credentials.json accounts token_*.json outlook_token_*.json"

// pullMaxBytes bounds what a pull reads from the other machine.
const pullMaxBytes = 64 << 20

// errNoRemoteConfig is the other machine having no configuration directory.
var errNoRemoteConfig = errors.New("has no feral configuration")

// pullFetch copies the other machine's configuration into dest. A test
// replaces it.
var pullFetch = fetchRemoteConfig

// symlinkPlacement is where the symlink of a link another machine brought
// goes: beside this feral. A test replaces it, since a test binary is one
// linkPlacement refuses.
var symlinkPlacement = func(name string) (linkPlace, error) { return linkPlacement("", name) }

func newConfigPullCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "pull",
		Title:       "config pull <host>",
		Description: "Add settings missing here from another host.",
		LongDescription: "Read another machine's feral configuration over ssh and add to this one whatever it " +
			"lacks: settings, accounts with their rules, white and black lists, account aliases, links -- " +
			"making their symlinks beside this feral -- contact aliases and the contacts made by hand (not " +
			"groups), signatures, " +
			"and the OAuth token of an account that has none here. Nothing is removed or replaced: a setting " +
			"both machines have, set differently, keeps this machine's value and is listed. So a deletion does " +
			"not travel, and something deleted here comes back from a machine that still has it. The settings " +
			"of this machine -- download_dir, attachment_save_dir, editor, browser, save_locations -- are never " +
			"taken, and neither is an mbox account, which is a file on the other machine. The other machine " +
			"needs only ssh and tar, not feral; pull from each machine to the other to " +
			"make both whole. --dry-run lists what would change and writes nothing.",
		UsageLine: "feral config pull [user@]host",
		Parameters: []clihelp.Param{
			{Name: "[user@]host", Description: "The machine to pull from, as ssh names it."},
		},
		Args: clihelp.ExactArgs(1),
		Run: func(ctx *clihelp.Context) error {
			return runConfigPull(session, ctx.App, ctx.Args[0])
		},
		Examples: []clihelp.Example{
			{Line: "feral --dry-run config pull tvalis", Description: "See what would be added"},
			{Line: "feral config pull tvalis"},
		},
	}
}

// pullResult is what a pull changed, or under --dry-run would change.
type pullResult struct {
	added []string
	kept  []string
	// mismatched are the accounts both machines name that are not the same
	// account; none of their files is taken.
	mismatched []string
	// newLinks are the links this pull added, whose symlinks it makes.
	newLinks []string
}

// runConfigPull is `config pull`. It changes only this machine's
// configuration and asks the server nothing, so --read-only, like `account
// display-name`, does not stop it; --dry-run does.
func runConfigPull(session *Session, a *clihelp.App, target string) error {
	sshTarget, err := resolveSSHTarget(target)
	if err != nil {
		return err
	}
	remoteDir, err := os.MkdirTemp("", "feral-pull-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(remoteDir)
	if err = pullFetch(sshTarget, remoteDir); err != nil {
		if errors.Is(err, errNoRemoteConfig) {
			return fmt.Errorf("%s %w", target, err)
		}
		return fmt.Errorf("reading the configuration of %s: %w", target, err)
	}
	remote, err := loadRemoteConfig(remoteDir)
	if err != nil {
		return fmt.Errorf("the configuration of %s: %w", target, err)
	}
	configPath, local, err := loadPullTarget(session)
	if err != nil {
		return err
	}
	res, err := pullConfigFiles(session, configPath, local, remote)
	if err != nil {
		return err
	}
	// Once config.json is saved, what was pulled is reported whatever fails
	// after it.
	defer res.print(session, target)
	res.pullAccountFiles(session, filepath.Dir(configPath), remoteDir, *local.Accounts)
	res.placeSymlinks(session, a)
	return res.pullContacts(session, filepath.Join(remoteDir, "contacts.json"))
}

// loadPullTarget is this machine's configuration as on disk, or what a first
// run writes when there is none yet -- under --dry-run a first run writes
// nothing.
func loadPullTarget(session *Session) (string, *cfg_g.FileConfig, error) {
	_, configPath, err := cfg_g.ResolveConfigPath(session.Config)
	if err != nil {
		return "", nil, err
	}
	if _, statErr := os.Stat(configPath); errors.Is(statErr, os.ErrNotExist) {
		return configPath, cfg_g.SeedFileConfig(), nil
	}
	return loadFileConfig(session)
}

// loadRemoteConfig loads the configuration fetched into dir, refusing one a
// newer feral wrote -- its directory manifest, which also covers
// contacts.json, or a file's own format -- as this machine's loader would.
func loadRemoteConfig(dir string) (*cfg_g.FileConfig, error) {
	if err := meta.OpenDir(dir, meta.ConfigDirFile, app.Version, false); err != nil {
		return nil, err
	}
	return cfg_g.LoadConfigFile(filepath.Join(dir, "config.json"))
}

// pullConfigFiles pulls config.json and the accounts' files into local and
// saves it.
func pullConfigFiles(session *Session, configPath string, local, remote *cfg_g.FileConfig) (*pullResult, error) {
	migrated := cfg_g.MigrateAliasesToLinks(local)
	before := cfg_g.LinkNames(*local.Links)
	rep, err := cfg_g.PullConfig(local, remote)
	if err != nil {
		return nil, err
	}
	res := &pullResult{added: rep.Added, kept: rep.Kept, mismatched: rep.Mismatched}
	if local.Links != nil {
		for _, name := range cfg_g.LinkNames(*local.Links) {
			if !slices.Contains(before, name) {
				res.newLinks = append(res.newLinks, name)
			}
		}
	}
	if session.Config.DryRun || (len(rep.Added) == 0 && !migrated) {
		return res, nil
	}
	if err := cfg_g.SaveConfigFile(configPath, local); err != nil {
		return nil, err
	}
	if local.Links != nil {
		session.Config.Links = *local.Links
	}
	return res, nil
}

// pullContacts adds the other machine's contact aliases and hand-made
// contacts to this machine's book.
func (r *pullResult) pullContacts(session *Session, remotePath string) error {
	remote, err := contacts.LoadBook(remotePath)
	if err != nil {
		return err
	}
	if len(remote.Contacts) == 0 {
		return nil
	}
	var added, kept []string
	pull := func(book *contacts.Book) error {
		added, kept = contacts.Pull(book, remote)
		if len(added) == 0 {
			return errNothingPulled
		}
		return nil
	}
	path := contacts.DefaultPath(session.Config)
	if session.Config.DryRun {
		book, loadErr := contacts.LoadBook(path)
		if loadErr != nil {
			return loadErr
		}
		_ = pull(book)
	} else if _, err = contacts.Update(path, pull); err != nil && !errors.Is(err, errNothingPulled) {
		return err
	}
	r.added = append(r.added, added...)
	r.kept = append(r.kept, kept...)
	return nil
}

// errNothingPulled stops contacts.Update from rewriting an unchanged book.
var errNothingPulled = errors.New("nothing to pull")

// pullAccountFiles copies what each account lacks here and has there: its
// signature and its OAuth token, and credentials.json, the OAuth app, when
// this machine has none.
func (r *pullResult) pullAccountFiles(session *Session, localDir, remoteDir string, accounts []cfg_acc.AccountConfig) {
	r.copyAbsent(session, filepath.Join(remoteDir, "credentials.json"), filepath.Join(localDir, "credentials.json"),
		"credentials.json")
	for _, acc := range accounts {
		if slices.Contains(r.mismatched, acc.Name) {
			continue
		}
		r.pullSignature(session, localDir, remoteDir, acc.Name)
		if hasAny(tokenFiles(session, localDir, acc)) {
			continue
		}
		for _, src := range tokenFiles(session, remoteDir, acc) {
			if hasAny([]string{src}) {
				dst := filepath.Join(localDir, filepath.Base(src))
				r.copyAbsent(session, src, dst, "token of account "+acc.Name)
				break
			}
		}
	}
}

// tokenFiles are the names the account's token may have in dir, without the
// copies a login sets aside.
func tokenFiles(session *Session, dir string, acc cfg_acc.AccountConfig) []string {
	var out []string
	for _, p := range session.accounts().TokenFiles(dir, acc) {
		if !strings.HasSuffix(p, setAsideSuffix) {
			out = append(out, p)
		}
	}
	return out
}

func hasAny(paths []string) bool {
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			return true
		}
	}
	return false
}

// pullSignature takes the account's signature when it has no signature file
// here. An empty file there is a signature set to nothing, and taken too.
func (r *pullResult) pullSignature(session *Session, localDir, remoteDir, account string) {
	sig, there, err := cfg_g.ReadSignature(remoteDir, account)
	if err != nil || !there {
		return
	}
	if _, here, _ := cfg_g.ReadSignature(localDir, account); here {
		return
	}
	what := "signature of account " + account
	if !session.Config.DryRun {
		if err := cfg_g.WriteSignature(localDir, account, sig); err != nil {
			r.kept = append(r.kept, fmt.Sprintf("%s: %v", what, err))
			return
		}
	}
	r.added = append(r.added, what)
}

// copyAbsent copies src to dst, a file of this machine's that does not
// exist, readable by the user alone.
func (r *pullResult) copyAbsent(session *Session, src, dst, what string) {
	data, err := os.ReadFile(src)
	if err != nil || hasAny([]string{dst}) {
		return
	}
	if !session.Config.DryRun {
		if err := writeNewFile(dst, data); err != nil {
			r.kept = append(r.kept, fmt.Sprintf("%s: %v", what, err))
			return
		}
	}
	r.added = append(r.added, what)
}

// writeNewFile writes data to path, which must not exist, mode 0600.
func writeNewFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(path)
		return err
	}
	return f.Close()
}

// placeSymlinks makes the symlink of each link the pull added, beside this
// feral. The links this machine had keep their symlinks where the user put
// them -- `link add --dir` places one elsewhere. A file in the way that is
// not this feral is left and reported.
func (r *pullResult) placeSymlinks(session *Session, a *clihelp.App) {
	made, problems := placeLinkSymlinks(session, a, r.newLinks)
	for _, p := range made {
		r.added = append(r.added, "symlink "+p)
	}
	r.kept = append(r.kept, problems...)
}

// placeLinkSymlinks makes, beside this feral (symlinkPlacement), the symlink
// of each link another machine brought: `config pull` and `config sync`.
// It returns the paths made -- under --dry-run, the paths it would make --
// and what it could not make. A file in the way that is not this feral is
// left and reported.
func placeLinkSymlinks(session *Session, a *clihelp.App, names []string) (made, problems []string) {
	dir := ""
	for _, name := range names {
		place, err := symlinkPlacement(name)
		if err != nil {
			return made, append(problems, fmt.Sprintf("symlinks: %v", err))
		}
		if place.isThisProgram() {
			continue
		}
		if err := place.check(false); err != nil {
			problems = append(problems, fmt.Sprintf("symlink %s: %v", name, err))
			continue
		}
		if !session.Config.DryRun {
			if err := place.create(); err != nil {
				problems = append(problems, fmt.Sprintf("symlink %s: %v", name, err))
				continue
			}
		}
		made = append(made, place.path)
		dir = place.dir
	}
	if dir != "" && !session.Config.DryRun {
		refreshLinkIntegration(session, a, dir)
	}
	return made, problems
}

func (r *pullResult) print(session *Session, target string) {
	w := session.out()
	verb := "added"
	if session.Config.DryRun {
		verb = "would add"
	}
	if len(r.added) == 0 {
		fmt.Fprintf(w, "Nothing to add from %s.\n", target)
	} else {
		fmt.Fprintf(w, "From %s, %s:\n", target, verb)
		for _, line := range r.added {
			fmt.Fprintf(w, "  %s\n", line)
		}
	}
	if len(r.kept) > 0 {
		fmt.Fprintf(w, "Left as they are here:\n")
		for _, line := range r.kept {
			fmt.Fprintf(w, "  %s\n", line)
		}
	}
	if len(r.added) > 0 && !session.Config.DryRun {
		fmt.Fprintf(session.errOut(), "%s Pulled %d change(s) from %s.\n", app.PrefixSuccess, len(r.added), target)
	}
}

// pullScript, run by sh in the other machine's home, writes a tar of the
// pull's files there to its output, or exits 3 when there is no
// configuration directory.
var pullScript = fmt.Sprintf(`d=$(%s) && cd "$d" || exit 3; `+
	`for f in %s; do [ -e "$f" ] && printf "%%s\n" "$f"; done | tar -cf - -T -`,
	remoteConfigDirScript, pullFiles)

// fetchRemoteConfig copies the pull's files from the other machine's
// configuration directory into dest, through one ssh connection running sh
// and tar there. The script holds no single quote, so it passes through any
// login shell -- fish included -- inside one.
func fetchRemoteConfig(sshTarget, dest string) error {
	cmd := exec.Command("ssh", "--", sshTarget, "sh -c '"+pullScript+"'")
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting ssh: %w", err)
	}
	extractErr := extractConfigTar(out, dest)
	if extractErr != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	var exit *exec.ExitError
	if errors.As(waitErr, &exit) && exit.ExitCode() == 3 {
		return errNoRemoteConfig
	}
	if extractErr != nil {
		return extractErr
	}
	return waitErr
}

// extractConfigTar writes the regular files of the tar stream r under dest.
// An entry that would land outside dest, a link or a device is skipped, and
// the whole is bounded by pullMaxBytes.
func extractConfigTar(r io.Reader, dest string) error {
	tr := tar.NewReader(r)
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the archive: %w", err)
		}
		name := filepath.Clean(filepath.FromSlash(hdr.Name))
		if hdr.Typeflag != tar.TypeReg || !filepath.IsLocal(name) {
			continue
		}
		if total += hdr.Size; total > pullMaxBytes {
			return fmt.Errorf("the configuration is over %d bytes", pullMaxBytes)
		}
		path := filepath.Join(dest, name)
		if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(tr, hdr.Size))
		if err != nil {
			return fmt.Errorf("reading %s: %w", hdr.Name, err)
		}
		if err := writeNewFile(path, data); err != nil {
			return err
		}
	}
}
