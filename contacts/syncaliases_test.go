package contacts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
)

// aliasMachine is one machine's configuration directory, with a book.
type aliasMachine struct {
	t   *testing.T
	dir string
}

func newAliasMachine(t *testing.T, book ...Contact) aliasMachine {
	t.Helper()
	m := aliasMachine{t: t, dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(m.dir, "config.json"), []byte(`{"format":1,"accounts":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m.save(&Book{Contacts: book})
	return m
}

func (m aliasMachine) path() string { return filepath.Join(m.dir, "contacts.json") }

func (m aliasMachine) save(b *Book) {
	m.t.Helper()
	if err := SaveBook(m.path(), b); err != nil {
		m.t.Fatal(err)
	}
}

func (m aliasMachine) book() *Book {
	m.t.Helper()
	b, err := LoadBook(m.path())
	if err != nil {
		m.t.Fatal(err)
	}
	return b
}

func (m aliasMachine) change(edit func(*Book)) {
	m.t.Helper()
	b := m.book()
	edit(b)
	m.save(b)
}

func (m aliasMachine) sync(syncDir string, opts cfg_g.SyncOptions) cfg_g.SyncReport {
	m.t.Helper()
	opts.Aliases = AliasSync{Path: m.path()}
	rep, err := cfg_g.SyncConfig(m.dir, syncDir, opts)
	if err != nil {
		m.t.Fatalf("SyncConfig: %v", err)
	}
	return rep
}

// holder is the contact answering to alias, by its primary address.
func (m aliasMachine) holder(alias string) []string {
	m.t.Helper()
	var out []string
	for _, c := range m.book().Contacts {
		if slices.ContainsFunc(c.Aliases, func(a string) bool { return strings.EqualFold(a, alias) }) {
			out = append(out, c.PrimaryEmail())
		}
	}
	return out
}

// pairWithAlias meets A, whose bob is Mirko, and B, which has no aliases.
func pairWithAlias(t *testing.T, bBook ...Contact) (a, b aliasMachine, syncDir string) {
	t.Helper()
	syncDir = t.TempDir()
	a = newAliasMachine(t, Contact{ID: "manual:mirko@zagreb.example", Name: "Mirko Žužić",
		Emails: []string{"mirko@zagreb.example", "mz@split.example"}, Aliases: []string{"bob"}, Source: "manual"})
	a.sync(syncDir, cfg_g.SyncOptions{Init: true})
	b = newAliasMachine(t, bBook...)
	b.sync(syncDir, cfg_g.SyncOptions{Init: true})
	return a, b, syncDir
}

func TestAliasSync_AnAliasArrivesAndIsStable(t *testing.T) {
	a, b, syncDir := pairWithAlias(t)
	if got := b.holder("bob"); !slices.Equal(got, []string{"mirko@zagreb.example"}) {
		t.Fatalf("B's bob = %v", got)
	}
	if c := FindByAddress(b.book(), "mirko@zagreb.example"); c == nil || c.Name != "Mirko Žužić" {
		t.Fatalf("B's new contact = %+v; want the name as a hint", c)
	}
	for _, m := range []aliasMachine{a, b, a} {
		if rep := m.sync(syncDir, cfg_g.SyncOptions{}); len(rep.Imported)+len(rep.Exported) > 0 {
			t.Fatalf("a settled sync moved %v / %v", rep.Imported, rep.Exported)
		}
	}
}

// B's own contact for the person holds the address under another primary
// and another name: the alias attaches to it, and neither difference is
// read as an edit afterwards.
func TestAliasSync_AnotherPrimaryOrNameIsNotAnEdit(t *testing.T) {
	a, b, syncDir := pairWithAlias(t, Contact{ID: "google:people/1", Name: "M. Žužić",
		Emails: []string{"mz@split.example", "mirko@zagreb.example"}, Source: "google"})
	if got := b.holder("bob"); !slices.Equal(got, []string{"mz@split.example"}) {
		t.Fatalf("B's bob = %v; want B's own contact", got)
	}
	if n := len(b.book().Contacts); n != 1 {
		t.Fatalf("B has %d contacts; want its own one", n)
	}
	for _, m := range []aliasMachine{b, a, b} {
		if rep := m.sync(syncDir, cfg_g.SyncOptions{}); len(rep.Imported)+len(rep.Exported) > 0 {
			t.Fatalf("a settled sync moved %v / %v", rep.Imported, rep.Exported)
		}
	}
}

// A spelling change is an edit of one alias, not an add and a delete: B
// ends with the new spelling, once.
func TestAliasSync_ARespellingTravels(t *testing.T) {
	a, b, syncDir := pairWithAlias(t)
	a.change(func(bk *Book) { bk.Contacts[0].Aliases = []string{"Bob"} })
	a.sync(syncDir, cfg_g.SyncOptions{})
	b.sync(syncDir, cfg_g.SyncOptions{})
	c := FindByAddress(b.book(), "mirko@zagreb.example")
	if c == nil || !slices.Equal(c.Aliases, []string{"Bob"}) {
		t.Fatalf("B's contact = %+v; want the alias Bob once", c)
	}
}

func TestAliasSync_ARemovalTravels(t *testing.T) {
	a, b, syncDir := pairWithAlias(t)
	a.change(func(bk *Book) { bk.Contacts[0].Aliases = nil })
	a.sync(syncDir, cfg_g.SyncOptions{})
	b.sync(syncDir, cfg_g.SyncOptions{})
	if got := b.holder("bob"); len(got) != 0 {
		t.Fatalf("B's bob = %v; A removed it", got)
	}
}

// An alias a contact here already answers to -- a source nickname -- is
// refused, held, and met again; the book is unchanged and B does not export
// the alias's removal.
func TestAliasSync_ARefusedAliasIsHeld(t *testing.T) {
	syncDir := t.TempDir()
	a := newAliasMachine(t, Contact{ID: "manual:mirko@zagreb.example", Emails: []string{"mirko@zagreb.example"},
		Aliases: []string{"bob"}, Source: "manual"})
	a.sync(syncDir, cfg_g.SyncOptions{Init: true})
	b := newAliasMachine(t, Contact{ID: "google:people/2", Name: "Đurđica", Emails: []string{"durdica@osijek.example"},
		Nicknames: []string{"bob"}, Source: "google"})
	for range 2 {
		rep := b.sync(syncDir, cfg_g.SyncOptions{Init: true})
		if !slices.ContainsFunc(rep.Skipped, func(s string) bool { return strings.HasPrefix(s, "alias bob: ") }) {
			t.Fatalf("skipped = %v; want bob held", rep.Skipped)
		}
	}
	if FindByAddress(b.book(), "mirko@zagreb.example") != nil {
		t.Fatal("a refused alias created a contact")
	}
	data, err := os.ReadFile(filepath.Join(syncDir, cfg_g.SyncAliasesFile))
	if err != nil || !strings.Contains(string(data), "mirko@zagreb.example") {
		t.Fatalf("sync_dir lost A's alias: %s, %v", data, err)
	}
}

// One alias given two addresses is a conflict at the path the report
// prints, a dot in the alias included, and --take settles it.
func TestAliasSync_TwoAddressesAreAConflict(t *testing.T) {
	syncDir := t.TempDir()
	mk := func(addr string) Contact {
		return Contact{ID: "manual:" + addr, Emails: []string{addr}, Aliases: []string{"j.doe"}, Source: "manual"}
	}
	a := newAliasMachine(t, mk("jd@one.example"))
	a.sync(syncDir, cfg_g.SyncOptions{Init: true})
	b := newAliasMachine(t, mk("jd@two.example"))
	rep := b.sync(syncDir, cfg_g.SyncOptions{Init: true})
	if len(rep.Conflicts) != 1 || rep.Conflicts[0].Path != "aliases.json:j.doe" {
		t.Fatalf("conflicts = %+v", rep.Conflicts)
	}
	b.sync(syncDir, cfg_g.SyncOptions{Take: map[string]cfg_g.SyncSide{rep.Conflicts[0].Path: cfg_g.SyncRemote}})
	if got := b.holder("j.doe"); !slices.Equal(got, []string{"jd@one.example"}) {
		t.Fatalf("B's j.doe = %v; want A's address", got)
	}
}

// Under --dry-run an arriving alias is reported and the book, its lock and
// sync_dir are untouched.
func TestAliasSync_DryRunWritesNothing(t *testing.T) {
	syncDir := t.TempDir()
	a := newAliasMachine(t, Contact{ID: "manual:mirko@zagreb.example", Emails: []string{"mirko@zagreb.example"},
		Aliases: []string{"bob"}, Source: "manual"})
	a.sync(syncDir, cfg_g.SyncOptions{Init: true})
	b := newAliasMachine(t)
	before, _ := os.ReadFile(b.path())
	cfg_g.ForbidConfigWrites(true)
	defer cfg_g.ForbidConfigWrites(false)
	rep := b.sync(syncDir, cfg_g.SyncOptions{Init: true})
	if !slices.ContainsFunc(rep.Imported, func(s string) bool { return strings.HasPrefix(s, "aliases.json") }) {
		t.Errorf("imported = %v; want the alias", rep.Imported)
	}
	after, _ := os.ReadFile(b.path())
	if string(before) != string(after) {
		t.Error("--dry-run changed the book")
	}
	if _, err := os.Stat(b.path() + ".lock"); err == nil {
		t.Error("--dry-run took the book's lock")
	}
}

// Only the aliases the user gave travel: not a source's nicknames, not a
// group's.
func TestAliasSync_ViewHoldsOnlyUserAliases(t *testing.T) {
	m := newAliasMachine(t,
		Contact{ID: "google:people/3", Emails: []string{"taro@tokyo.example"}, Nicknames: []string{"taro"}, Source: "google"},
		Contact{ID: GroupID("mutt", "team"), Emails: []string{"a@x.example", "b@x.example"}, Aliases: []string{"team"}, Source: "mutt"},
		Contact{ID: "manual:noa@haifa.example", Emails: []string{"noa@haifa.example"}, Aliases: []string{"Noa"}, Source: "manual"})
	view, err := AliasSync{Path: m.path()}.View(nil)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(view)
	if want := `{"noa":{"address":"noa@haifa.example","alias":"Noa"}}`; string(data) != want {
		t.Fatalf("view = %s; want %s", data, want)
	}
}

// A removes its last alias while B adds another: no conflict over the
// whole list -- both end with B's alone.
func TestAliasSync_RemovingTheLastAliasIsNotAWholeFileConflict(t *testing.T) {
	a, b, syncDir := pairWithAlias(t)
	a.change(func(bk *Book) { bk.Contacts[0].Aliases = nil })
	a.sync(syncDir, cfg_g.SyncOptions{})
	b.change(func(bk *Book) {
		bk.Contacts = append(bk.Contacts, Contact{ID: "manual:carol@lyon.example", Emails: []string{"carol@lyon.example"},
			Aliases: []string{"carol"}, Source: "manual"})
	})
	if rep := b.sync(syncDir, cfg_g.SyncOptions{}); len(rep.Conflicts) != 0 {
		t.Fatalf("conflicts = %+v; want none", rep.Conflicts)
	}
	a.sync(syncDir, cfg_g.SyncOptions{})
	for _, m := range []aliasMachine{a, b} {
		if bob, carol := m.holder("bob"), m.holder("carol"); len(bob) != 0 || !slices.Equal(carol, []string{"carol@lyon.example"}) {
			t.Errorf("bob %v, carol %v; want carol alone", bob, carol)
		}
	}
}

// A displaced rename -- Mirko's bob becomes bob_old while Dror takes bob --
// travels as two ordinary key edits (bob changes address, bob_old is added),
// not as a deletion plus an unrelated addition that conflicts: B ends with
// both holders swapped and no conflict.
func TestAliasSync_ADisplacedRenameTravelsAsEdits(t *testing.T) {
	a, b, syncDir := pairWithAlias(t)
	book := a.book()
	_, _, renamedTo, err := SetAliasDisplacing(book, "dror@haifa.example", "Dror Cohen", "", "bob")
	if err != nil {
		t.Fatal(err)
	}
	if renamedTo != "bob_old" {
		t.Fatalf("renamedTo = %q, want bob_old", renamedTo)
	}
	a.save(book)
	a.sync(syncDir, cfg_g.SyncOptions{})
	if rep := b.sync(syncDir, cfg_g.SyncOptions{}); len(rep.Conflicts) != 0 {
		t.Fatalf("conflicts = %+v; want none", rep.Conflicts)
	}
	if got := b.holder("bob"); !slices.Equal(got, []string{"dror@haifa.example"}) {
		t.Errorf("B's bob = %v; want Dror", got)
	}
	if got := b.holder("bob_old"); !slices.Equal(got, []string{"mirko@zagreb.example"}) {
		t.Errorf("B's bob_old = %v; want Mirko", got)
	}
	if rep := a.sync(syncDir, cfg_g.SyncOptions{}); len(rep.Conflicts) != 0 {
		t.Errorf("A's second sync conflicts = %+v", rep.Conflicts)
	}
}
