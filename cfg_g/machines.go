package cfg_g

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Machine is one registered machine in config.json's "machines", keyed by
// name. It is this machine's own list (plans/alias_sync.md §2): config sync
// and config pull never move it.
type Machine struct {
	// SSH is the ssh target -- host or user@host -- or empty when the
	// machine cannot be reached by ssh. No default user is added, so
	// ssh_config's User applies.
	SSH string `json:"ssh,omitempty"`
	// Feral is the remote feral path, absolute or ~/...; empty means the
	// script's default lookup.
	Feral string `json:"feral,omitempty"`
	// Description is for `config machine list`.
	Description string `json:"description,omitempty"`
}

const (
	maxMachineName  = 64
	maxMachineSSH   = 255
	maxMachineFeral = 1024
	// machineForbidden are the characters neither an ssh target nor a feral
	// path may hold: quotes, a backslash and shell metacharacters.
	machineForbidden = ";&|$`<>(){}*?![]#\"'\\"
)

// ValidateMachineName reports why name cannot be a machine's name, or nil.
func ValidateMachineName(name string) error {
	return validateName("machine", name, maxMachineName, "its hostname or what it is for")
}

// ValidateMachineSSH reports why target cannot be a machine's ssh target, or
// nil. Empty is allowed: a machine behind NAT may not be reachable by ssh.
func ValidateMachineSSH(target string) error {
	if target == "" {
		return nil
	}
	if len(target) > maxMachineSSH {
		return fmt.Errorf("machine ssh target is longer than %d bytes", maxMachineSSH)
	}
	if strings.HasPrefix(target, "-") {
		return fmt.Errorf("machine ssh target %q cannot start with '-'", target)
	}
	if hasMachineForbidden(target) {
		return fmt.Errorf("machine ssh target %q holds whitespace, a quote, a backslash or a shell metacharacter", target)
	}
	return checkSSHTargetShape(target)
}

// checkSSHTargetShape checks that target is host or user@host with both parts
// non-empty and neither beginning with '-'.
func checkSSHTargetShape(target string) error {
	if strings.Count(target, "@") > 1 {
		return fmt.Errorf("machine ssh target %q must be host or user@host", target)
	}
	user, host, hasUser := strings.Cut(target, "@")
	if !hasUser {
		return nil
	}
	if user == "" || host == "" || strings.HasPrefix(host, "-") {
		return fmt.Errorf("machine ssh target %q must be host or user@host", target)
	}
	return nil
}

// ValidateMachineFeral reports why path cannot be a machine's feral path, or
// nil. Empty is allowed and means the default lookup.
func ValidateMachineFeral(path string) error {
	if path == "" {
		return nil
	}
	if len(path) > maxMachineFeral {
		return fmt.Errorf("machine feral path is longer than %d bytes", maxMachineFeral)
	}
	if hasMachineForbidden(path) {
		return fmt.Errorf("machine feral path %q holds whitespace, a quote, a backslash or a shell metacharacter", path)
	}
	if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~/") {
		return fmt.Errorf("machine feral path %q must be absolute or start with ~/", path)
	}
	return nil
}

// hasMachineForbidden reports whether s holds whitespace, a control
// character, a quote, a backslash or a shell metacharacter.
func hasMachineForbidden(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(machineForbidden, r) {
			return true
		}
	}
	return false
}

// machineNames are the registered names, sorted.
func machineNames(machines map[string]Machine) []string {
	names := make([]string, 0, len(machines))
	for name := range machines {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// machineKey finds the registered key matching name, exactly or ignoring
// case, as account names are matched.
func machineKey(machines map[string]Machine, name string) (string, bool) {
	if _, ok := machines[name]; ok {
		return name, true
	}
	for _, key := range machineNames(machines) {
		if strings.EqualFold(key, name) {
			return key, true
		}
	}
	return "", false
}

func unknownMachineError(name string, machines map[string]Machine) error {
	names := machineNames(machines)
	if len(names) == 0 {
		return fmt.Errorf("machine %q is not registered; no machines are registered (add one with feral config machine add NAME --this)", name)
	}
	return fmt.Errorf("machine %q is not registered; known machines: %s", name, strings.Join(names, ", "))
}

// Machine returns the registered machine name and re-validates it at use,
// because config.json may have been edited by hand.
func (c *Config) Machine(name string) (Machine, error) {
	var machines map[string]Machine
	if c != nil {
		machines = c.Machines
	}
	key, ok := machineKey(machines, name)
	if !ok {
		return Machine{}, unknownMachineError(name, machines)
	}
	m := machines[key]
	if err := ValidateMachineName(key); err != nil {
		return Machine{}, err
	}
	if err := ValidateMachineSSH(m.SSH); err != nil {
		return Machine{}, fmt.Errorf("machine %q: %w", key, err)
	}
	if err := ValidateMachineFeral(m.Feral); err != nil {
		return Machine{}, fmt.Errorf("machine %q: %w", key, err)
	}
	return m, nil
}

// ThisMachineName returns ThisMachine when set, otherwise the short hostname
// (everything before the first '.'). It is for display only.
func (c *Config) ThisMachineName() string {
	if c != nil && c.ThisMachine != "" {
		return c.ThisMachine
	}
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	if i := strings.IndexByte(host, '.'); i > 0 {
		return host[:i]
	}
	return host
}

// OtherMachines returns the sorted names of every registered machine with an
// ssh target that is not ThisMachine. ThisMachine must name a registered
// machine.
func (c *Config) OtherMachines() ([]string, error) {
	if c == nil || c.ThisMachine == "" {
		return nil, errors.New("this_machine is not set; set it with `feral config machine set NAME --this` or add a machine with `feral config machine add NAME --this`")
	}
	thisKey, ok := machineKey(c.Machines, c.ThisMachine)
	if !ok {
		return nil, fmt.Errorf("this_machine %q names no registered machine; set it with `feral config machine set NAME --this` or add it with `feral config machine add NAME --this`", c.ThisMachine)
	}
	var out []string
	for _, name := range machineNames(c.Machines) {
		if strings.EqualFold(name, thisKey) {
			continue
		}
		if c.Machines[name].SSH != "" {
			out = append(out, name)
		}
	}
	return out, nil
}
