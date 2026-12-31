package cli

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
)

// aliasSession is a session over a temporary contacts book holding book,
// with separate stdout and status buffers.
func aliasSession(t *testing.T, book *contacts.Book) (*Session, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: dir, CacheRoot: dir}}
	if err := contacts.SaveBook(contacts.DefaultPath(cfg), book); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	session := &Session{Config: cfg, Out: &out, Err: &errBuf}
	t.Cleanup(func() {
		app.FlagDryRun, app.FlagReadOnly, app.FlagJSON = false, false, false
		cfg_g.ForbidConfigWrites(false)
		flagContactAliasName, flagContactAliasRenameOld = "", false
		flagContactAliasForce = false
		flagAliasLogN = defaultAliasLogLimit
		flagLookupLimit, flagLookupAll = contacts.DefaultLookupLimit, false
	})
	return session, &out, &errBuf
}

func execAlias(t *testing.T, session *Session, args ...string) error {
	t.Helper()
	app.FlagDryRun, app.FlagReadOnly, app.FlagJSON = false, false, false
	flagContactAliasName, flagContactAliasRenameOld = "", false
	flagContactAliasForce = false
	flagAliasLogN = defaultAliasLogLimit
	cliApp := InitCLI(session)
	cliApp.Stdout, cliApp.Stderr = session.Out, session.Err
	return cliApp.Execute(args)
}

func aliasBookWithDrorAndBob() *contacts.Book {
	book := contacts.NewBook()
	book.Contacts = []contacts.Contact{
		{ID: "1", Name: "Dror Cohen", Emails: []string{"dror@example.com"}, Aliases: []string{"dror"}, Source: "manual"},
		{ID: "2", Name: "Bob Brown", Emails: []string{"bob@example.com"}, Source: "manual"},
	}
	return book
}

func savedBook(t *testing.T, session *Session) *contacts.Book {
	t.Helper()
	book, err := contacts.LoadBook(contacts.DefaultPath(session.Config))
	if err != nil {
		t.Fatal(err)
	}
	return book
}

func TestContactsAliasSet_AddByAddress(t *testing.T) {
	session, _, errBuf := aliasSession(t, aliasBookWithDrorAndBob())
	if err := execAlias(t, session, "contacts", "alias", "set", "bob@example.com", "bobby"); err != nil {
		t.Fatalf("set: %v\n%s", err, errBuf)
	}
	if got := contacts.FindByAddress(savedBook(t, session), "bob@example.com"); got == nil || !reflect.DeepEqual(got.Aliases, []string{"bobby"}) {
		t.Fatalf("Bob after set = %+v, want [bobby]", got)
	}
	if !strings.Contains(errBuf.String(), `Alias "bobby" saved for bob@example.com`) {
		t.Errorf("output = %q, want what was done", errBuf)
	}

	// An address no contact holds yet gains a manual contact, named by --name.
	session2, _, errBuf2 := aliasSession(t, aliasBookWithDrorAndBob())
	if err := execAlias(t, session2, "contacts", "alias", "set", "carol@example.com", "carol", "--name", "Carol Chen"); err != nil {
		t.Fatalf("set new: %v\n%s", err, errBuf2)
	}
	carol := contacts.FindByAddress(savedBook(t, session2), "carol@example.com")
	if carol == nil || carol.Name != "Carol Chen" || !reflect.DeepEqual(carol.Aliases, []string{"carol"}) {
		t.Fatalf("created contact = %+v", carol)
	}
	if !strings.Contains(errBuf2.String(), "(new contact)") {
		t.Errorf("output = %q, want the new contact said", errBuf2)
	}
}

func TestContactsAliasSet_RenameByAlias(t *testing.T) {
	book := aliasBookWithDrorAndBob()
	book.Contacts[1].Aliases = []string{"bob"}
	session, _, errBuf := aliasSession(t, book)
	if err := execAlias(t, session, "contacts", "alias", "set", "bob", "bobby"); err != nil {
		t.Fatalf("set by alias: %v\n%s", err, errBuf)
	}
	if got := contacts.FindByAddress(savedBook(t, session), "bob@example.com"); got == nil || !reflect.DeepEqual(got.Aliases, []string{"bobby"}) {
		t.Fatalf("Bob after rename-by-alias = %+v, want [bobby]", got)
	}
	if !strings.Contains(errBuf.String(), `Alias "bob" renamed to "bobby" for bob@example.com`) {
		t.Errorf("output = %q", errBuf)
	}
}

func TestContactsAliasSet_CollisionErrorText(t *testing.T) {
	session, _, _ := aliasSession(t, aliasBookWithDrorAndBob())
	path := contacts.DefaultPath(session.Config)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	err = execAlias(t, session, "contacts", "alias", "set", "bob@example.com", "dror")
	want := `"dror" already names Dror Cohen <dror@example.com>; use --rename-old to rename theirs to "dror_old"`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("a colliding set rewrote contacts.json")
	}
}

