package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sarielhp/clihelp"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/terminal"
)

// The machine registry is config.json's "machines" and "this_machine"
// (plans/alias_sync.md §2). It is machine-local: config sync never exports
// it and config pull never takes it.

var (
	flagMachineSSH         string
	flagMachineFeral       string
	flagMachineDescription string
	flagMachineThis        bool
)

func newConfigMachineCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "machine",
		Description: "Register the machines to sync aliases with.",
		LongDescription: "Keep the list of your machines in config.json: each one's name, its ssh target, " +
			"the path of feral there and a description. The list is this machine's own, never carried by " +
			"config sync or config pull. This machine is marked with --this and named by this_machine.",
		UsageLine: "feral config machine <subcommand> [args...]",
		Subcommands: []clihelp.Command{
			newConfigMachineAddCmd(session),
			newConfigMachineSetCmd(session),
			newConfigMachineRmCmd(session),
			newConfigMachineListCmd(session),
		},
		Examples: []clihelp.Example{
			{Line: "feral config machine add tvalis --ssh tvalis --description office"},
			{Line: "feral config machine add laptop --this"},
			{Line: "feral config machine list"},
			{Line: "feral config machine rm tvalis"},
		},
	}
}

func machineOptions() []clihelp.Option {
	return []clihelp.Option{
		clihelp.String(&flagMachineSSH, "--ssh <target>", "", "SSH target: host or user@host; empty for none."),
		clihelp.String(&flagMachineFeral, "--feral <path>", "", "Remote feral path: absolute or ~/; empty default."),
		clihelp.String(&flagMachineDescription, "--description <text>", "", "What this machine is, for machine list."),
		clihelp.Bool(&flagMachineThis, "--this", false, "Make NAME the machine running here."),
	}
}

func newConfigMachineAddCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "add",
		Title:       "config machine add <name>",
		Description: "Register a machine in config.json.",
		LongDescription: "Record a machine in config.json's machines map. Its name follows the account-name rule; " +
			"--ssh is host or user@host (no default user is added, so ssh_config's User applies), --feral is " +
			"an absolute or ~/ path, and --this also makes it this_machine. This command runs no ssh.",
		UsageLine: "feral config machine add <name> [--ssh T] [--feral P] [--description TEXT] [--this]",
		Parameters: []clihelp.Param{
			{Name: "<name>", Description: "The machine's name: letters, digits, - _."},
		},
		Options: machineOptions(),
		Notes: []clihelp.Note{
			{Heading: "Dry run", Text: "--dry-run says what it would add and writes nothing."},
			{Heading: "Read-only", Text: "--read-only is allowed: no mail server is touched."},
		},
		Args: clihelp.ExactArgs(1),
		Run: func(ctx *clihelp.Context) error {
			return runConfigMachineAdd(session, ctx.Args[0], machineValues{
				ssh: flagMachineSSH, feral: flagMachineFeral, description: flagMachineDescription, this: flagMachineThis,
			})
		},
		Examples: []clihelp.Example{
			{Line: "feral config machine add tvalis --ssh tvalis --description office"},
			{Line: "feral config machine add tred --ssh sariel@tred.example --feral /opt/feral"},
			{Line: "feral config machine add laptop --this"},
		},
	}
}

// machineChangedFlags records which optional flags the user gave on set, so an
// explicitly empty --ssh "" clears the field while an omitted one leaves it.
type machineChangedFlags struct {
	ssh, feral, description, this bool
}

func (c machineChangedFlags) any() bool {
	return c.ssh || c.feral || c.description || c.this
}

// trackMachineFlags reports which fields the command line mentioned.
func trackMachineFlags(changed *machineChangedFlags) clihelp.OptionsValidator {
	return func(opts clihelp.Flags) error {
		*changed = machineChangedFlags{}
		for _, field := range []struct {
			name string
			dst  *bool
		}{
			{"ssh", &changed.ssh},
			{"feral", &changed.feral},
			{"description", &changed.description},
			{"this", &changed.this},
		} {
			on, err := opts.Changed(field.name)
			if err != nil {
				return err
			}
			*field.dst = on
		}
		return nil
	}
}

