package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/watcher"

	"github.com/sarielhp/clihelp"
)

// TuiCmd returns the clihelp.Command for the tui command.
func TuiCmd(session *Session) clihelp.Command {
	write := rewriteCommandHelp(ComposeCmd(session), strings.NewReplacer("feral write", "feral tui write"))
	write.Group = ""
	return clihelp.Command{
		Name:        "tui",
		Group:       "Daily",
		Description: "Open interactive terminal email browser.",
		LongDescription: "Open the interactive terminal email browser. With no arguments it opens on the " +
			"default folder. A %folder argument opens on a folder: its label_prefix is matched " +
			"case-insensitively as a substring of the full label path; one match opens it, several are " +
			"printed and the program exits. A folder always needs its %: a bare word is never a folder. " +
			"One existing .eml file opens that message read-only, as mbox view does. Any other arguments " +
			"open compose, and each must be recognised: an existing file is attached, and a recipient is " +
			"an exact alias, a contact's full name or one whole word of it (an error if it fits more than " +
			"one contact), or an email address -- never a partial match. The write flags (-s, -c, -b, -a, " +
			"-i, --body) apply to that compose, and open it on their own too. tui write takes the same " +
			"arguments as write, including --resume.",
		UsageLine:   "feral tui [flags] [arg...]\n  feral tui %folder\n  feral tui <file.eml>\n  feral tui write [flags] [recipient...]",
		Subcommands: []clihelp.Command{write},
		Parameters: []clihelp.Param{
			{Name: "[arg...]", Description: "Recipient, file to attach, %folder, or a .eml file to view.", Variadic: true, Complete: completeTuiArgs(session)},
		},
		Options: append(composeFlagOptions(session, false),
			clihelp.Bool(&flagTuiNoWatch, "--no-watch", false, "Do not watch for new mail while open.")),
		OptionsValidator: clihelp.ValidateOptions(
			clihelp.MutuallyExclusive("body", "include"),
		),
		Notes: []clihelp.Note{
			{Heading: "New-mail notifications", Text: "While the TUI is open it runs the same watcher as feral watch, over every account's inbox once a minute, and shows a desktop notification when new mail arrives there; it stops when the TUI closes. A check is one small request per account. Its messages go to the diagnostics panel (Ctrl+D). Unlike feral watch it never sends the offline outbox. Only one watcher runs per download directory, so a second TUI, or a TUI beside feral watch, leaves the watching to the one already running. Turn it off with --no-watch, or for good with \"tui_watch\": false in config.json."},
			{Heading: "Key hints", Text: "The message list ends with a one-line hint naming the keys for archive, snooze, triage, tag, filter, folders and help — a remapped key shows its own — with the cursor position at the right; at a narrow width whole hints drop rather than being cut. It is on by default: set \"tui_key_hints\": false in config.json to turn it off. The setting is this machine's own (config sync and config pull do not carry it), and the ; menu and the ;a move prompt take the same bottom line while they are open."},
		},
		Examples: []clihelp.Example{
			{Line: "feral tui"},
			{Line: "feral tui pankaj", Description: "Compose to pankaj"},
			{Line: `feral tui notes.txt pankaj -s "Notes"`, Description: "Compose to pankaj with notes.txt attached"},
			{Line: "feral tui %receipts"},
			{Line: "feral tui saved.eml", Description: "View one saved message, read-only"},
			{Line: "feral tui write boss@example.com -s Update", Description: "Compose through a wrapper that opens the TUI"},
		},
		Args: clihelp.MinimumNArgs(0),
		Run: func(ctx *clihelp.Context) error {
			return runTui(session, ctx)
		},
	}
}

// runTui decides what tui's arguments ask for, before anything starts: one
// existing .eml file is viewed, one %folder opens that folder, no arguments
// (and no write flags) open the browser, and everything else is recipients
// and files for the compose screen.
func runTui(session *Session, ctx *clihelp.Context) error {
	args := ctx.Args
	if len(args) == 1 && isEmlFile(args[0]) {
		if composeFlagsGiven() {
			return fmt.Errorf("%w: the write flags (-s, -c, -b, -a, -i or --body) cannot be combined with a .eml file to view; use tui write to compose with them", app.ErrUsage)
		}
		return runMboxView(session, args[0])
	}
	if err := checkTuiOnboarding(session); err != nil {
		return err
	}
	if hasPercentArg(args) {
		return runTuiFolder(session, ctx, args)
	}
	if len(args) == 0 && !composeFlagsGiven() {
		return launchTui(ctx.Context, session, "", "")
	}
	return runTuiCompose(session, args)
}

// checkTuiOnboarding is the first-run gate every form of tui but the .eml
// view stands behind: with no configured account it offers the setup wizard
// on a terminal and refuses elsewhere.
func checkTuiOnboarding(session *Session) error {
	if session == nil || session.Config == nil || !cfg_g.NeedsOnboarding(session.Config) {
		return nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return fmt.Errorf("%w: run 'feral account setup' to configure an account", cfg_g.ErrNoAccounts)
	}
	fmt.Fprintf(session.errOut(), "%s No email accounts configured yet.\n", app.PrefixWarn)
	if !promptYesNo("Would you like to run the setup wizard now?", true) {
		return cfg_g.ErrNoAccounts
	}
	return runSetup(session)
}

