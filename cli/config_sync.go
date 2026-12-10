package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"

	"github.com/sarielhp/clihelp"
)

// `config sync` keeps this machine's configuration and a shared directory
// in step (plans/config_sync.md): what changed on one side since the last
// sync goes to the other, and a setting both changed differently stays open
// until it is taken or edited. Moving the directory between machines is
// another program's job (git, sync_all); feral only reads and writes it.

// The config sync command's flags.
var (
	flagSyncInit string
	flagSyncTake string
)

func newConfigSyncCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "sync",
		Title:       "config sync [path...]",
		Description: "Sync settings through a shared directory.",
		LongDescription: "Keep this machine's configuration in step with sync_dir, a directory that another " +
			"program -- git, sync_all -- carries between machines. A change made on one side since the last sync " +
			"is copied to the other, a deletion included; a setting both sides changed differently is a conflict, " +
			"listed every sync and kept as each side has it until --take settles it or it is edited again on one " +
			"side. Only the shared settings, signatures and the aliases given to contacts travel: never a password, a key or a token, nor this machine's paths, " +
			"editor, browser, read_only or default_account, nor an mbox account. An account that arrives needs a " +
			"sign-in here; one removed elsewhere leaves this machine's config, and its token and cache stay to be " +
			"deleted by hand. feral never runs git: commit, push and pull the directory around a sync.",
		UsageLine: "feral config sync [--init <dir>] [--take local|remote [path...]]",
		Parameters: []clihelp.Param{
			{Name: "[path...]", Description: "With --take, the conflicts to settle, as listed."},
		},
		Options: []clihelp.Option{
			clihelp.String(&flagSyncInit, "--init <dir>", "", "Start syncing with dir: a first contact."),
			clihelp.String(&flagSyncTake, "--take <side>", "", "Settle conflicts with local or remote values."),
		},
		Notes: []clihelp.Note{
			{Heading: "Starting", Text: "On the first machine, --init <dir> exports to the directory and records it as " +
				"sync_dir; make it a git repository and push it. On another machine, clone it and --init the clone: " +
				"the two configurations are merged with nothing deleted, and a setting still at what a first run " +
				"writes takes the other machine's. --init again starts over with another directory."},
			{Heading: "Conflicts", Text: "--take local keeps this machine's value, --take remote sync_dir's; with " +
				"no path it settles every open conflict. A path that is not an open conflict is refused."},
			{Heading: "Dry run", Text: "--dry-run lists both directions and the conflicts, and writes nothing. " +
				"--read-only refuses the command."},
		},
		Args: clihelp.MinimumNArgs(0),
		Run: func(ctx *clihelp.Context) error {
			return runConfigSync(session, ctx.App, ctx.Args)
		},
		Examples: []clihelp.Example{
			{Line: "feral config sync --init ~/sync/feral", Description: "Start syncing with ~/sync/feral"},
			{Line: "feral --dry-run config sync", Description: "See what a sync would change"},
			{Line: "feral config sync --take remote limit", Description: "Take sync_dir's limit"},
		},
	}
}

// runConfigSync is `config sync`. It changes only local files, but under
// --read-only it does nothing: what a sync imports and exports belongs to
// the same configuration a read-only session promises not to change
// (decided 2026-11-05).
func runConfigSync(session *Session, a *clihelp.App, paths []string) error {
	if session.Config.ReadOnly && !session.Config.DryRun {
		return errors.New("config sync refused under --read-only; --dry-run shows what it would do")
	}
	opts, err := syncTakeOptions(flagSyncTake, paths)
	if err != nil {
		return err
	}
	configPath, fc, err := loadFileConfig(session)
	if err != nil {
		return err
	}
	dir := fc.SyncDir
	if flagSyncInit != "" {
		dir, opts.Init = flagSyncInit, true
	}
	if dir == "" {
		return errors.New("no sync_dir is set; start with feral config sync --init <dir>")
	}
	syncDir := expandHome(dir)
	opts.Aliases = contacts.AliasSync{Path: filepath.Join(filepath.Dir(configPath), "contacts.json")}
	rep, err := cfg_g.SyncConfig(filepath.Dir(configPath), syncDir, opts)
	if err != nil {
		return err
	}
	printSyncReport(session, rep, dir)
	printSyncSymlinks(session, a, rep)
	if flagSyncInit == "" || session.Config.DryRun {
		return nil
	}
	return recordSyncDir(session, syncDir)
}

