package cfg_g

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestValidateMachineName holds a machine name to the account-name rule.
func TestValidateMachineName(t *testing.T) {
	good := []string{"tvalis", "laptop-2", "Home_PC", "tred"}
	for _, name := range good {
		if err := ValidateMachineName(name); err != nil {
			t.Errorf("ValidateMachineName(%q) = %v, want nil", name, err)
		}
	}
	bad := []string{"", "default", "Default", "ALL", "2laptop", "-laptop", "my laptop",
		"laptop:home", "bücher", strings.Repeat("m", maxMachineName+1)}
	for _, name := range bad {
		err := ValidateMachineName(name)
		if err == nil {
			t.Errorf("ValidateMachineName(%q) = nil, want an error", name)
			continue
		}
		if !strings.Contains(err.Error(), "machine") || strings.Contains(err.Error(), "account") {
			t.Errorf("ValidateMachineName(%q) = %q, want a machine message", name, err)
		}
	}
}

// TestValidateMachineSSH accepts host and user@host and refuses flags,
// whitespace, shell metacharacters and an empty side of '@'.
func TestValidateMachineSSH(t *testing.T) {
	cases := []struct {
		target string
		ok     bool
	}{
		{"", true},
		{"u@h", true},
		{"h.example.org", true},
		{"tvalis", true},
		{"sariel@tred.example", true},
		{strings.Repeat("h", maxMachineSSH), true},
		{"-oProxyCommand=x", false},
		{"a b", false},
		{"h;rm", false},
		{"$(x)", false},
		{"h&x", false},
		{"h|x", false},
		{"h`x`", false},
		{"h<x>", false},
		{"h(x)", false},
		{"h{x}", false},
		{"h*x", false},
		{"h?x", false},
		{"h!x", false},
		{"h[x]", false},
		{"h#x", false},
		{"h'x", false},
		{`h"x`, false},
		{`h\x`, false},
		{"u@h@x", false},
		{"@h", false},
		{"u@", false},
		{"u@-h", false},
		{strings.Repeat("h", maxMachineSSH+1), false},
	}
	for _, tc := range cases {
		err := ValidateMachineSSH(tc.target)
		if (err == nil) != tc.ok {
			t.Errorf("ValidateMachineSSH(%q) = %v, want ok=%v", tc.target, err, tc.ok)
		}
	}
}

// TestValidateMachineFeral accepts absolute and ~/ paths and refuses relative
// paths, spaces, quotes, backslashes and shell metacharacters.
func TestValidateMachineFeral(t *testing.T) {
	cases := []struct {
		path string
		ok   bool
	}{
		{"", true},
		{"~/bin/feral", true},
		{"/opt/feral", true},
		{"/usr/local/bin/feral-2", true},
		{"bin/feral", false},
		{"~/bin/my feral", false},
		{"~/bin/feral;rm", false},
		{"/opt/a'b", false},
		{`/opt/a"b`, false},
		{`/opt/a\b`, false},
		{"/opt/$(x)", false},
		{"/opt/feral*", false},
		{"~", false},
		{"~user/bin/feral", false},
		{"/" + strings.Repeat("a", maxMachineFeral), false},
	}
	for _, tc := range cases {
		err := ValidateMachineFeral(tc.path)
		if (err == nil) != tc.ok {
			t.Errorf("ValidateMachineFeral(%q) = %v, want ok=%v", tc.path, err, tc.ok)
		}
	}
}

// TestMachineRevalidatesAtUse reads an entry and catches hand edits.
func TestMachineRevalidatesAtUse(t *testing.T) {
	c := &Config{Machines: map[string]Machine{
		"laptop": {SSH: "laptop", Feral: "~/bin/feral", Description: "the laptop"},
		"bad":    {SSH: "-oProxyCommand=x"},
		"rel":    {Feral: "bin/feral"},
	}}
	got, err := c.Machine("laptop")
	if err != nil || got.SSH != "laptop" || got.Feral != "~/bin/feral" || got.Description != "the laptop" {
		t.Fatalf("Machine(laptop) = %+v, %v", got, err)
	}
	if _, err = c.Machine("bad"); err == nil {
		t.Error("Machine(bad) accepted a leading-hyphen ssh target")
	}
	if _, err = c.Machine("rel"); err == nil {
		t.Error("Machine(rel) accepted a relative feral path")
	}
	if _, err = c.Machine("missing"); err == nil ||
		!strings.Contains(err.Error(), "known machines") || !strings.Contains(err.Error(), "laptop") {
		t.Errorf("Machine(missing) = %v, want an error listing laptop", err)
	}
}

// TestThisMachineNamePrefersThisMachine returns the registered spelling, else
// the short hostname.
func TestThisMachineNamePrefersThisMachine(t *testing.T) {
	c := &Config{ThisMachine: "laptop"}
	if got := c.ThisMachineName(); got != "laptop" {
		t.Errorf("ThisMachineName() = %q, want laptop", got)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Skip("no hostname")
	}
	want := host
	if i := strings.IndexByte(host, '.'); i > 0 {
		want = host[:i]
	}
	if got := (&Config{}).ThisMachineName(); got != want {
		t.Errorf("ThisMachineName() with none set = %q, want %q", got, want)
	}
}

// TestOtherMachines skips this machine and machines without ssh, sorts the
// rest, and explains how to set this_machine when it is missing or unknown.
func TestOtherMachines(t *testing.T) {
	c := &Config{
		Machines: map[string]Machine{
			"laptop": {SSH: "laptop"},
			"tvalis": {SSH: "tvalis"},
			"tred":   {SSH: "sariel@tred.example", Feral: "/opt/feral"},
			"local":  {Description: "no ssh"},
		},
		ThisMachine: "laptop",
	}
	got, err := c.OtherMachines()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "tred,tvalis" {
		t.Errorf("OtherMachines() = %v, want [tred tvalis]", got)
	}

	c.ThisMachine = ""
	if _, err = c.OtherMachines(); err == nil ||
		!strings.Contains(err.Error(), "feral config machine set NAME --this") ||
		!strings.Contains(err.Error(), "feral config machine add NAME --this") {
		t.Errorf("OtherMachines() with unset this_machine = %v, want how to set it", err)
	}
	c.ThisMachine = "ghost"
	if _, err = c.OtherMachines(); err == nil ||
		!strings.Contains(err.Error(), "feral config machine set NAME --this") {
		t.Errorf("OtherMachines() with unknown this_machine = %v, want how to set it", err)
	}
}

// TestLoadConfigCopiesMachines verifies config.json's two machine-local keys
// reach the runtime Config.
func TestLoadConfigCopiesMachines(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeTestFile(t, filepath.Join(home, ".config", "feral", "config.json"),
		`{"machines": {"laptop": {}, "tvalis": {"ssh": "tvalis"}}, "this_machine": "laptop", "accounts": []}`)
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ThisMachine != "laptop" || cfg.Machines["tvalis"].SSH != "tvalis" || len(cfg.Machines) != 2 {
		t.Errorf("runtime config machines = %+v, this_machine = %q", cfg.Machines, cfg.ThisMachine)
	}
}
