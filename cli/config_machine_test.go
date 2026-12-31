package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
)

func machineSession(t *testing.T, config string) (*Session, string, *bytes.Buffer) {
	t.Helper()
	stubSSHSelf(t)
	dir := t.TempDir()
	if config == "" {
		config = `{"accounts": []}`
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	buf := &bytes.Buffer{}
	session := &Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: dir}}, Out: buf, Err: buf}
	t.Cleanup(func() {
		cfg_g.ForbidConfigWrites(false)
		app.FlagDryRun, app.FlagReadOnly = false, false
		flagMachineSSH, flagMachineFeral, flagMachineDescription = "", "", ""
		flagMachineThis = false
	})
	return session, path, buf
}

func readMachines(t *testing.T, path string) (map[string]cfg_g.Machine, string) {
	t.Helper()
	fc, err := cfg_g.LoadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fc.Machines, fc.ThisMachine
}

func TestConfigMachineAddSetRm(t *testing.T) {
	session, path, buf := machineSession(t, "")
	if err := execAccounts(t, session, "config", "machine", "add", "tvalis",
		"--ssh", "tvalis", "--feral", "/opt/feral", "--description", "office", "--this"); err != nil {
		t.Fatalf("%v\n%s", err, buf)
	}
	machines, this := readMachines(t, path)
	want := cfg_g.Machine{SSH: "tvalis", Feral: "/opt/feral", Description: "office"}
	if machines["tvalis"] != want || this != "tvalis" {
		t.Fatalf("after add: tvalis = %+v, this_machine = %q", machines["tvalis"], this)
	}
	if err := execAccounts(t, session, "config", "machine", "add", "tvalis", "--ssh", "other"); err == nil {
		t.Fatal("a duplicate machine name was accepted")
	}
	if err := execAccounts(t, session, "config", "machine", "add", "laptop"); err != nil {
		t.Fatalf("adding a machine with no ssh: %v\n%s", err, buf)
	}
	if err := execAccounts(t, session, "config", "machine", "set", "tvalis", "--description", "desk"); err != nil {
		t.Fatalf("set description: %v\n%s", err, buf)
	}
	machines, _ = readMachines(t, path)
	if got := machines["tvalis"]; got.SSH != "tvalis" || got.Feral != "/opt/feral" || got.Description != "desk" {
		t.Errorf("set without --ssh changed other fields: %+v", got)
	}
	if err := execAccounts(t, session, "config", "machine", "set", "tvalis", "--ssh", ""); err != nil {
		t.Fatalf("clear ssh: %v\n%s", err, buf)
	}
	machines, _ = readMachines(t, path)
	if machines["tvalis"].SSH != "" {
		t.Errorf("set --ssh \"\" left ssh = %q", machines["tvalis"].SSH)
	}
	if err := execAccounts(t, session, "config", "machine", "set", "laptop", "--this"); err != nil {
		t.Fatalf("set --this: %v\n%s", err, buf)
	}
	if _, this = readMachines(t, path); this != "laptop" {
		t.Errorf("this_machine = %q, want laptop", this)
	}
	if err := execAccounts(t, session, "config", "machine", "set", "nosuch", "--ssh", "x"); err == nil {
		t.Error("set of an unknown machine was accepted")
	}
	if err := execAccounts(t, session, "config", "machine", "rm", "nosuch"); err == nil {
		t.Error("rm of an unknown machine was accepted")
	}
	buf.Reset()
	if err := execAccounts(t, session, "config", "machine", "rm", "laptop"); err != nil {
		t.Fatalf("rm: %v\n%s", err, buf)
	}
	machines, this = readMachines(t, path)
	if _, exists := machines["laptop"]; exists {
		t.Error("rm left the machine registered")
	}
	if this != "" {
		t.Errorf("rm of this machine left this_machine = %q", this)
	}
	if !strings.Contains(buf.String(), "this_machine") || !strings.Contains(buf.String(), "cleared") {
		t.Errorf("rm of this machine did not say this_machine was cleared:\n%s", buf)
	}
}