// syncTakeOptions reads --take and the paths it settles.
func syncTakeOptions(take string, paths []string) (cfg_g.SyncOptions, error) {
	var opts cfg_g.SyncOptions
	if take == "" {
		if len(paths) > 0 {
			return opts, fmt.Errorf("a path (%s) names a conflict to settle; give it with --take local or --take remote", paths[0])
		}
		return opts, nil
	}
	var side cfg_g.SyncSide
	switch take {
	case "local":
		side = cfg_g.SyncLocal
	case "remote":
		side = cfg_g.SyncRemote
	default:
		return opts, fmt.Errorf("--take %q: say local (this machine) or remote (sync_dir)", take)
	}
	if len(paths) == 0 {
		opts.TakeAll = &side
		return opts, nil
	}
	opts.Take = map[string]cfg_g.SyncSide{}
	for _, p := range paths {
		opts.Take[p] = side
	}
	return opts, nil
}

// recordSyncDir saves sync_dir after a first sync with it, home-relative
// when it is under the home directory, so another machine's copy at the same
// place under its own home is found the same way. It loads the configuration
// again: the sync has just rewritten it.
func recordSyncDir(session *Session, syncDir string) error {
	configPath, fc, err := loadFileConfig(session)
	if err != nil {
		return err
	}
	stored := syncDir
	if abs, absErr := filepath.Abs(syncDir); absErr == nil {
		stored = abs
		if home, homeErr := os.UserHomeDir(); homeErr == nil {
			if rel, relErr := filepath.Rel(home, abs); relErr == nil && rel != "." && !strings.HasPrefix(rel, "..") {
				stored = "~/" + filepath.ToSlash(rel)
			}
		}
	}
	if fc.SyncDir == stored {
		return nil
	}
	fc.SyncDir = stored
	if err = cfg_g.SaveConfigFile(configPath, fc); err != nil {
		return fmt.Errorf("the sync is done, but sync_dir was not saved: %w", err)
	}
	fmt.Fprintf(session.out(), "sync_dir is now %s\n", stored)
	return nil
}

// printSyncReport says what a sync did, or under --dry-run would do.
func printSyncReport(session *Session, rep cfg_g.SyncReport, dir string) {
	out := session.out()
	verb := "Synced with"
	if session.Config.DryRun {
		verb = "[DRY-RUN] Would sync with"
	}
	fmt.Fprintf(out, "%s %s\n", verb, dir)
	section := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(out, "%s:\n", title)
		for _, it := range items {
			fmt.Fprintf(out, "  %s\n", it)
		}
	}
	section("Taken here", rep.Imported)
	section("Sent to sync_dir", rep.Exported)
	for _, name := range rep.AddedAccounts {
		fmt.Fprintf(out, "Account %s arrived: sign in here with feral account login %s\n", name, name)
	}
	for _, name := range rep.RemovedAccounts {
		fmt.Fprintf(out, "Account %s was removed elsewhere and left this config; its token and cache here stay, to delete by hand\n", name)
	}
	section("Not taken", rep.Skipped)
	if len(rep.Conflicts) > 0 {
		fmt.Fprintf(out, "Open conflicts:\n")
		for _, c := range rep.Conflicts {
			fmt.Fprintf(out, "  %s: here %s, sync_dir %s\n", c.Path, c.Local, c.Remote)
		}
		fmt.Fprintln(out, "Settle with feral config sync --take local|remote <path>, or edit one side.")
	}
	if len(rep.Imported)+len(rep.Exported)+len(rep.Conflicts)+len(rep.Skipped) == 0 {
		fmt.Fprintln(out, "Nothing to change.")
	}
}

// printSyncSymlinks makes the symlinks of the links that arrived, as
// `config pull` makes them, and names those removed elsewhere, whose
// symlinks it leaves: one may be where `link add --dir` put it.
func printSyncSymlinks(session *Session, a *clihelp.App, rep cfg_g.SyncReport) {
	out := session.out()
	made, problems := placeLinkSymlinks(session, a, rep.AddedLinks)
	verb := "Made"
	if session.Config.DryRun {
		verb = "Would make"
	}
	for _, p := range made {
		fmt.Fprintf(out, "%s symlink %s\n", verb, p)
	}
	for _, p := range problems {
		fmt.Fprintf(out, "Not made: %s\n", p)
	}
	for _, name := range rep.RemovedLinks {
		fmt.Fprintf(out, "Link %s was removed elsewhere; its symlink here stays, to delete by hand\n", name)
	}
}