func newConfigMachineSetCmd(session *Session) clihelp.Command {
	changed := &machineChangedFlags{}
	return clihelp.Command{
		Name:        "set",
		Title:       "config machine set <name>",
		Description: "Change a registered machine's settings.",
		LongDescription: "Change only the fields given: an explicitly empty --ssh \"\" or --feral \"\" clears it, " +
			"while an omitted flag keeps its value. --this also sets this_machine. An unknown name is refused.",
		UsageLine: "feral config machine set <name> [--ssh T] [--feral P] [--description TEXT] [--this]",
		Parameters: []clihelp.Param{
			{Name: "<name>", Description: "The registered machine to change."},
		},
		Options:          machineOptions(),
		OptionsValidator: trackMachineFlags(changed),
		Notes: []clihelp.Note{
			{Heading: "Dry run", Text: "--dry-run says what it would change and writes nothing."},
			{Heading: "Read-only", Text: "--read-only is allowed: no mail server is touched."},
		},
		Args: clihelp.ExactArgs(1),
		Run: func(ctx *clihelp.Context) error {
			return runConfigMachineSet(session, ctx.Args[0], machineValues{
				ssh: flagMachineSSH, feral: flagMachineFeral, description: flagMachineDescription, this: flagMachineThis,
			}, *changed)
		},
		Examples: []clihelp.Example{
			{Line: "feral config machine set tvalis --ssh sariel@tvalis.example"},
			{Line: `feral config machine set tvalis --ssh ""`, Description: "Clear the ssh target"},
			{Line: "feral config machine set laptop --this"},
		},
	}
}

func newConfigMachineRmCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "rm",
		Aliases:     []string{"del"},
		NoAbbrev:    true,
		Title:       "config machine rm <name>",
		Description: "Remove a registered machine.",
		LongDescription: "Remove a machine from config.json. If it was this_machine, this_machine is cleared and " +
			"the command says so; set it again with `feral config machine set NAME --this`.",
		UsageLine: "feral config machine rm <name>",
		Parameters: []clihelp.Param{
			{Name: "<name>", Description: "The registered machine to remove."},
		},
		Notes: []clihelp.Note{
			{Heading: "Dry run", Text: "--dry-run says what it would remove and writes nothing."},
			{Heading: "Read-only", Text: "--read-only is allowed: no mail server is touched."},
		},
		Args: clihelp.ExactArgs(1),
		Run: func(ctx *clihelp.Context) error {
			return runConfigMachineRm(session, ctx.Args[0])
		},
		Examples: []clihelp.Example{
			{Line: "feral config machine rm tvalis"},
			{Line: "feral config machine del tvalis"},
		},
	}
}

func newConfigMachineListCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:        "list",
		Aliases:     []string{"ls"},
		Description: "List registered machines.",
		LongDescription: "Print one line per registered machine, sorted by name: the name, a * on this machine, " +
			"its ssh target (or - when it has none), and its description.",
		UsageLine: "feral config machine list",
		Args:      clihelp.NoArgs,
		Run: func(_ *clihelp.Context) error {
			return runConfigMachineList(session)
		},
		Examples: []clihelp.Example{
			{Line: "feral config machine list"},
			{Line: "feral config machine ls"},
		},
	}
}

// machineValues are the flag values of add or set.
type machineValues struct {
	ssh, feral, description string
	this                    bool
}

func usageError(err error) error {
	return fmt.Errorf("%w: %w", clihelp.ErrUsage, err)
}