func TestConfigMachineRefusesBadFields(t *testing.T) {
	session, path, _ := machineSession(t, "")
	for _, args := range [][]string{
		{"config", "machine", "add", "default"},
		{"config", "machine", "add", "tvalis", "--ssh", "-oProxyCommand=x"},
		{"config", "machine", "add", "tvalis", "--feral", "bin/feral"},
	} {
		if err := execAccounts(t, session, args...); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
	machines, this := readMachines(t, path)
	if len(machines) != 0 || this != "" {
		t.Errorf("a refused add wrote %+v, this_machine %q", machines, this)
	}
}

func TestConfigMachineReadOnlyAllowed(t *testing.T) {
	session, path, buf := machineSession(t, "")
	if err := execAccounts(t, session, "--read-only", "config", "machine", "add", "laptop", "--this"); err != nil {
		t.Fatalf("--read-only add: %v\n%s", err, buf)
	}
	machines, this := readMachines(t, path)
	if _, ok := machines["laptop"]; !ok || this != "laptop" {
		t.Errorf("--read-only did not record the machine: %+v, %q", machines, this)
	}
}

func TestConfigMachineDryRunWritesNothing(t *testing.T) {
	config := `{"accounts": [], "machines": {"tvalis": {"ssh": "tvalis"}}, "this_machine": "tvalis"}`
	for _, args := range [][]string{
		{"config", "machine", "add", "laptop", "--ssh", "laptop"},
		{"config", "machine", "set", "tvalis", "--ssh", ""},
		{"config", "machine", "rm", "tvalis"},
	} {
		session, path, buf := machineSession(t, config)
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = execAccounts(t, session, append([]string{"--dry-run"}, args...)...); err != nil {
			t.Fatalf("--dry-run %v: %v\n%s", args, err, buf)
		}
		if !strings.Contains(buf.String(), "Would") {
			t.Errorf("--dry-run %v did not say what it would do:\n%s", args, buf)
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Errorf("--dry-run %v changed config.json", args)
		}
	}
}

func TestConfigMachineWarnsLocalSSHTarget(t *testing.T) {
	const localWarning = `warning: machine "tred" (ssh tred) leads to this machine (192.168.1.230); contacts alias sync will skip it`
	setConfig := `{"accounts": [], "machines": {"red": {}, "tred": {"ssh": "old.example"}}, "this_machine": "red"}`
	t.Run("add local target warns and saves", func(t *testing.T) {
		session, path, buf := machineSession(t, "")
		stubSSHTargets(t, map[string]string{"tred": "192.168.1.230"})
		if err := execAccounts(t, session, "config", "machine", "add", "tred", "--ssh", "tred"); err != nil {
			t.Fatalf("add: %v\n%s", err, buf)
		}
		if !strings.Contains(buf.String(), localWarning) {
			t.Errorf("missing warning:\n%s", buf)
		}
		machines, _ := readMachines(t, path)
		if machines["tred"].SSH != "tred" {
			t.Errorf("add saved %+v, want ssh tred", machines["tred"])
		}
	})
	t.Run("add remote target prints no warning", func(t *testing.T) {
		session, path, buf := machineSession(t, "")
		stubSSHTargets(t, nil)
		if err := execAccounts(t, session, "config", "machine", "add", "tred", "--ssh", "tred"); err != nil {
			t.Fatalf("add: %v\n%s", err, buf)
		}
		if strings.Contains(buf.String(), "warning:") {
			t.Errorf("remote target warned:\n%s", buf)
		}
		machines, _ := readMachines(t, path)
		if machines["tred"].SSH != "tred" {
			t.Errorf("add saved %+v, want ssh tred", machines["tred"])
		}
	})
	t.Run("add this machine prints no warning", func(t *testing.T) {
		session, path, buf := machineSession(t, "")
		stubSSHTargets(t, map[string]string{"tred": "192.168.1.230"})
		if err := execAccounts(t, session, "config", "machine", "add", "tred", "--ssh", "tred", "--this"); err != nil {
			t.Fatalf("add --this: %v\n%s", err, buf)
		}
		if strings.Contains(buf.String(), "warning:") {
			t.Errorf("this_machine warned:\n%s", buf)
		}
		machines, this := readMachines(t, path)
		if machines["tred"].SSH != "tred" || this != "tred" {
			t.Errorf("add --this saved %+v, this_machine %q", machines["tred"], this)
		}
	})
	t.Run("set local target warns and saves", func(t *testing.T) {
		session, path, buf := machineSession(t, setConfig)
		stubSSHTargets(t, map[string]string{"tred": "192.168.1.230"})
		if err := execAccounts(t, session, "config", "machine", "set", "tred", "--ssh", "tred"); err != nil {
			t.Fatalf("set: %v\n%s", err, buf)
		}
		if !strings.Contains(buf.String(), localWarning) {
			t.Errorf("missing warning:\n%s", buf)
		}
		machines, _ := readMachines(t, path)
		if machines["tred"].SSH != "tred" {
			t.Errorf("set saved %+v, want ssh tred", machines["tred"])
		}
	})
	t.Run("set kept local target warns", func(t *testing.T) {
		localConfig := `{"accounts": [], "machines": {"red": {}, "tred": {"ssh": "tred"}}, "this_machine": "red"}`
		session, _, buf := machineSession(t, localConfig)
		stubSSHTargets(t, map[string]string{"tred": "192.168.1.230"})
		if err := execAccounts(t, session, "config", "machine", "set", "tred", "--description", "office"); err != nil {
			t.Fatalf("set description: %v\n%s", err, buf)
		}
		if !strings.Contains(buf.String(), localWarning) {
			t.Errorf("missing warning for kept target:\n%s", buf)
		}
	})
	t.Run("set remote target prints no warning", func(t *testing.T) {
		session, path, buf := machineSession(t, setConfig)
		stubSSHTargets(t, nil)
		if err := execAccounts(t, session, "config", "machine", "set", "tred", "--ssh", "tred.example"); err != nil {
			t.Fatalf("set: %v\n%s", err, buf)
		}
		if strings.Contains(buf.String(), "warning:") {
			t.Errorf("remote target warned:\n%s", buf)
		}
		machines, _ := readMachines(t, path)
		if machines["tred"].SSH != "tred.example" {
			t.Errorf("set saved %+v, want ssh tred.example", machines["tred"])
		}
	})
	t.Run("set this machine prints no warning", func(t *testing.T) {
		localConfig := `{"accounts": [], "machines": {"red": {}, "tred": {"ssh": "tred"}}, "this_machine": "red"}`
		session, path, buf := machineSession(t, localConfig)
		stubSSHTargets(t, map[string]string{"tred": "192.168.1.230"})
		if err := execAccounts(t, session, "config", "machine", "set", "tred", "--this"); err != nil {
			t.Fatalf("set --this: %v\n%s", err, buf)
		}
		if strings.Contains(buf.String(), "warning:") {
			t.Errorf("this_machine warned:\n%s", buf)
		}
		_, this := readMachines(t, path)
		if this != "tred" {
			t.Errorf("this_machine = %q, want tred", this)
		}
	})
	t.Run("dry run still warns", func(t *testing.T) {
		session, path, buf := machineSession(t, "")
		stubSSHTargets(t, map[string]string{"tred": "192.168.1.230"})
		if err := execAccounts(t, session, "--dry-run", "config", "machine", "add", "tred", "--ssh", "tred"); err != nil {
			t.Fatalf("dry-run add: %v\n%s", err, buf)
		}
		if !strings.Contains(buf.String(), localWarning) {
			t.Errorf("dry-run missing warning:\n%s", buf)
		}
		if machines, _ := readMachines(t, path); len(machines) != 0 {
			t.Errorf("dry-run wrote machines: %+v", machines)
		}
	})
}

func TestConfigMachineList(t *testing.T) {
	config := `{"accounts": [], "machines": {
		"tvalis": {"ssh": "tvalis", "description": "office"},
		"laptop": {"description": "here"},
		"tred": {"ssh": "sariel@tred.example"}}, "this_machine": "laptop"}`
	session, _, buf := machineSession(t, config)
	if err := execAccounts(t, session, "config", "machine", "list"); err != nil {
		t.Fatalf("%v\n%s", err, buf)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("list lines = %q, want 3", lines)
	}
	if !strings.Contains(lines[0], "laptop") || !strings.Contains(lines[0], "*") ||
		!strings.Contains(lines[0], "here") || !strings.Contains(lines[0], "-") {
		t.Errorf("this machine line = %q", lines[0])
	}
	if !strings.Contains(lines[1], "tred") || !strings.Contains(lines[1], "sariel@tred.example") ||
		strings.Contains(lines[1], "*") {
		t.Errorf("tred line = %q", lines[1])
	}
	if !strings.Contains(lines[2], "tvalis") || !strings.Contains(lines[2], "office") || !strings.Contains(lines[2], "tvalis") {
		t.Errorf("tvalis line = %q", lines[2])
	}

	empty, _, emptyBuf := machineSession(t, "")
	if err := execAccounts(t, empty, "config", "machine", "ls"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(emptyBuf.String(), "feral config machine add") {
		t.Errorf("empty list does not say how to add a machine:\n%s", emptyBuf)
	}
}

// The CLI start sets the contacts stamp host from this_machine.
func TestCLISetsStampHostFromThisMachine(t *testing.T) {
	session, _, buf := machineSession(t,
		`{"accounts": [], "machines": {"desk": {}}, "this_machine": "desk"}`)
	session.Config.ThisMachine = "desk"
	if err := execAccounts(t, session, "config", "machine", "list"); err != nil {
		t.Fatalf("%v\n%s", err, buf)
	}
	path := filepath.Join(session.Config.ConfigDir, "contacts.json")
	book := &contacts.Book{Contacts: []contacts.Contact{{
		ID: "manual:ann@x.example", Name: "Ann", Emails: []string{"ann@x.example"}, Source: contacts.SourceManual,
	}}}
	if err := contacts.SaveBook(path, book); err != nil {
		t.Fatal(err)
	}
	if _, err := contacts.Update(path, func(*contacts.Book) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := contacts.Update(path, func(b *contacts.Book) error {
		_, _, err := contacts.SetAlias(b, "ann@x.example", "Ann", "", "annie")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	saved, err := contacts.LoadBook(path)
	if err != nil {
		t.Fatal(err)
	}
	if host := saved.AliasStamps.Entries["annie"].Host; host != "desk" {
		t.Errorf("stamp host = %q, want desk", host)
	}
	t.Cleanup(func() {
		host, err := os.Hostname()
		if err != nil {
			return
		}
		if i := strings.IndexByte(host, '.'); i > 0 {
			host = host[:i]
		}
		contacts.SetStampHost(host)
	})
}
