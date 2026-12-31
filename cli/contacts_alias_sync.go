package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"

	"github.com/sarielhp/clihelp"
)

const (
	defaultAliasLogLimit = 50
	aliasSafetyLimit     = 5
	aliasLogTimeLimit    = 19
	aliasLogHostLimit    = 16
	aliasLogAliasLimit   = 20
)

var (
	flagContactAliasForce bool
	flagAliasLogN         int
)

func contactsAliasExportSubcmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "export",
		Title:       "contacts alias export",
		Description: "Print this machine's alias stamps.",
		LongDescription: "Print this machine's alias stamp table as one block on stdout. This is what " +
			"`contacts alias sync` runs on the other machine over ssh. It writes nothing, so it is allowed " +
			"under --read-only and --dry-run.",
		UsageLine: "feral contacts alias export",
		Args:      clihelp.NoArgs,
		Run: func(_ *clihelp.Context) error {
			return runContactsAliasExport(session)
		},
		Examples: []clihelp.Example{
			{Line: "feral contacts alias export", Description: "Print the alias stamps as one block"},
		},
	}
}

func contactsAliasImportSubcmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "import",
		Title:       "contacts alias import",
		Description: "Apply alias stamps from stdin.",
		LongDescription: "Read one alias stamp block from stdin and merge it into this machine's contacts book, " +
			"applying each newer winner. More than 5 deletions or repoints are refused unless --force is given. " +
			"Invalid entries are reported and dropped. Under --read-only this is allowed, as `contacts alias set` " +
			"is, because aliases record no server state; under --dry-run it prints the preview and writes nothing.",
		UsageLine: "feral contacts alias import [--force]",
		Options: []clihelp.Option{
			clihelp.Bool(&flagContactAliasForce, "--force", false, "Apply more than 5 deletions or repoints."),
		},
		Args: clihelp.NoArgs,
		Run: func(_ *clihelp.Context) error {
			return runContactsAliasImport(session)
		},
		Examples: []clihelp.Example{
			{Line: "feral contacts alias import < stamps.txt", Description: "Apply a stamp block read from a file"},
			{Line: "feral contacts alias import --force < stamps.txt", Description: "Apply it even past the safety stop"},
		},
	}
}

func contactsAliasSyncSubcmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "sync",
		Title:       "contacts alias sync [machine...]",
		Description: "Sync contact aliases with other machines.",
		LongDescription: "Export alias stamps from the named machines over ssh (every registered machine with an " +
			"ssh target when none is named), merge them with this machine's, apply the winners here, and import " +
			"the saved table to each machine that answered. More than 5 deletions or repoints on any one side " +
			"stops the sync unless --force is given. A machine that fails is reported and the others still sync. " +
			"Under --read-only this is refused, as `config sync` is; under --dry-run it prints each side's changes " +
			"and writes nothing.",
		UsageLine: "feral contacts alias sync [machine...] [--force]",
		Parameters: []clihelp.Param{
			{Name: "[machine...]", Description: "Registered machines with an ssh target."},
		},
		Options: []clihelp.Option{
			clihelp.Bool(&flagContactAliasForce, "--force", false, "Apply more than 5 deletions or repoints."),
		},
		Args: clihelp.MinimumNArgs(0),
		Run: func(ctx *clihelp.Context) error {
			return runContactsAliasSync(session, ctx.Args)
		},
		Examples: []clihelp.Example{
			{Line: "feral contacts alias sync", Description: "Sync with every other registered machine"},
			{Line: "feral --dry-run contacts alias sync tred", Description: "See what a sync with tred would change"},
			{Line: "feral contacts alias sync --force", Description: "Sync past the safety stop"},
		},
	}
}

func contactsAliasLogSubcmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "log",
		Title:       "contacts alias log",
		Description: "List alias changes newest first.",
		LongDescription: "Print this machine's alias stamps newest first, deletions included: the local time, the " +
			"host that made the change, the alias, and either the address it points to or deleted.",
		UsageLine: "feral contacts alias log [-n <num>]",
		Options: []clihelp.Option{
			clihelp.Int(&flagAliasLogN, "-n <num>", defaultAliasLogLimit, "Show at most this many entries."),
		},
		Args: clihelp.NoArgs,
		Run: func(_ *clihelp.Context) error {
			return runContactsAliasLog(session)
		},
		Examples: []clihelp.Example{
			{Line: "feral contacts alias log", Description: "List the 50 newest alias changes"},
			{Line: "feral contacts alias log -n 10", Description: "List the 10 newest alias changes"},
		},
	}
}