func runConfigMachineAdd(session *Session, name string, values machineValues) error {
	if err := validateNewMachine(name, values); err != nil {
		return err
	}
	configPath, fc, err := loadFileConfig(session)
	if err != nil {
		return err
	}
	if _, exists := findMachineKey(fc.Machines, name); exists {
		return fmt.Errorf("%w: machine %q is already registered", clihelp.ErrUsage, name)
	}
	thisMachine := fc.ThisMachine
	if values.this {
		thisMachine = name
	}
	warnMachineSSHSelf(session, name, values.ssh, thisMachine)
	if session.Config.DryRun {
		fmt.Fprintf(session.out(), "Would add machine %q%s\n", name, newMachineSummary(values))
		return nil
	}
	if fc.Machines == nil {
		fc.Machines = map[string]cfg_g.Machine{}
	}
	fc.Machines[name] = cfg_g.Machine{SSH: values.ssh, Feral: values.feral, Description: values.description}
	if values.this {
		fc.ThisMachine = name
	}
	if err := cfg_g.SaveConfigFile(configPath, fc); err != nil {
		return err
	}
	session.Config.Machines = fc.Machines
	session.Config.ThisMachine = fc.ThisMachine
	fmt.Fprintf(session.out(), "Added machine %q.\n", name)
	if values.this {
		fmt.Fprintf(session.out(), "this_machine is now %q.\n", name)
	}
	return nil
}

func validateNewMachine(name string, values machineValues) error {
	if err := cfg_g.ValidateMachineName(name); err != nil {
		return usageError(err)
	}
	return validateMachineFields(values.ssh, values.feral)
}

func validateMachineFields(ssh, feral string) error {
	if err := cfg_g.ValidateMachineSSH(ssh); err != nil {
		return usageError(err)
	}
	if err := cfg_g.ValidateMachineFeral(feral); err != nil {
		return usageError(err)
	}
	return nil
}

func newMachineSummary(values machineValues) string {
	var parts []string
	if values.ssh != "" {
		parts = append(parts, fmt.Sprintf("ssh %q", values.ssh))
	}
	if values.feral != "" {
		parts = append(parts, fmt.Sprintf("feral %q", values.feral))
	}
	if values.description != "" {
		parts = append(parts, fmt.Sprintf("description %q", values.description))
	}
	if values.this {
		parts = append(parts, "this_machine")
	}
	if len(parts) == 0 {
		return ""
	}
	return ": " + strings.Join(parts, ", ")
}

func runConfigMachineSet(session *Session, name string, values machineValues, changed machineChangedFlags) error {
	if err := cfg_g.ValidateMachineName(name); err != nil {
		return usageError(err)
	}
	configPath, fc, err := loadFileConfig(session)
	if err != nil {
		return err
	}
	key, ok := findMachineKey(fc.Machines, name)
	if !ok {
		return unknownMachineError(name, fc.Machines)
	}
	_, checkErr := (&cfg_g.Config{Machines: fc.Machines}).Machine(key)
	if checkErr != nil {
		return checkErr
	}
	m, err := changedMachine(fc.Machines[key], values, changed)
	if err != nil {
		return fmt.Errorf("machine %q: %w", key, err)
	}
	if !changed.any() && !values.this {
		fmt.Fprintf(session.out(), "Machine %q is unchanged.\n", key)
		return nil
	}
	thisMachine := fc.ThisMachine
	if values.this {
		thisMachine = key
	}
	warnMachineSSHSelf(session, key, m.SSH, thisMachine)
	if session.Config.DryRun {
		fmt.Fprintf(session.out(), "Would update machine %q%s\n", key, changedMachineSummary(values, changed))
		return nil
	}
	fc.Machines[key] = m
	if values.this {
		fc.ThisMachine = key
	}
	if err := cfg_g.SaveConfigFile(configPath, fc); err != nil {
		return err
	}
	session.Config.Machines = fc.Machines
	session.Config.ThisMachine = fc.ThisMachine
	fmt.Fprintf(session.out(), "Updated machine %q.\n", key)
	if values.this {
		fmt.Fprintf(session.out(), "this_machine is now %q.\n", key)
	}
	return nil
}

// changedMachine applies only the flags that were given, then re-validates the
// whole entry.
func changedMachine(m cfg_g.Machine, values machineValues, changed machineChangedFlags) (cfg_g.Machine, error) {
	if changed.ssh {
		m.SSH = values.ssh
	}
	if changed.feral {
		m.Feral = values.feral
	}
	if changed.description {
		m.Description = values.description
	}
	if err := validateMachineFields(m.SSH, m.Feral); err != nil {
		return cfg_g.Machine{}, err
	}
	return m, nil
}

