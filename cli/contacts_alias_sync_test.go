package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
)

type aliasFakeReply struct {
	stdout, stderr []byte
	code           int
	err            error
}

type aliasSyncMachine struct {
	name           string
	path           string
	exportCalls    int
	importCalls    int
	lastImportArgs []string
	failExport     *aliasFakeReply
	failImport     *aliasFakeReply
}

type aliasSyncFixture struct {
	t         *testing.T
	dir       string
	localPath string
	session   *Session
	out       *bytes.Buffer
	errOut    *bytes.Buffer
	machines  map[string]*aliasSyncMachine
}

func aliasSyncContact(addr string, aliases ...string) contacts.Contact {
	return contacts.Contact{ID: "manual:" + addr, Name: "Person " + addr, Emails: []string{addr}, Aliases: aliases, Source: contacts.SourceManual}
}

func aliasSyncStamp(alias, addr string, at time.Time, host string) contacts.AliasStamp {
	return contacts.AliasStamp{Alias: alias, Address: addr, Name: "Person " + addr, Time: at, Host: host}
}

func aliasSyncTombstone(alias string, at time.Time, host string) contacts.AliasStamp {
	return contacts.AliasStamp{Alias: alias, Deleted: true, Time: at, Host: host}
}

// aliasSixBooks builds six contacts with live aliases and the same six
// aliases deleted at a later time, for the safety stop tests.
func aliasSixBooks(prefix, host string, liveAt, deadAt time.Time) ([]contacts.Contact, map[string]contacts.AliasStamp, map[string]contacts.AliasStamp) {
	list := make([]contacts.Contact, 0, 6)
	live := map[string]contacts.AliasStamp{}
	dead := map[string]contacts.AliasStamp{}
	for i := 1; i <= 6; i++ {
		key := prefix + string(rune('0'+i))
		addr := key + "@asyn.example"
		list = append(list, aliasSyncContact(addr, key))
		live[key] = aliasSyncStamp(key, addr, liveAt, "here")
		dead[key] = aliasSyncTombstone(key, deadAt, host)
	}
	return list, live, dead
}

func saveAliasSyncBook(t *testing.T, path string, list []contacts.Contact, stamps map[string]contacts.AliasStamp) {
	t.Helper()
	if stamps == nil {
		stamps = map[string]contacts.AliasStamp{}
	}
	book := &contacts.Book{
		Contacts: list,
		AliasStamps: &contacts.AliasStamps{
			Format:  contacts.AliasStampsFormat,
			Entries: stamps,
			Pending: map[string]contacts.AliasStamp{},
		},
	}
	if err := contacts.SaveBook(path, book); err != nil {
		t.Fatal(err)
	}
}

func newAliasSyncFixture(t *testing.T, list []contacts.Contact, stamps map[string]contacts.AliasStamp) *aliasSyncFixture {
	t.Helper()
	stubSSHSelf(t)
	f := &aliasSyncFixture{
		t:        t,
		dir:      t.TempDir(),
		out:      &bytes.Buffer{},
		errOut:   &bytes.Buffer{},
		machines: map[string]*aliasSyncMachine{},
	}
	f.localPath = filepath.Join(f.dir, "here", "contacts.json")
	saveAliasSyncBook(t, f.localPath, list, stamps)
	f.session = &Session{
		Config: &cfg_g.Config{
			Paths:       cfg_g.Paths{ConfigDir: filepath.Dir(f.localPath)},
			Machines:    map[string]cfg_g.Machine{"here": {}},
			ThisMachine: "here",
		},
		Out: f.out,
		Err: f.errOut,
	}
	oldRemote := aliasRemote
	aliasRemote = f.remote
	t.Cleanup(func() {
		aliasRemote = oldRemote
		flagContactAliasForce = false
		flagAliasLogN = defaultAliasLogLimit
		app.FlagDryRun, app.FlagReadOnly, app.FlagJSON = false, false, false
		cfg_g.ForbidConfigWrites(false)
	})
	return f
}

