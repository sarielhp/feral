package cli

import (
	"bytes"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
)

// contactsCall records how a stubbed contacts op was invoked.
type contactsCall struct {
	ran bool
	arg string
}

// fn is the stub hook for the contacts ops that take one string argument.
func (c *contactsCall) fn(_ *cfg_g.Config, arg string) error {
	c.ran = true
	c.arg = arg
	return nil
}

// noArgFn is the stub hook for the contacts ops that take no argument.
func (c *contactsCall) noArgFn(_ *cfg_g.Config) error {
	c.ran = true
	return nil
}

// runContacts drives one contacts subcommand with a stubbed Contacts op, then
// checks the op ran and, when want is non-empty, recorded it as its argument.
func runContacts(t *testing.T, args []string, op ContactOps, call *contactsCall, want string) {
	t.Helper()
	session := &Session{
		Config: &cfg_g.Config{},
		Deps:   Deps{Contacts: op},
	}
	app := InitCLI(session)
	app.Stdout = &bytes.Buffer{}
	app.Stderr = &bytes.Buffer{}

	if err := app.Execute(args); err != nil {
		t.Fatalf("contacts %s failed: %v", args[1], err)
	}
	if !call.ran {
		t.Errorf("expected contacts %s to be called", args[1])
	}
	if want != "" && call.arg != want {
		t.Errorf("expected contacts %s argument %q, got %q", args[1], want, call.arg)
	}
}

func TestContacts_List(t *testing.T) {
	var call contactsCall
	runContacts(t, []string{"contacts", "list", "alice"}, stubContacts{ListFn: call.fn}, &call, "alice")
}

func TestContacts_Search(t *testing.T) {
	var call contactsCall
	runContacts(t, []string{"contacts", "search", "dave mount"}, stubContacts{SearchFn: call.fn}, &call, "dave mount")
}

func TestContacts_ImportMutt(t *testing.T) {
	var call contactsCall
	runContacts(t, []string{"contacts", "import-mutt", "/tmp/aliases"}, stubContacts{ImportMuttFn: call.fn}, &call, "/tmp/aliases")
}

func TestContacts_Sync(t *testing.T) {
	var call contactsCall
	runContacts(t, []string{"contacts", "sync", "work"}, stubContacts{SyncGoogleFn: call.fn}, &call, "work")
}

func TestContacts_Path(t *testing.T) {
	var call contactsCall
	runContacts(t, []string{"contacts", "path"}, stubContacts{PathFn: call.noArgFn}, &call, "")
}

func TestContacts_Suggest(t *testing.T) {
	var call contactsCall
	runContacts(t, []string{"contacts", "suggest", "alice"}, stubContacts{SuggestFn: call.fn}, &call, "alice")
}

func TestContacts_Harvest(t *testing.T) {
	var call contactsCall
	runContacts(t, []string{"contacts", "harvest"}, stubContacts{HarvestFn: call.noArgFn}, &call, "")
}

// runLookup drives `contacts lookup` with args and returns the limit the
// stubbed op was asked for, or -1 if it never ran.
func runLookup(t *testing.T, args ...string) (int, error) {
	t.Helper()
	t.Cleanup(func() { flagLookupLimit, flagLookupAll = contacts.DefaultLookupLimit, false })
	got := -1
	op := stubContacts{LookupFn: func(_ *cfg_g.Config, q string, limit int) error {
		if q != "dror" {
			t.Errorf("query = %q, want dror", q)
		}
		got = limit
		return nil
	}}
	app := InitCLI(&Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: t.TempDir(), CacheRoot: t.TempDir()}}, Deps: Deps{Contacts: op}})
	app.Stdout = &bytes.Buffer{}
	app.Stderr = &bytes.Buffer{}
	err := app.Execute(append([]string{"contacts", "lookup"}, args...))
	return got, err
}

func TestContactsLookupLimit(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"dror"}, contacts.DefaultLookupLimit},
		{[]string{"-a", "dror"}, 0},
		{[]string{"--all", "-n", "3", "dror"}, 0},
		{[]string{"-n", "25", "dror"}, 25},
	} {
		got, err := runLookup(t, tc.args...)
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if got != tc.want {
			t.Errorf("%v: limit %d, want %d", tc.args, got, tc.want)
		}
	}
}

func TestContactsLookupRefusesZeroLimit(t *testing.T) {
	got, err := runLookup(t, "-n", "0", "dror")
	if err == nil || got != -1 {
		t.Errorf("-n 0: err %v, ran with %d; want an error and no lookup", err, got)
	}
}

func TestContactsCheckPassesFix(t *testing.T) {
	for _, tc := range []struct {
		args []string
		fix  bool
	}{
		{[]string{"contacts", "check"}, false},
		{[]string{"contacts", "check", "--fix"}, true},
	} {
		ran, got := false, false
		op := stubContacts{CheckFn: func(_ *cfg_g.Config, fix bool) error {
			ran, got = true, fix
			return nil
		}}
		app := InitCLI(&Session{Config: &cfg_g.Config{}, Deps: Deps{Contacts: op}})
		app.Stdout, app.Stderr = &bytes.Buffer{}, &bytes.Buffer{}
		if err := app.Execute(tc.args); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if !ran || got != tc.fix {
			t.Errorf("%v: ran %v with fix %v, want fix %v", tc.args, ran, got, tc.fix)
		}
	}
}