func runContactsAliasExport(session *Session) error {
	return aliasExport(contacts.DefaultPath(session.Config), session.out())
}

// aliasExport writes path's stamp table as one wire block, writing nothing.
func aliasExport(path string, w io.Writer) error {
	entries, err := contacts.ExportStamps(path)
	if err != nil {
		return err
	}
	return writeStampBlock(w, entries)
}

func runContactsAliasImport(session *Session) error {
	return aliasImport(contacts.DefaultPath(session.Config), session.stdin(), session.out(),
		flagContactAliasForce, session.Config.DryRun)
}

// aliasImport reads one block from r and applies it to the book at path,
// refusing more than 5 deletions or repoints without force.
func aliasImport(path string, r io.Reader, w io.Writer, force, dryRun bool) error {
	entries, refusedKeys, err := scanStampBlock(r)
	if err != nil {
		return err
	}
	printRefusedAliasKeys(w, refusedKeys)
	preview, err := contacts.PreviewStamps(path, entries)
	if err != nil {
		return err
	}
	if err = aliasSafetyStop(w, preview, force); err != nil {
		return err
	}
	if dryRun {
		printAliasChanges(w, preview)
		return nil
	}
	changed, refused, err := contacts.UpdateWithStamps(path, entries)
	if err != nil {
		return err
	}
	printAliasChanges(w, filterAppliedChanges(preview, changed))
	printRefusedAliasKeys(w, refused)
	return nil
}

func aliasSafetyStop(w io.Writer, changes []contacts.StampChange, force bool) error {
	dangerous := countDangerousAliasChanges(changes)
	if force || dangerous <= aliasSafetyLimit {
		return nil
	}
	printAliasChanges(w, changes)
	return fmt.Errorf("safety stop: %d deletions or repoints; use --force to apply", dangerous)
}

func countDangerousAliasChanges(changes []contacts.StampChange) int {
	n := 0
	for _, ch := range changes {
		if ch.Kind == "delete" || ch.Kind == "repoint" {
			n++
		}
	}
	return n
}

func filterAppliedChanges(preview []contacts.StampChange, changed []string) []contacts.StampChange {
	applied := make(map[string]bool, len(changed))
	for _, key := range changed {
		applied[key] = true
	}
	out := make([]contacts.StampChange, 0, len(preview))
	for _, ch := range preview {
		if applied[ch.Key] {
			out = append(out, ch)
		}
	}
	return out
}

func printAliasChanges(w io.Writer, changes []contacts.StampChange) {
	for _, ch := range changes {
		fmt.Fprintln(w, formatAliasChange(ch))
	}
}

func formatAliasChange(ch contacts.StampChange) string {
	key := email.SanitizeLine(ch.Key)
	switch ch.Kind {
	case "add":
		return fmt.Sprintf("add %s -> %s", key, email.SanitizeLine(ch.New.Address))
	case "delete":
		return fmt.Sprintf("delete %s", key)
	case "repoint":
		return fmt.Sprintf("repoint %s -> %s", key, email.SanitizeLine(ch.New.Address))
	case "respell":
		return fmt.Sprintf("respell %s -> %s", key, email.SanitizeLine(ch.New.Alias))
	default:
		return fmt.Sprintf("%s %s", email.SanitizeLine(ch.Kind), key)
	}
}

type aliasSyncTarget struct {
	name    string
	machine cfg_g.Machine
}

type aliasRemoteSide struct {
	target  aliasSyncTarget
	table   map[string]contacts.AliasStamp
	changes []contacts.StampChange
}

type aliasHereReport struct {
	applied []contacts.StampChange
	refused []string
}

type aliasImportOutcome struct {
	name   string
	output string
}

func runContactsAliasSync(session *Session, names []string) error {
	if session.Config.ReadOnly && !session.Config.DryRun {
		return errors.New("contacts alias sync refused under --read-only; --dry-run shows what it would do")
	}
	targets, err := aliasSyncTargets(session, names)
	if err != nil {
		return err
	}
	path := contacts.DefaultPath(session.Config)
	local, err := contacts.ExportStamps(path)
	if err != nil {
		return err
	}
	var failures []string
	remotes := exportAliasRemotes(session, targets, &failures)
	merged := mergeAliasTables(local, remotes)
	hereChanges, err := contacts.PreviewStamps(path, merged)
	if err != nil {
		return err
	}
	for i := range remotes {
		remotes[i].changes = contacts.TableChanges(remotes[i].table, merged)
	}
	if err = aliasSyncSafetyStop(session, hereChanges, remotes); err != nil {
		return err
	}
	if session.Config.DryRun {
		printAliasSyncPreview(session.out(), hereChanges, remotes)
		return aliasFailuresError(failures)
	}
	block, hereReport, err := applyAliasSyncHere(path, merged, hereChanges)
	if err != nil {
		return err
	}
	imports, importFailures := importAliasRemotes(session, remotes, block)
	failures = append(failures, importFailures...)
	printAliasSyncReport(session.out(), hereReport, imports)
	return aliasFailuresError(failures)
}