func (f *aliasSyncFixture) addMachine(name string, list []contacts.Contact, stamps map[string]contacts.AliasStamp) *aliasSyncMachine {
	f.t.Helper()
	path := filepath.Join(f.dir, name, "contacts.json")
	saveAliasSyncBook(f.t, path, list, stamps)
	m := &aliasSyncMachine{name: name, path: path}
	f.machines[name] = m
	f.session.Config.Machines[name] = cfg_g.Machine{SSH: name}
	return m
}

func (f *aliasSyncFixture) remote(_ context.Context, m cfg_g.Machine, args []string, stdin []byte) ([]byte, []byte, int, error) {
	state, ok := f.machines[m.SSH]
	if !ok {
		return nil, []byte("unknown machine"), 2, nil
	}
	if slices.Equal(args, []string{"--dry-run", "contacts", "alias", "export"}) {
		state.exportCalls++
		if r := state.failExport; r != nil {
			return r.stdout, r.stderr, r.code, r.err
		}
		var buf bytes.Buffer
		if err := aliasExport(state.path, &buf); err != nil {
			return nil, []byte(err.Error()), 1, nil
		}
		return buf.Bytes(), nil, 0, nil
	}
	if len(args) >= 3 && slices.Equal(args[:3], []string{"contacts", "alias", "import"}) {
		state.importCalls++
		state.lastImportArgs = slices.Clone(args)
		if r := state.failImport; r != nil {
			return r.stdout, r.stderr, r.code, r.err
		}
		force := slices.Contains(args, "--force")
		var buf bytes.Buffer
		if err := aliasImport(state.path, bytes.NewReader(stdin), &buf, force, false); err != nil {
			return buf.Bytes(), []byte(err.Error()), 1, nil
		}
		return buf.Bytes(), nil, 0, nil
	}
	return nil, []byte("unexpected remote args"), 2, nil
}

func (f *aliasSyncFixture) exec(args ...string) error {
	f.out.Reset()
	f.errOut.Reset()
	return execAlias(f.t, f.session, args...)
}

func (f *aliasSyncFixture) combinedOutput() string {
	return f.out.String() + f.errOut.String()
}

func aliasSyncEntries(t *testing.T, path string) map[string]contacts.AliasStamp {
	t.Helper()
	book, err := contacts.LoadBook(path)
	if err != nil {
		t.Fatal(err)
	}
	if book.AliasStamps == nil {
		t.Fatalf("%s has no stamp table", path)
	}
	return book.AliasStamps.Entries
}

func aliasSyncAddress(t *testing.T, path, alias string) (string, bool) {
	t.Helper()
	book, err := contacts.LoadBook(path)
	if err != nil {
		t.Fatal(err)
	}
	holder := contacts.AliasHolder(book, alias, "")
	if holder == nil {
		return "", false
	}
	return holder.PrimaryEmail(), true
}

func aliasSyncBytes(t *testing.T, paths ...string) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out[path] = data
	}
	return out
}

func assertAliasSyncBytesUnchanged(t *testing.T, before map[string][]byte) {
	t.Helper()
	for path, want := range before {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s was rewritten", path)
		}
	}
}