// runTuiFolder opens the browser on the one %folder argument, which stands
// alone: beside recipients, files or write flags it is a usage error.
func runTuiFolder(session *Session, ctx *clihelp.Context, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("%w: a %%folder opens the TUI on a folder and cannot be combined with recipients or files", app.ErrUsage)
	}
	if composeFlagsGiven() {
		return fmt.Errorf("%w: a %%folder opens the TUI on a folder and cannot be combined with -s, -c, -b, -a, -i or --body", app.ErrUsage)
	}
	// The argument is a label reference like everywhere else. This used to
	// take it raw, so completion -- which offers the % form -- suggested
	// arguments the command then rejected.
	ref, err := cfg_g.ParseLabelRef(args[0])
	if err != nil {
		return err
	}
	prefix, notice, err := resolveTuiFolderPrefix(session, ref.Label)
	if err != nil {
		return err
	}
	return launchTui(ctx.Context, session, prefix, notice)
}

// launchTui runs the browser on a folder, with the new-mail watcher beside
// it for as long as it is open.
func launchTui(base context.Context, session *Session, labelPrefix, notice string) error {
	stop := startTuiWatch(base, session)
	defer stop()
	if notice != "" {
		return session.tui().Run(session.Config, labelPrefix, notice)
	}
	return session.tui().Run(session.Config, labelPrefix)
}

// runTuiCompose opens the compose screen on tui's smart arguments, exactly
// as tui write would: the recipients and attachments they resolved, with the
// write flags beside them.
func runTuiCompose(session *Session, args []string) error {
	book, _ := contacts.LoadBook(contacts.DefaultPath(sessionCfg(session)))
	recipients, files, err := classifyTuiArgs(book, args)
	if err != nil {
		return err
	}
	return openCompose(session, composeRequest{to: recipients, attachments: files})
}

// tuiWatchExitWait is how long closing the TUI waits for its watcher to stop.
// A poll blocked on the network may not notice at once; the process is
// exiting anyway, and the kernel drops the watcher's lock with it.
const tuiWatchExitWait = 2 * time.Second

// tuiWatchInterval is how often the TUI checks for new mail. A check is one
// request per account for the inbox's newest IDs, so a minute is cheap.
const tuiWatchInterval = time.Minute

// tuiWatchRetry is how often a TUI whose watching was left to another
// watcher checks whether that one has gone, to take over from it.
var tuiWatchRetry = watcher.DefaultInterval

// startTuiWatch runs the new-mail watcher for as long as the TUI is open, and
// returns what stops it. It watches a copy of the configuration, so the TUI may
// change its own -- the selected account, Quiet -- while the watcher reads.
func startTuiWatch(base context.Context, session *Session) (stop func()) {
	if flagTuiNoWatch || session == nil || session.Config == nil || !session.Config.TuiWatch {
		return func() {}
	}
	if base == nil {
		base = context.Background()
	}
	snapshot := *session.Config
	snapshot.Accounts = slices.Clone(snapshot.Accounts)
	// The watcher logs from its first poll, which is before the TUI is up:
	// open the TUI's log now, so every line reaches its diagnostics panel.
	app.InitTuiLogger(snapshot.ConfigDir)
	ctx, cancel := context.WithCancel(base)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runTuiWatch(ctx, session.watch(), &snapshot)
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(tuiWatchExitWait):
		}
		app.CloseTuiLogger()
	}
}

// runTuiWatch is the TUI's watcher. It sends nothing from the outbox -- that
// is feral watch's job, and a TUI that quietly sent queued mail would
// surprise -- and its first poll records rather than announces, since the
// user is about to see that mail on screen. While another watcher runs it
// waits, and takes over when that one stops, announcing from its first poll:
// the mail since is what the other would have announced.
func runTuiWatch(ctx context.Context, ops WatchOps, config *cfg_g.Config) {
	opts := watcher.Options{Interval: tuiWatchInterval, NoFlush: true, QuietFirstPoll: true}
	for {
		err := ops.WatchInBackground(ctx, config, opts)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, watcher.ErrAlreadyWatching):
			if opts.QuietFirstPoll {
				slog.Info("watch: another watcher is running; this TUI takes over when it stops")
			}
			opts.QuietFirstPoll = false
		case err != nil:
			slog.Warn("watch: the new-mail watcher stopped", slog.Any("error", err))
			return
		default:
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(tuiWatchRetry):
		}
	}
}

func resolveTuiFolderPrefix(session *Session, arg string) (string, string, error) {
	matches, err := SearchLabels(session.Config, []string{arg})
	if err != nil {
		return "", fmt.Sprintf("Labels cache not available; opening TUI without folder filter %q", arg), nil
	}
	if len(matches) == 0 {
		return "", "", fmt.Errorf("%w: no folder matches %q. Run %q to list folders",
			clihelp.ErrUsage, arg, app.AppName+" labels")
	}
	resolved := ResolveUniqueMatch(arg, matches)
	if resolved == "" {
		return "", "", fmt.Errorf("%w: %d folders match %q: %s",
			clihelp.ErrUsage, len(matches), arg, strings.Join(matches, ", "))
	}
	return resolved, "", nil
}

// isEmlFile reports whether arg names an existing .eml file, which tui opens
// in place of a folder. Requiring the file to exist keeps label prefixes
// working: a label that happens to end in .eml still resolves as one.
func isEmlFile(arg string) bool {
	if !strings.EqualFold(filepath.Ext(arg), ".eml") {
		return false
	}
	fi, err := os.Stat(arg)
	return err == nil && fi.Mode().IsRegular()
}