func aliasSyncTargets(session *Session, names []string) ([]aliasSyncTarget, error) {
	if len(names) == 0 {
		other, err := session.Config.OtherMachines()
		if err != nil {
			return nil, err
		}
		if len(other) == 0 {
			return nil, errors.New("no machines to sync with; register one with `feral config machine add NAME --ssh TARGET`")
		}
		names = other
	}
	targets := make([]aliasSyncTarget, 0, len(names))
	for _, name := range names {
		m, err := session.Config.Machine(name)
		if err != nil {
			return nil, err
		}
		if m.SSH == "" {
			return nil, fmt.Errorf("machine %q has no ssh target; set it with `feral config machine set %s --ssh TARGET`", name, name)
		}
		found := checkSSHSelf(context.Background(), m.SSH)
		if found.Local {
			fmt.Fprintf(session.errOut(), "%s: skipped, its ssh target leads to this machine (%s)\n", name, found.Address)
			continue
		}
		targets = append(targets, aliasSyncTarget{name: name, machine: m})
	}
	if len(targets) == 0 {
		return nil, errors.New("no machines to sync with: every ssh target leads to this machine")
	}
	return targets, nil
}

func exportAliasRemotes(session *Session, targets []aliasSyncTarget, failures *[]string) []aliasRemoteSide {
	sides := make([]aliasRemoteSide, 0, len(targets))
	for _, target := range targets {
		stdout, stderr, code, callErr := aliasRemote(context.Background(), target.machine,
			[]string{"--dry-run", "contacts", "alias", "export"}, nil)
		entries, refused, err := decodeRemoteAliasExport(target.name, stdout, stderr, code, callErr)
		if err != nil {
			*failures = append(*failures, err.Error())
			fmt.Fprintln(session.errOut(), err)
			continue
		}
		for _, key := range refused {
			fmt.Fprintf(session.errOut(), "%s: refused %s\n", target.name, email.SanitizeLine(key))
		}
		sides = append(sides, aliasRemoteSide{target: target, table: entries})
	}
	return sides
}

func decodeRemoteAliasExport(name string, stdout, stderr []byte, exitCode int, callErr error) (map[string]contacts.AliasStamp, []string, error) {
	if err := aliasRemoteError(name, stderr, exitCode, callErr); err != nil {
		return nil, nil, err
	}
	entries, refused, err := scanStampBlock(bytes.NewReader(stdout))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", name, err)
	}
	return entries, refused, nil
}

func mergeAliasTables(local map[string]contacts.AliasStamp, remotes []aliasRemoteSide) map[string]contacts.AliasStamp {
	merged := contacts.MergeStamps(local, nil)
	for _, side := range remotes {
		merged = contacts.MergeStamps(merged, side.table)
	}
	return merged
}

func aliasSyncSafetyStop(session *Session, here []contacts.StampChange, remotes []aliasRemoteSide) error {
	if flagContactAliasForce {
		return nil
	}
	offending := ""
	if countDangerousAliasChanges(here) > aliasSafetyLimit {
		offending = "here"
	}
	for _, side := range remotes {
		if offending == "" && countDangerousAliasChanges(side.changes) > aliasSafetyLimit {
			offending = side.target.name
		}
	}
	if offending == "" {
		return nil
	}
	printAliasSyncPreview(session.out(), here, remotes)
	return fmt.Errorf("safety stop: more than %d deletions or repoints on %s; use --force to apply",
		aliasSafetyLimit, offending)
}

func printAliasSyncPreview(w io.Writer, here []contacts.StampChange, remotes []aliasRemoteSide) {
	printAliasSideChanges(w, "here", here)
	for _, side := range remotes {
		printAliasSideChanges(w, side.target.name, side.changes)
	}
}

func printAliasSideChanges(w io.Writer, name string, changes []contacts.StampChange) {
	fmt.Fprintf(w, "%s:\n", email.SanitizeLine(name))
	for _, ch := range changes {
		fmt.Fprintf(w, "  %s\n", formatAliasChange(ch))
	}
}