func TestContactsAliasSyncThreeMachinesConverge(t *testing.T) {
	t1 := time.Date(2020, 1, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t3 := t2.Add(time.Hour)
	hereContacts := []contacts.Contact{
		aliasSyncContact("bob@asyn.example", "bob"),
		aliasSyncContact("bob2@asyn.example"),
		aliasSyncContact("old@asyn.example", "old"),
		aliasSyncContact("erin@asyn.example", "erin"),
	}
	hereStamps := map[string]contacts.AliasStamp{
		"bob":  aliasSyncStamp("bob", "bob@asyn.example", t1, "here"),
		"old":  aliasSyncStamp("old", "old@asyn.example", t1, "here"),
		"erin": aliasSyncStamp("erin", "erin@asyn.example", t1, "here"),
	}
	f := newAliasSyncFixture(t, hereContacts, hereStamps)
	f.addMachine("m1", []contacts.Contact{
		aliasSyncContact("bob2@asyn.example", "bob"),
		aliasSyncContact("carol@asyn.example", "carol"),
	}, map[string]contacts.AliasStamp{
		"bob":   aliasSyncStamp("bob", "bob2@asyn.example", t3, "m1"),
		"old":   aliasSyncTombstone("old", t2, "m1"),
		"carol": aliasSyncStamp("carol", "carol@asyn.example", t2, "m1"),
	})
	f.addMachine("m2", []contacts.Contact{
		aliasSyncContact("bob@asyn.example", "bob"),
		aliasSyncContact("bob2@asyn.example"),
		aliasSyncContact("old@asyn.example", "old"),
		aliasSyncContact("dave@asyn.example", "dave"),
	}, map[string]contacts.AliasStamp{
		"bob":  aliasSyncStamp("bob", "bob@asyn.example", t1, "m2"),
		"old":  aliasSyncStamp("old", "old@asyn.example", t1, "m2"),
		"dave": aliasSyncStamp("dave", "dave@asyn.example", t2, "m2"),
	})

	if err := f.exec("contacts", "alias", "sync"); err != nil {
		t.Fatalf("sync: %v\n%s", err, f.combinedOutput())
	}
	wantKeys := []string{"bob", "carol", "dave", "erin", "old"}
	for _, path := range []string{f.localPath, f.machines["m1"].path, f.machines["m2"].path} {
		entries := aliasSyncEntries(t, path)
		if len(entries) != len(wantKeys) {
			t.Fatalf("%s entries = %v, want keys %v", path, entries, wantKeys)
		}
		for _, key := range wantKeys {
			if _, ok := entries[key]; !ok {
				t.Errorf("%s lacks stamp %q", path, key)
			}
		}
		if entries["bob"].Address != "bob2@asyn.example" || entries["old"].Deleted != true || !entries["old"].Time.Equal(t2) {
			t.Errorf("%s merged stamp = %+v", path, entries)
		}
		if addr, ok := aliasSyncAddress(t, path, "bob"); !ok || addr != "bob2@asyn.example" {
			t.Errorf("%s bob = %q/%v, want bob2@asyn.example", path, addr, ok)
		}
		if _, ok := aliasSyncAddress(t, path, "old"); ok {
			t.Errorf("%s still has deleted alias old", path)
		}
		for _, pair := range [][2]string{
			{"carol", "carol@asyn.example"},
			{"dave", "dave@asyn.example"},
			{"erin", "erin@asyn.example"},
		} {
			if addr, ok := aliasSyncAddress(t, path, pair[0]); !ok || addr != pair[1] {
				t.Errorf("%s alias %s = %q/%v, want %s", path, pair[0], addr, ok, pair[1])
			}
		}
	}
	if !reflect.DeepEqual(aliasSyncEntries(t, f.localPath), aliasSyncEntries(t, f.machines["m1"].path)) ||
		!reflect.DeepEqual(aliasSyncEntries(t, f.localPath), aliasSyncEntries(t, f.machines["m2"].path)) {
		t.Error("machines did not converge to the same stamp table")
	}

	if err := f.exec("contacts", "alias", "sync"); err != nil {
		t.Fatalf("second sync: %v\n%s", err, f.combinedOutput())
	}
	out := f.combinedOutput()
	for _, word := range []string{"add ", "delete ", "repoint ", "respell "} {
		if strings.Contains(out, word) {
			t.Errorf("second sync reported %q:\n%s", word, out)
		}
	}
}

func TestContactsAliasSyncSafetyStopAndForce(t *testing.T) {
	t1 := time.Date(2020, 2, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	list, live, dead := aliasSixBooks("d", "m1", t1, t2)
	f := newAliasSyncFixture(t, list, live)
	m1 := f.addMachine("m1", nil, dead)
	m2 := f.addMachine("m2", list, live)
	before := aliasSyncBytes(t, f.localPath, m1.path, m2.path)

	err := f.exec("contacts", "alias", "sync")
	if err == nil || !strings.HasPrefix(err.Error(), "safety stop:") {
		t.Fatalf("sync error = %v, want a safety stop", err)
	}
	if !strings.Contains(f.combinedOutput(), "here:") || !strings.Contains(f.combinedOutput(), "delete d1") {
		t.Errorf("safety stop did not print the change lists:\n%s", f.combinedOutput())
	}
	assertAliasSyncBytesUnchanged(t, before)
	if m1.importCalls != 0 || m2.importCalls != 0 {
		t.Errorf("safety stop ran imports: m1 %d, m2 %d", m1.importCalls, m2.importCalls)
	}

	if err = f.exec("contacts", "alias", "sync", "--force"); err != nil {
		t.Fatalf("forced sync: %v\n%s", err, f.combinedOutput())
	}
	for _, path := range []string{f.localPath, m1.path, m2.path} {
		for i := 1; i <= 6; i++ {
			key := "d" + string(rune('0'+i))
			if _, ok := aliasSyncAddress(t, path, key); ok {
				t.Errorf("%s still has alias %s after forced sync", path, key)
			}
			if e := aliasSyncEntries(t, path)[key]; !e.Deleted || !e.Time.Equal(t2) {
				t.Errorf("%s stamp %s = %+v, want tombstone at %v", path, key, e, t2)
			}
		}
	}
	for _, machine := range []*aliasSyncMachine{m1, m2} {
		if !slices.Contains(machine.lastImportArgs, "--force") {
			t.Errorf("%s import args = %v, want --force", machine.name, machine.lastImportArgs)
		}
	}
}

func TestContactsAliasSyncDryRunWritesNothing(t *testing.T) {
	t1 := time.Date(2020, 3, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t3 := t2.Add(time.Hour)
	here := []contacts.Contact{
		aliasSyncContact("bob@asyn.example", "bob"),
		aliasSyncContact("bob2@asyn.example"),
		aliasSyncContact("old@asyn.example", "old"),
	}
	stamps := map[string]contacts.AliasStamp{
		"bob": aliasSyncStamp("bob", "bob@asyn.example", t1, "here"),
		"old": aliasSyncStamp("old", "old@asyn.example", t1, "here"),
	}
	f := newAliasSyncFixture(t, here, stamps)
	m1 := f.addMachine("m1", []contacts.Contact{
		aliasSyncContact("bob2@asyn.example", "bob"),
	}, map[string]contacts.AliasStamp{
		"bob": aliasSyncStamp("bob", "bob2@asyn.example", t3, "m1"),
		"old": aliasSyncTombstone("old", t2, "m1"),
	})
	m2 := f.addMachine("m2", here, stamps)
	before := aliasSyncBytes(t, f.localPath, m1.path, m2.path)

	if err := f.exec("--dry-run", "contacts", "alias", "sync"); err != nil {
		t.Fatalf("dry-run sync: %v\n%s", err, f.combinedOutput())
	}
	out := f.combinedOutput()
	for _, want := range []string{"here:", "m1:", "m2:", "delete old", "repoint bob"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry-run output lacks %q:\n%s", want, out)
		}
	}
	assertAliasSyncBytesUnchanged(t, before)
	if m1.importCalls != 0 || m2.importCalls != 0 {
		t.Errorf("dry-run ran imports: m1 %d, m2 %d", m1.importCalls, m2.importCalls)
	}
	if m1.exportCalls != 1 || m2.exportCalls != 1 {
		t.Errorf("dry-run exports: m1 %d, m2 %d", m1.exportCalls, m2.exportCalls)
	}
}

func TestContactsAliasSyncOneMachineFailsOthersSync(t *testing.T) {
	t1 := time.Date(2020, 4, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	here := []contacts.Contact{
		aliasSyncContact("ann@asyn.example", "ann"),
		aliasSyncContact("zoe@asyn.example", "zoe"),
	}
	stamps := map[string]contacts.AliasStamp{
		"ann": aliasSyncStamp("ann", "ann@asyn.example", t1, "here"),
		"zoe": aliasSyncStamp("zoe", "zoe@asyn.example", t2, "here"),
	}
	f := newAliasSyncFixture(t, here, stamps)
	ann := []contacts.Contact{aliasSyncContact("ann@asyn.example", "ann")}
	annStamp := map[string]contacts.AliasStamp{"ann": aliasSyncStamp("ann", "ann@asyn.example", t1, "old")}
	m1 := f.addMachine("m1", ann, annStamp)
	m2 := f.addMachine("m2", ann, annStamp)
	m2.failExport = &aliasFakeReply{code: 5}
	beforeM2 := aliasSyncBytes(t, m2.path)

	err := f.exec("contacts", "alias", "sync")
	if err == nil || !strings.Contains(err.Error(), "feral on m2 is too old; update it") {
		t.Fatalf("sync error = %v, want m2 too old", err)
	}
	if !strings.Contains(f.combinedOutput(), "feral on m2 is too old; update it") {
		t.Errorf("failure not reported:\n%s", f.combinedOutput())
	}
	if addr, ok := aliasSyncAddress(t, m1.path, "zoe"); !ok || addr != "zoe@asyn.example" {
		t.Errorf("m1 did not sync zoe: %q/%v", addr, ok)
	}
	if m1.importCalls != 1 || m2.importCalls != 0 {
		t.Errorf("import calls: m1 %d, m2 %d", m1.importCalls, m2.importCalls)
	}
	assertAliasSyncBytesUnchanged(t, beforeM2)
	if _, ok := aliasSyncAddress(t, f.localPath, "zoe"); !ok {
		t.Error("local book lost zoe")
	}
}

func TestContactsAliasSyncBlocklessExportIsError(t *testing.T) {
	here := []contacts.Contact{aliasSyncContact("ann@asyn.example", "ann")}
	stamps := map[string]contacts.AliasStamp{"ann": aliasSyncStamp("ann", "ann@asyn.example", time.Date(2020, 5, 1, 0, 0, 0, 0, time.UTC), "here")}
	f := newAliasSyncFixture(t, here, stamps)
	m1 := f.addMachine("m1", here, stamps)
	m1.failExport = &aliasFakeReply{stdout: []byte("a warning with no block\n"), code: 0}
	err := f.exec("contacts", "alias", "sync")
	if err == nil || !strings.Contains(err.Error(), "m1") || !strings.Contains(err.Error(), "block") {
		t.Fatalf("blockless export error = %v", err)
	}
	if m1.importCalls != 0 {
		t.Errorf("blockless export still imported %d time(s)", m1.importCalls)
	}
}

func TestContactsAliasSyncSkipsLocalSSHTarget(t *testing.T) {
	const skipNote = "tred: skipped, its ssh target leads to this machine (192.168.1.230)"
	build := func(t *testing.T) (*aliasSyncFixture, *aliasSyncMachine, *aliasSyncMachine) {
		t.Helper()
		t1 := time.Date(2020, 12, 1, 10, 0, 0, 0, time.UTC)
		hereContacts := []contacts.Contact{
			aliasSyncContact("ann@asyn.example", "ann"),
			aliasSyncContact("zoe@asyn.example"),
		}
		hereStamps := map[string]contacts.AliasStamp{"ann": aliasSyncStamp("ann", "ann@asyn.example", t1, "here")}
		f := newAliasSyncFixture(t, hereContacts, hereStamps)
		m1 := f.addMachine("m1",
			[]contacts.Contact{aliasSyncContact("ann@asyn.example"), aliasSyncContact("zoe@asyn.example", "zoe")},
			map[string]contacts.AliasStamp{"zoe": aliasSyncStamp("zoe", "zoe@asyn.example", t1, "m1")})
		tred := f.addMachine("tred", hereContacts, hereStamps)
		stubSSHTargets(t, map[string]string{"tred": "192.168.1.230"})
		return f, m1, tred
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"from registry", []string{"contacts", "alias", "sync"}},
		{"named on command line", []string{"contacts", "alias", "sync", "tred", "m1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, m1, tred := build(t)
			if err := f.exec(tc.args...); err != nil {
				t.Fatalf("sync: %v\n%s", err, f.combinedOutput())
			}
			if !strings.Contains(f.errOut.String(), skipNote) {
				t.Errorf("missing skip note on stderr:\n%s", f.errOut)
			}
			if tred.exportCalls != 0 || tred.importCalls != 0 {
				t.Errorf("local tred was called: export %d, import %d", tred.exportCalls, tred.importCalls)
			}
			if m1.exportCalls != 1 || m1.importCalls != 1 {
				t.Errorf("remote m1 calls: export %d, import %d", m1.exportCalls, m1.importCalls)
			}
			if addr, ok := aliasSyncAddress(t, f.localPath, "zoe"); !ok || addr != "zoe@asyn.example" {
				t.Errorf("local did not receive zoe: %q/%v", addr, ok)
			}
			if addr, ok := aliasSyncAddress(t, m1.path, "ann"); !ok || addr != "ann@asyn.example" {
				t.Errorf("m1 did not receive ann: %q/%v", addr, ok)
			}
		})
	}
	t.Run("every target local", func(t *testing.T) {
		t1 := time.Date(2020, 12, 2, 10, 0, 0, 0, time.UTC)
		hereContacts := []contacts.Contact{aliasSyncContact("ann@asyn.example", "ann")}
		hereStamps := map[string]contacts.AliasStamp{"ann": aliasSyncStamp("ann", "ann@asyn.example", t1, "here")}
		f := newAliasSyncFixture(t, hereContacts, hereStamps)
		tred := f.addMachine("tred", hereContacts, hereStamps)
		stubSSHTargets(t, map[string]string{"tred": "192.168.1.230"})
		err := f.exec("contacts", "alias", "sync")
		want := "no machines to sync with: every ssh target leads to this machine"
		if err == nil || err.Error() != want {
			t.Fatalf("all-local sync error = %v, want %q", err, want)
		}
		if !strings.Contains(f.errOut.String(), skipNote) {
			t.Errorf("missing skip note on stderr:\n%s", f.errOut)
		}
		if tred.exportCalls != 0 || tred.importCalls != 0 {
			t.Errorf("local tred was called: export %d, import %d", tred.exportCalls, tred.importCalls)
		}
	})
	t.Run("dry run skips too", func(t *testing.T) {
		f, m1, tred := build(t)
		if err := f.exec("--dry-run", "contacts", "alias", "sync"); err != nil {
			t.Fatalf("dry-run sync: %v\n%s", err, f.combinedOutput())
		}
		if !strings.Contains(f.errOut.String(), skipNote) {
			t.Errorf("missing skip note on stderr:\n%s", f.errOut)
		}
		if tred.exportCalls != 0 || tred.importCalls != 0 {
			t.Errorf("local tred was called: export %d, import %d", tred.exportCalls, tred.importCalls)
		}
		if m1.exportCalls != 1 || m1.importCalls != 0 {
			t.Errorf("dry-run m1 calls: export %d, import %d", m1.exportCalls, m1.importCalls)
		}
	})
}

func TestContactsAliasSyncReadOnlyRefused(t *testing.T) {
	here := []contacts.Contact{aliasSyncContact("ann@asyn.example", "ann")}
	stamps := map[string]contacts.AliasStamp{"ann": aliasSyncStamp("ann", "ann@asyn.example", time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC), "here")}
	f := newAliasSyncFixture(t, here, stamps)
	m1 := f.addMachine("m1", here, stamps)
	before := aliasSyncBytes(t, f.localPath, m1.path)
	err := f.exec("--read-only", "contacts", "alias", "sync")
	want := "contacts alias sync refused under --read-only; --dry-run shows what it would do"
	if err == nil || err.Error() != want {
		t.Fatalf("read-only sync error = %v, want %q", err, want)
	}
	if m1.exportCalls != 0 {
		t.Errorf("refused sync called export %d times", m1.exportCalls)
	}
	assertAliasSyncBytesUnchanged(t, before)
}

func aliasBlockForTest(t *testing.T, entries map[string]contacts.AliasStamp) string {
	t.Helper()
	var buf bytes.Buffer
	if err := writeStampBlock(&buf, entries); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestContactsAliasImportDryRunAndReadOnly(t *testing.T) {
	t1 := time.Date(2020, 7, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	here := []contacts.Contact{
		aliasSyncContact("ann@asyn.example", "ann"),
		aliasSyncContact("ann2@asyn.example"),
		aliasSyncContact("bob@asyn.example", "bob"),
	}
	stamps := map[string]contacts.AliasStamp{
		"ann": aliasSyncStamp("ann", "ann@asyn.example", t1, "here"),
		"bob": aliasSyncStamp("bob", "bob@asyn.example", t1, "here"),
	}
	incoming := map[string]contacts.AliasStamp{
		"ann": aliasSyncStamp("ann", "ann2@asyn.example", t2, "remote"),
		"bob": aliasSyncTombstone("bob", t2, "remote"),
		"cat": aliasSyncStamp("cat", "cat@asyn.example", t2, "remote"),
	}
	block := aliasBlockForTest(t, incoming)

	t.Run("dry run writes nothing", func(t *testing.T) {
		f := newAliasSyncFixture(t, here, stamps)
		before := aliasSyncBytes(t, f.localPath)
		f.session.In = strings.NewReader(block)
		if err := f.exec("--dry-run", "contacts", "alias", "import"); err != nil {
			t.Fatalf("dry-run import: %v\n%s", err, f.combinedOutput())
		}
		out := f.combinedOutput()
		for _, want := range []string{"repoint ann", "delete bob", "add cat"} {
			if !strings.Contains(out, want) {
				t.Errorf("dry-run import output lacks %q:\n%s", want, out)
			}
		}
		assertAliasSyncBytesUnchanged(t, before)
	})

	t.Run("read-only applies", func(t *testing.T) {
		f := newAliasSyncFixture(t, here, stamps)
		f.session.In = strings.NewReader(block)
		if err := f.exec("--read-only", "contacts", "alias", "import"); err != nil {
			t.Fatalf("read-only import: %v\n%s", err, f.combinedOutput())
		}
		if addr, ok := aliasSyncAddress(t, f.localPath, "ann"); !ok || addr != "ann2@asyn.example" {
			t.Errorf("ann = %q/%v, want ann2@asyn.example", addr, ok)
		}
		if _, ok := aliasSyncAddress(t, f.localPath, "bob"); ok {
			t.Error("bob was not deleted")
		}
		if addr, ok := aliasSyncAddress(t, f.localPath, "cat"); !ok || addr != "cat@asyn.example" {
			t.Errorf("cat = %q/%v", addr, ok)
		}
	})
}

func TestContactsAliasImportSafetyStopAndForce(t *testing.T) {
	t1 := time.Date(2020, 8, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	list, live, incoming := aliasSixBooks("k", "remote", t1, t2)
	block := aliasBlockForTest(t, incoming)
	f := newAliasSyncFixture(t, list, live)
	before := aliasSyncBytes(t, f.localPath)
	f.session.In = strings.NewReader(block)
	err := f.exec("contacts", "alias", "import")
	if err == nil || !strings.HasPrefix(err.Error(), "safety stop:") {
		t.Fatalf("import error = %v, want a safety stop", err)
	}
	if !strings.Contains(f.combinedOutput(), "delete k1") {
		t.Errorf("safety stop output lacks change list:\n%s", f.combinedOutput())
	}
	assertAliasSyncBytesUnchanged(t, before)

	f.session.In = strings.NewReader(block)
	if err = f.exec("contacts", "alias", "import", "--force"); err != nil {
		t.Fatalf("forced import: %v\n%s", err, f.combinedOutput())
	}
	for i := 1; i <= 6; i++ {
		key := "k" + string(rune('0'+i))
		if _, ok := aliasSyncAddress(t, f.localPath, key); ok {
			t.Errorf("alias %s survived forced import", key)
		}
	}
}

func TestContactsAliasImportReportsRefusedKey(t *testing.T) {
	t1 := time.Date(2020, 9, 1, 10, 0, 0, 0, time.UTC)
	here := []contacts.Contact{aliasSyncContact("good@asyn.example", "good")}
	stamps := map[string]contacts.AliasStamp{"good": aliasSyncStamp("good", "good@asyn.example", t1, "here")}
	incoming := map[string]contacts.AliasStamp{
		"good": {Alias: "Good", Address: "good@asyn.example", Time: t1.Add(time.Hour)},
		"BAD":  {Alias: "BAD", Address: "bad@asyn.example", Time: t1.Add(time.Hour)},
	}
	f := newAliasSyncFixture(t, here, stamps)
	f.session.In = strings.NewReader(aliasBlockForTest(t, incoming))
	if err := f.exec("contacts", "alias", "import"); err != nil {
		t.Fatalf("import: %v\n%s", err, f.combinedOutput())
	}
	out := f.combinedOutput()
	if !strings.Contains(out, "refused BAD") {
		t.Errorf("refused key not reported:\n%s", out)
	}
	if got := aliasSyncEntries(t, f.localPath)["good"].Alias; got != "Good" {
		t.Errorf("good alias spelling = %q, want Good", got)
	}
	if _, ok := aliasSyncEntries(t, f.localPath)["BAD"]; ok {
		t.Error("refused key was saved")
	}
}

func TestContactsAliasExportDryRunWritesNothing(t *testing.T) {
	t1 := time.Date(2020, 10, 1, 10, 0, 0, 0, time.UTC)
	here := []contacts.Contact{aliasSyncContact("ann@asyn.example", "ann")}
	stamps := map[string]contacts.AliasStamp{"ann": aliasSyncStamp("ann", "ann@asyn.example", t1, "here")}
	f := newAliasSyncFixture(t, here, stamps)
	before := aliasSyncBytes(t, f.localPath)
	if err := f.exec("--dry-run", "contacts", "alias", "export"); err != nil {
		t.Fatalf("dry-run export: %v\n%s", err, f.combinedOutput())
	}
	assertAliasSyncBytesUnchanged(t, before)
	got, err := readStampBlock(strings.NewReader(f.out.String()))
	if err != nil {
		t.Fatalf("export output is not a stamp block: %v\n%s", err, f.out)
	}
	if got["ann"].Address != "ann@asyn.example" {
		t.Errorf("exported stamps = %+v", got)
	}
}

func TestContactsAliasLog(t *testing.T) {
	t1 := time.Date(2020, 11, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t3 := t2.Add(time.Hour)
	here := []contacts.Contact{
		aliasSyncContact("new@asyn.example", "New"),
		aliasSyncContact("old@asyn.example", "old"),
	}
	stamps := map[string]contacts.AliasStamp{
		"new": aliasSyncStamp("New", "new@asyn.example", t3, "machine-three"),
		"mid": aliasSyncTombstone("mid", t2, "machine-two"),
		"old": aliasSyncStamp("old", "old@asyn.example", t1, "machine-one"),
	}
	f := newAliasSyncFixture(t, here, stamps)
	if err := f.exec("contacts", "alias", "log"); err != nil {
		t.Fatalf("log: %v\n%s", err, f.combinedOutput())
	}
	lines := strings.Split(strings.TrimSuffix(f.out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("log lines = %d:\n%s", len(lines), f.out)
	}
	if !strings.Contains(lines[0], "New") || !strings.Contains(lines[0], "-> new@asyn.example") || !strings.Contains(lines[0], "machine-three") {
		t.Errorf("newest line = %q", lines[0])
	}
	if !strings.Contains(lines[1], "mid") || !strings.Contains(lines[1], "deleted") {
		t.Errorf("deleted line = %q", lines[1])
	}
	if !strings.Contains(lines[2], "old") || !strings.Contains(lines[2], "-> old@asyn.example") {
		t.Errorf("oldest line = %q", lines[2])
	}
	if err := f.exec("contacts", "alias", "log", "-n", "1"); err != nil {
		t.Fatalf("log -n 1: %v\n%s", err, f.combinedOutput())
	}
	if got := strings.Count(f.out.String(), "\n"); got != 1 {
		t.Errorf("-n 1 printed %d lines, want 1:\n%s", got, f.out)
	}
}