func TestContactsAliasSet_RenameOld(t *testing.T) {
	session, _, errBuf := aliasSession(t, aliasBookWithDrorAndBob())
	if err := execAlias(t, session, "contacts", "alias", "set", "bob@example.com", "dror", "--rename-old"); err != nil {
		t.Fatalf("set --rename-old: %v\n%s", err, errBuf)
	}
	book := savedBook(t, session)
	if got := contacts.FindByAddress(book, "bob@example.com"); got == nil || !reflect.DeepEqual(got.Aliases, []string{"dror"}) {
		t.Errorf("Bob after = %+v, want [dror]", got)
	}
	if got := contacts.FindByAddress(book, "dror@example.com"); got == nil || !reflect.DeepEqual(got.Aliases, []string{"dror_old"}) {
		t.Errorf("Dror after = %+v, want [dror_old]", got)
	}
	if !strings.Contains(errBuf.String(), `Dror Cohen's alias renamed to "dror_old"`) {
		t.Errorf("output = %q, want the displacement said", errBuf)
	}
}

func TestContactsAliasRm_RemovesAlias(t *testing.T) {
	session, _, errBuf := aliasSession(t, aliasBookWithDrorAndBob())
	if err := execAlias(t, session, "contacts", "alias", "rm", "dror"); err != nil {
		t.Fatalf("rm: %v\n%s", err, errBuf)
	}
	if got := contacts.FindByAddress(savedBook(t, session), "dror@example.com"); got == nil || len(got.Aliases) != 0 {
		t.Fatalf("Dror after rm = %+v, want no aliases", got)
	}
	if !strings.Contains(errBuf.String(), `Alias "dror" removed from dror@example.com`) {
		t.Errorf("output = %q", errBuf)
	}
	if err := execAlias(t, session, "contacts", "alias", "rm", "nobody"); err == nil || !strings.Contains(err.Error(), `no contact answers to "nobody"`) {
		t.Errorf("rm of an unknown alias err = %v", err)
	}
}

func TestContactsAlias_DryRunWritesNothing(t *testing.T) {
	for _, args := range [][]string{
		{"contacts", "alias", "set", "bob@example.com", "bobby"},
		{"contacts", "alias", "rm", "dror"},
	} {
		session, _, _ := aliasSession(t, aliasBookWithDrorAndBob())
		path := contacts.DefaultPath(session.Config)
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		err = execAlias(t, session, append([]string{"--dry-run"}, args...)...)
		if err == nil || !strings.Contains(err.Error(), "refused under --dry-run") {
			t.Fatalf("%v: err = %v, want a dry-run refusal", args, err)
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Errorf("%v under --dry-run rewrote contacts.json", args)
		}
	}
}

func TestContactsAliasSet_ReadOnlyStillSaves(t *testing.T) {
	session, _, errBuf := aliasSession(t, aliasBookWithDrorAndBob())
	if err := execAlias(t, session, "--read-only", "contacts", "alias", "set", "bob@example.com", "bobby"); err != nil {
		t.Fatalf("set under --read-only: %v\n%s", err, errBuf)
	}
	if got := contacts.FindByAddress(savedBook(t, session), "bob@example.com"); got == nil || !reflect.DeepEqual(got.Aliases, []string{"bobby"}) {
		t.Fatalf("Bob after read-only set = %+v, want [bobby]", got)
	}
}

func TestContactsLookup_PrintsAliasHint(t *testing.T) {
	session, _, errBuf := aliasSession(t, aliasBookWithDrorAndBob())
	session.Deps.Contacts = stubContacts{LookupFn: func(*cfg_g.Config, string, int) error { return nil }}
	if err := execAlias(t, session, "contacts", "lookup", "dror"); err != nil {
		t.Fatal(err)
	}
	want := "edit: feral contacts alias set dror <new>\n"
	if errBuf.String() != want {
		t.Fatalf("stderr = %q, want the one hint line %q", errBuf, want)
	}
	// A substring that is not exactly the alias gets no hint.
	errBuf.Reset()
	if err := execAlias(t, session, "contacts", "lookup", "dro"); err != nil {
		t.Fatal(err)
	}
	if errBuf.Len() != 0 {
		t.Errorf("a substring lookup hinted: %q", errBuf)
	}
}

func TestContactsLookup_NoHintWithJSON(t *testing.T) {
	session, out, errBuf := aliasSession(t, aliasBookWithDrorAndBob())
	if err := execAlias(t, session, "--json", "contacts", "lookup", "dror"); err != nil {
		t.Fatalf("json lookup: %v\n%s", err, errBuf)
	}
	if strings.Contains(errBuf.String(), "edit: feral contacts alias set") {
		t.Errorf("--json printed the hint on stderr: %q", errBuf)
	}
	if !strings.Contains(out.String(), "dror@example.com") {
		t.Errorf("json listing = %q, want Dror's card", out)
	}
}