func changedMachineSummary(values machineValues, changed machineChangedFlags) string {
	var parts []string
	if changed.ssh {
		parts = append(parts, fmt.Sprintf("ssh %q", values.ssh))
	}
	if changed.feral {
		parts = append(parts, fmt.Sprintf("feral %q", values.feral))
	}
	if changed.description {
		parts = append(parts, fmt.Sprintf("description %q", values.description))
	}
	if values.this {
		parts = append(parts, "this_machine")
	}
	if len(parts) == 0 {
		return ""
	}
	return ": " + strings.Join(parts, ", ")
}

func runConfigMachineRm(session *Session, name string) error {
	if err := cfg_g.ValidateMachineName(name); err != nil {
		return usageError(err)
	}
	configPath, fc, err := loadFileConfig(session)
	if err != nil {
		return err
	}
	key, ok := findMachineKey(fc.Machines, name)
	if !ok {
		return unknownMachineError(name, fc.Machines)
	}
	clears := strings.EqualFold(fc.ThisMachine, key)
	if session.Config.DryRun {
		msg := fmt.Sprintf("Would remove machine %q from config.json", key)
		if clears {
			msg += " and clear this_machine"
		}
		fmt.Fprintln(session.out(), msg)
		return nil
	}
	delete(fc.Machines, key)
	if clears {
		fc.ThisMachine = ""
	}
	if err := cfg_g.SaveConfigFile(configPath, fc); err != nil {
		return err
	}
	session.Config.Machines = fc.Machines
	session.Config.ThisMachine = fc.ThisMachine
	fmt.Fprintf(session.out(), "Removed machine %q.\n", key)
	if clears {
		fmt.Fprintln(session.out(), "this_machine was cleared.")
	}
	return nil
}

func runConfigMachineList(session *Session) error {
	_, fc, err := loadFileConfig(session)
	if err != nil {
		return err
	}
	out := session.out()
	if len(fc.Machines) == 0 {
		fmt.Fprintln(out, "No machines are registered. Add one: feral config machine add NAME --ssh TARGET --this")
		return nil
	}
	names := sortedMachineKeys(fc.Machines)
	nameWidth, sshWidth := 0, 0
	for _, name := range names {
		nameWidth = max(nameWidth, terminal.Cells(name))
		sshWidth = max(sshWidth, terminal.Cells(machineSSH(fc.Machines[name])))
	}
	for _, name := range names {
		m := fc.Machines[name]
		mark := " "
		if strings.EqualFold(fc.ThisMachine, name) {
			mark = "*"
		}
		line := terminal.Fit(name, nameWidth) + " " + terminal.Fit(mark, 1) + " " +
			terminal.Fit(machineSSH(m), sshWidth)
		if m.Description != "" {
			line += "  " + m.Description
		}
		fmt.Fprintln(out, strings.TrimRight(line, " "))
	}
	return nil
}

func machineSSH(m cfg_g.Machine) string {
	if m.SSH == "" {
		return "-"
	}
	return m.SSH
}

func sortedMachineKeys(machines map[string]cfg_g.Machine) []string {
	names := make([]string, 0, len(machines))
	for name := range machines {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func findMachineKey(machines map[string]cfg_g.Machine, name string) (string, bool) {
	if _, ok := machines[name]; ok {
		return name, true
	}
	for _, key := range sortedMachineKeys(machines) {
		if strings.EqualFold(key, name) {
			return key, true
		}
	}
	return "", false
}

func unknownMachineError(name string, machines map[string]cfg_g.Machine) error {
	names := sortedMachineKeys(machines)
	if len(names) == 0 {
		return fmt.Errorf("%w: machine %q is not registered; no machines are registered", clihelp.ErrUsage, name)
	}
	return fmt.Errorf("%w: machine %q is not registered; known machines: %s",
		clihelp.ErrUsage, name, strings.Join(names, ", "))
}