func applyAliasSyncHere(path string, merged map[string]contacts.AliasStamp, preview []contacts.StampChange) ([]byte, aliasHereReport, error) {
	changed, refused, err := contacts.UpdateWithStamps(path, merged)
	if err != nil {
		return nil, aliasHereReport{}, err
	}
	saved, err := contacts.ExportStamps(path)
	if err != nil {
		return nil, aliasHereReport{}, err
	}
	var buf bytes.Buffer
	if err = writeStampBlock(&buf, saved); err != nil {
		return nil, aliasHereReport{}, err
	}
	report := aliasHereReport{applied: filterAppliedChanges(preview, changed), refused: refused}
	return buf.Bytes(), report, nil
}

func importAliasRemotes(session *Session, remotes []aliasRemoteSide, block []byte) ([]aliasImportOutcome, []string) {
	outcomes := make([]aliasImportOutcome, 0, len(remotes))
	var failures []string
	for _, side := range remotes {
		stdout, stderr, code, callErr := aliasRemote(context.Background(), side.target.machine,
			aliasImportArgs(), block)
		if err := aliasRemoteError(side.target.name, stderr, code, callErr); err != nil {
			failures = append(failures, err.Error())
			fmt.Fprintln(session.errOut(), err)
			continue
		}
		outcomes = append(outcomes, aliasImportOutcome{
			name:   side.target.name,
			output: sanitizeAliasRemoteOutput(stdout, stderr),
		})
	}
	return outcomes, failures
}

func aliasImportArgs() []string {
	args := []string{"contacts", "alias", "import"}
	if flagContactAliasForce {
		args = append(args, "--force")
	}
	return args
}

func printAliasSyncReport(w io.Writer, here aliasHereReport, imports []aliasImportOutcome) {
	printAliasSideReport(w, "here", here)
	for _, outcome := range imports {
		fmt.Fprintf(w, "%s:\n", email.SanitizeLine(outcome.name))
		if outcome.output == "" {
			continue
		}
		fmt.Fprint(w, outcome.output)
		if !strings.HasSuffix(outcome.output, "\n") {
			fmt.Fprintln(w)
		}
	}
}

func printAliasSideReport(w io.Writer, name string, here aliasHereReport) {
	fmt.Fprintf(w, "%s:\n", email.SanitizeLine(name))
	for _, ch := range here.applied {
		fmt.Fprintf(w, "  %s\n", formatAliasChange(ch))
	}
	for _, key := range here.refused {
		fmt.Fprintf(w, "  refused %s\n", email.SanitizeLine(key))
	}
}

func aliasFailuresError(failures []string) error {
	if len(failures) == 0 {
		return nil
	}
	return errors.New(strings.Join(failures, "; "))
}

type aliasLogRow struct {
	key   string
	stamp contacts.AliasStamp
}

func runContactsAliasLog(session *Session) error {
	if flagAliasLogN <= 0 {
		return fmt.Errorf("-n must be positive, got %d", flagAliasLogN)
	}
	entries, err := contacts.ExportStamps(contacts.DefaultPath(session.Config))
	if err != nil {
		return err
	}
	rows := sortedAliasLogRows(entries)
	if len(rows) > flagAliasLogN {
		rows = rows[:flagAliasLogN]
	}
	for _, row := range rows {
		fmt.Fprintln(session.out(), formatAliasLogRow(row))
	}
	return nil
}

func sortedAliasLogRows(entries map[string]contacts.AliasStamp) []aliasLogRow {
	rows := make([]aliasLogRow, 0, len(entries))
	for key, stamp := range entries {
		rows = append(rows, aliasLogRow{key: key, stamp: stamp})
	}
	slices.SortFunc(rows, func(a, b aliasLogRow) int {
		if cmp := b.stamp.Time.Compare(a.stamp.Time); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.key, b.key)
	})
	return rows
}

func formatAliasLogRow(row aliasLogRow) string {
	when := row.stamp.Time.In(time.Local).Format("2006-01-02 15:04:05")
	alias := row.stamp.Alias
	if alias == "" {
		alias = row.key
	}
	action := "deleted"
	if !row.stamp.Deleted {
		action = "-> " + row.stamp.Address
	}
	return fmt.Sprintf("%s  %s  %s  %s",
		terminal.Fit(when, aliasLogTimeLimit),
		terminal.Fit(email.SanitizeLine(row.stamp.Host), aliasLogHostLimit),
		terminal.Fit(email.SanitizeLine(alias), aliasLogAliasLimit),
		email.SanitizeLine(action))
}
