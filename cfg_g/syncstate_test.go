package cfg_g

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// openConflictOnLimit leaves B with an open conflict on limit: A exported
// 60, B holds 70.
func openConflictOnLimit(t *testing.T) (a, b syncMachine, syncDir string) {
	t.Helper()
	a, b, syncDir = twoMachines(t)
	a.edit("config.json", func(v map[string]any) { v["limit"] = 60 })
	a.sync(syncDir, SyncOptions{})
	b.edit("config.json", func(v map[string]any) { v["limit"] = 70 })
	if rep := b.sync(syncDir, SyncOptions{}); len(rep.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v; want one on limit", rep.Conflicts)
	}
	return a, b, syncDir
}

// §5a: editing a conflicted setting on one side settles it -- the edit
// wins, on whichever side it was made.
func TestSync_AnEditOnOneSideSettlesAnOpenConflict(t *testing.T) {
	t.Run("there", func(t *testing.T) {
		a, b, syncDir := openConflictOnLimit(t)
		a.edit("config.json", func(v map[string]any) { v["limit"] = 65 })
		a.sync(syncDir, SyncOptions{})
		if rep := b.sync(syncDir, SyncOptions{}); len(rep.Conflicts) != 0 {
			t.Fatalf("conflicts = %+v; A's edit should have settled limit", rep.Conflicts)
		}
		if got := b.doc("config.json")["limit"]; got != float64(65) {
			t.Fatalf("B's limit = %v; want A's edit, 65", got)
		}
	})
	t.Run("here", func(t *testing.T) {
		a, b, syncDir := openConflictOnLimit(t)
		b.edit("config.json", func(v map[string]any) { v["limit"] = 75 })
		if rep := b.sync(syncDir, SyncOptions{}); len(rep.Conflicts) != 0 {
			t.Fatalf("conflicts = %+v; B's edit should have settled limit", rep.Conflicts)
		}
		a.sync(syncDir, SyncOptions{})
		if got := a.doc("config.json")["limit"]; got != float64(75) {
			t.Fatalf("A's limit = %v; want B's edit, 75", got)
		}
	})
}

// --take names an open conflict; anything else is refused before anything
// is written, since a take forces its side's value over the other's change.
func TestSync_TakeRefusesAPathThatIsNotAnOpenConflict(t *testing.T) {
	a, b, syncDir := openConflictOnLimit(t)
	a.edit("config.json", func(v map[string]any) { v["my_emails"] = []string{"me@example.com", "new@example.com"} })
	a.sync(syncDir, SyncOptions{})
	before := b.doc("config.json")
	remote := SyncRemote
	_, err := SyncConfig(b.dir, syncDir, SyncOptions{Take: map[string]SyncSide{"my_emails": SyncLocal}})
	if err == nil || !strings.Contains(err.Error(), "my_emails is not an open conflict; open: limit") {
		t.Fatalf("err = %v; want my_emails refused, limit listed", err)
	}
	if got := b.doc("config.json"); !slices.Equal(accountsOf(got), accountsOf(before)) || got["limit"] != before["limit"] {
		t.Fatal("a refused --take wrote the live configuration")
	}
	if _, err = SyncConfig(b.dir, syncDir, SyncOptions{Take: map[string]SyncSide{"accounts.work.spam_folder": remote}}); err == nil {
		t.Fatal("a nested path that is not open was taken")
	}
	rep := b.sync(syncDir, SyncOptions{Take: map[string]SyncSide{"limit": remote}})
	if len(rep.Conflicts) != 0 || b.doc("config.json")["limit"] != float64(60) {
		t.Fatalf("taking limit from sync_dir: conflicts %v, limit %v", rep.Conflicts, b.doc("config.json")["limit"])
	}
	if emails, _ := b.doc("config.json")["my_emails"].([]any); len(emails) != 2 {
		t.Errorf("my_emails = %v; A's addition must still arrive", emails)
	}
}

func TestSync_TakeAllFromEitherSide(t *testing.T) {
	for _, side := range []SyncSide{SyncLocal, SyncRemote} {
		a, b, syncDir := openConflictOnLimit(t)
		rep := b.sync(syncDir, SyncOptions{TakeAll: &side})
		if len(rep.Conflicts) != 0 {
			t.Fatalf("side %d: conflicts = %v", side, rep.Conflicts)
		}
		a.sync(syncDir, SyncOptions{})
		want := map[SyncSide]float64{SyncLocal: 70, SyncRemote: 60}[side]
		if a.doc("config.json")["limit"] != want || b.doc("config.json")["limit"] != want {
			t.Errorf("side %d: limits A %v, B %v; want both %v", side, a.doc("config.json")["limit"], b.doc("config.json")["limit"], want)
		}
	}
}

// Two machines set up separately meet: what only one has arrives on the
// other, sets unite, a setting still at what a first run writes takes the
// other's, and two real choices conflict. Nothing is deleted.
func TestSync_TwoPopulatedMachinesMeetFirst(t *testing.T) {
	syncDir := t.TempDir()
	a := newSyncMachine(t, `{"format":1,"limit":50,"spam_folder":"Junk","my_emails":["a@example.com"],
		"accounts":[{"name":"work","type":"jmap","username":"u@example.com"}]}`, nil)
	a.sync(syncDir, SyncOptions{})
	b := newSyncMachine(t, `{"format":1,"limit":1000,"spam_folder":"Spam","imap_host":"imap.example.com:993","my_emails":["b@example.com"],
		"accounts":[{"name":"home","type":"gmail","username":"h@example.com"}]}`, nil)

	rep := b.sync(syncDir, SyncOptions{Init: true})
	top := b.doc("config.json")
	if top["limit"] != float64(50) {
		t.Errorf("limit = %v; B held the seed's 1000, so A's 50 should arrive", top["limit"])
	}
	if top["imap_host"] != "imap.example.com:993" {
		t.Errorf("imap_host = %v; only B had it, it must stay", top["imap_host"])
	}
	if emails, _ := top["my_emails"].([]any); len(emails) != 2 {
		t.Errorf("my_emails = %v; want both", emails)
	}
	if got := accountsOf(top); !slices.Contains(got, "work") || !slices.Contains(got, "home") {
		t.Errorf("B's accounts = %v; want work and home", got)
	}
	if len(rep.Conflicts) != 1 || rep.Conflicts[0].Path != "spam_folder" {
		t.Errorf("conflicts = %+v; want spam_folder alone", rep.Conflicts)
	}
	a.sync(syncDir, SyncOptions{})
	if got := accountsOf(a.doc("config.json")); !slices.Contains(got, "home") {
		t.Errorf("A's accounts = %v; B's home should arrive", got)
	}
}

// --init merges against no base: a machine that synced elsewhere before
// keeps what the new sync_dir lacks, and its open conflicts are dropped.
func TestSync_InitIsAFirstContact(t *testing.T) {
	_, b, _ := openConflictOnLimit(t)
	other := t.TempDir()
	c := newSyncMachine(t, `{"format":1,"limit":40,"accounts":[]}`, nil)
	c.sync(other, SyncOptions{})

	if _, err := SyncConfig(b.dir, other, SyncOptions{}); err == nil {
		t.Fatal("B synced against another history without --init")
	} else if !strings.Contains(err.Error(), "--init") {
		t.Fatalf("err = %v; want it to name --init", err)
	}
	rep := b.sync(other, SyncOptions{Init: true})
	if got := accountsOf(b.doc("config.json")); !slices.Contains(got, "work") {
		t.Fatalf("B's accounts = %v; --init must not read the new sync_dir's lack as a deletion", got)
	}
	if len(rep.Conflicts) != 1 || rep.Conflicts[0].Remote != "40" {
		t.Errorf("conflicts = %+v; want limit against the new sync_dir only", rep.Conflicts)
	}
	if got := readDoc(t, filepath.Join(other, "config.json")); !slices.Contains(accountsOf(got), "work") {
		t.Errorf("the new sync_dir's accounts = %v; B's work should be exported", accountsOf(got))
	}
}

// Two accounts of one name that are not the same account -- another type
// or username -- are never blended: each machine keeps its own, every sync.
func TestSync_SameNameAnotherAccountIsKeptApart(t *testing.T) {
	syncDir := t.TempDir()
	a := newSyncMachine(t, `{"format":1,"accounts":[{"name":"work","type":"jmap","username":"u@example.com"}]}`,
		map[string]string{"work": `{"format":1,"name":"work","type":"jmap","username":"u@example.com","spam_folder":"Junk"}`})
	a.put("accounts/work/signature.txt", "A's work\n")
	a.sync(syncDir, SyncOptions{})
	b := newSyncMachine(t, `{"format":1,"accounts":[{"name":"work","type":"gmail","username":"w@example.com"}]}`,
		map[string]string{"work": `{"format":1,"name":"work","type":"gmail","username":"w@example.com","spam_folder":"[Gmail]/Spam"}`})
	b.put("accounts/work/signature.txt", "B's work\n")

	for i := range 2 {
		rep := b.sync(syncDir, SyncOptions{Init: i == 0})
		if len(rep.Conflicts) != 0 || len(rep.Imported) != 0 || len(rep.Exported) != 0 {
			t.Fatalf("sync %d: conflicts %v, imported %v, exported %v; want the two kept apart", i, rep.Conflicts, rep.Imported, rep.Exported)
		}
		if !strings.Contains(strings.Join(rep.Skipped, "\n"), "account work: another account") {
			t.Errorf("sync %d: skipped = %v; want work reported", i, rep.Skipped)
		}
	}
	if got := b.doc("accounts/work/account.json")["type"]; got != "gmail" {
		t.Errorf("B's work is a %v account; want its own gmail", got)
	}
	if got := readDoc(t, filepath.Join(syncDir, "accounts", "work", "account.json"))["type"]; got != "jmap" {
		t.Errorf("sync_dir's work is a %v account; want A's jmap", got)
	}
	if got, _, _ := ReadSignature(b.dir, "work"); got != "B's work\n" {
		t.Errorf("B's signature = %q; want its own", got)
	}
	if got, err := os.ReadFile(filepath.Join(syncDir, "accounts", "work", SignatureFile)); err != nil || string(got) != "A's work\n" {
		t.Errorf("sync_dir's signature = %q, %v; want A's", got, err)
	}
}

// A default_send_account or a link that names an account this machine
// could not take is left as it was here -- and stays new in sync_dir, so
// this machine's old value is not exported as an edit on the next sync.
func TestSync_AReferenceToAnAccountNotHereIsHeld(t *testing.T) {
	syncDir := t.TempDir()
	a := newSyncMachine(t, `{"format":1,"default_send_account":"travel",
		"links":{"tr":{"account":"travel","args":["tui"]},"w":{"account":"work","args":["tui"]}},
		"accounts":[{"name":"work","type":"jmap","username":"u@example.com"},{"name":"travel","type":"gmail","username":"t@example.com"}]}`, nil)
	a.sync(syncDir, SyncOptions{})
	// B's own account answers to "travel", so A's travel cannot be added here.
	b := newSyncMachine(t, `{"format":1,"accounts":[{"name":"home","type":"gmail","username":"h@example.com","aliases":["travel"]}]}`, nil)

	for i := range 2 {
		rep := b.sync(syncDir, SyncOptions{})
		top := b.doc("config.json")
		if _, has := top["default_send_account"]; has {
			t.Fatalf("sync %d: B's default_send_account = %v; travel is not an account here", i, top["default_send_account"])
		}
		links, _ := top["links"].(map[string]any)
		if _, has := links["tr"]; has || links["w"] == nil {
			t.Fatalf("sync %d: B's links = %v; want w, not tr", i, links)
		}
		skipped := strings.Join(rep.Skipped, "\n")
		if !strings.Contains(skipped, "default_send_account: travel") || !strings.Contains(skipped, "link tr: account travel") {
			t.Errorf("sync %d: skipped = %v", i, rep.Skipped)
		}
		exported := readDoc(t, filepath.Join(syncDir, "config.json"))
		if exported["default_send_account"] != "travel" {
			t.Fatalf("sync %d: sync_dir's default_send_account = %v; B must not export its lack as an edit", i, exported["default_send_account"])
		}
	}
}

// A link is one preset and merges whole: two machines changing one link
// differently conflict, never blend one's account with the other's args.
func TestSync_ALinkMergesWhole(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	a.edit("config.json", func(v map[string]any) {
		v["links"] = map[string]any{"mt": map[string]any{"account": "work", "args": []any{"tui"}}}
	})
	a.sync(syncDir, SyncOptions{})
	b.sync(syncDir, SyncOptions{})
	a.edit("config.json", func(v map[string]any) {
		v["links"] = map[string]any{"mt": map[string]any{"account": "work", "args": []any{"scan"}}}
	})
	a.sync(syncDir, SyncOptions{})
	b.edit("config.json", func(v map[string]any) {
		v["links"] = map[string]any{"mt": map[string]any{"account": "work", "args": []any{"tui"}, "description": "mail"}}
	})
	rep := b.sync(syncDir, SyncOptions{})
	if len(rep.Conflicts) != 1 || rep.Conflicts[0].Path != "links.mt" {
		t.Fatalf("conflicts = %+v; want the link mt whole", rep.Conflicts)
	}
}

func TestSync_RefusesASyncDirInTheConfigurationDirectory(t *testing.T) {
	m := newSyncMachine(t, machineA, nil)
	link := filepath.Join(t.TempDir(), "config-link")
	if err := os.Symlink(m.dir, link); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(m.dir)
	for _, dir := range []string{m.dir, filepath.Join(m.dir, "export"), filepath.Join(link, "new", "export"), link, parent} {
		if _, err := SyncConfig(m.dir, dir, SyncOptions{}); err == nil || !strings.Contains(err.Error(), "overlaps") {
			t.Errorf("sync_dir %s: err = %v; want it refused", dir, err)
		}
	}
	if got := m.doc("config.json")["password"]; got != syncMarker {
		t.Fatal("a refused sync_dir changed the live configuration")
	}
}

// A damaged record of the open conflicts is refused, not read as none.
func TestSync_RefusesADamagedConflictRecord(t *testing.T) {
	_, b, syncDir := openConflictOnLimit(t)
	b.put(SyncBaseDir+"/"+SyncConflictsFile, "{not json")
	if _, err := SyncConfig(b.dir, syncDir, SyncOptions{}); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("err = %v; want the damaged record refused", err)
	}
}

// An account that arrives is reported, for its sign-in; this machine's own
// mbox account, never in the export, is not.
func TestSync_ReportsTheAccountsThatArrive(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	a.edit("config.json", func(v map[string]any) {
		v["accounts"] = append(v["accounts"].([]any), map[string]any{"name": "home", "type": "gmail"})
	})
	a.sync(syncDir, SyncOptions{})
	b.edit("config.json", func(v map[string]any) {
		v["accounts"] = append(v["accounts"].([]any), map[string]any{"name": "local", "type": "mbox", "path": "/b/mail"})
	})
	if rep := b.sync(syncDir, SyncOptions{}); !slices.Equal(rep.AddedAccounts, []string{"home"}) {
		t.Fatalf("added = %v; want home alone", rep.AddedAccounts)
	}
}

// A link whose name this machine refuses -- a path, the program's own name
// -- is held like one naming an absent account; the links that arrive or
// leave are reported, for their symlinks.
func TestSync_LinksArriveLeaveOrAreHeld(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	a.edit("config.json", func(v map[string]any) {
		v["links"] = map[string]any{
			"mt":      map[string]any{"account": "work", "args": []any{"tui"}},
			"../evil": map[string]any{"args": []any{"tui"}},
			"feral":   map[string]any{"args": []any{"scan"}},
		}
	})
	a.sync(syncDir, SyncOptions{})
	rep := b.sync(syncDir, SyncOptions{})
	if !slices.Equal(rep.AddedLinks, []string{"mt"}) {
		t.Errorf("added links = %v; want mt alone", rep.AddedLinks)
	}
	skipped := strings.Join(rep.Skipped, "\n")
	for _, name := range []string{"../evil", "feral"} {
		if !strings.Contains(skipped, "link "+name+": ") {
			t.Errorf("link %s was not held: %v", name, rep.Skipped)
		}
	}
	links, _ := b.doc("config.json")["links"].(map[string]any)
	if len(links) != 1 || links["mt"] == nil {
		t.Fatalf("B's links = %v; want mt alone", links)
	}

	a.edit("config.json", func(v map[string]any) { delete(v["links"].(map[string]any), "mt") })
	a.sync(syncDir, SyncOptions{})
	if rep = b.sync(syncDir, SyncOptions{}); !slices.Equal(rep.RemovedLinks, []string{"mt"}) {
		t.Errorf("removed links = %v; want mt", rep.RemovedLinks)
	}
}

// A signature travels as text, byte for byte: it arrives, an edit follows,
// a signature set to nothing stays an empty file (not none), and one
// deleted elsewhere is deleted here. Under --dry-run nothing is written.
func TestSync_SignaturesTravelAsText(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	sig := "Mirko Žužić\n日本 office\n"
	a.put("accounts/work/signature.txt", sig)
	a.put("accounts/box/signature.txt", "an mbox account stays here\n")
	a.sync(syncDir, SyncOptions{})
	if _, err := os.Stat(filepath.Join(syncDir, "accounts", "box")); err == nil {
		t.Error("the signature of an mbox account was exported")
	}
	bSig := func() (string, bool) {
		t.Helper()
		got, ok, err := ReadSignature(b.dir, "work")
		if err != nil {
			t.Fatal(err)
		}
		return got, ok
	}

	ForbidConfigWrites(true)
	rep := b.sync(syncDir, SyncOptions{})
	ForbidConfigWrites(false)
	if _, ok := bSig(); ok || !slices.Contains(rep.Imported, "accounts/work/signature.txt") {
		t.Fatalf("--dry-run: imported %v, and a signature was written: %v", rep.Imported, ok)
	}
	b.sync(syncDir, SyncOptions{})
	if got, ok := bSig(); !ok || got != sig {
		t.Fatalf("B's signature = %q, %v; want %q", got, ok, sig)
	}

	b.put("accounts/work/signature.txt", "")
	b.sync(syncDir, SyncOptions{})
	a.sync(syncDir, SyncOptions{})
	if got, ok, _ := ReadSignature(a.dir, "work"); !ok || got != "" {
		t.Fatalf("A's signature = %q, %v; want one set to nothing", got, ok)
	}

	if err := os.Remove(filepath.Join(a.dir, "accounts", "work", "signature.txt")); err != nil {
		t.Fatal(err)
	}
	a.sync(syncDir, SyncOptions{})
	b.sync(syncDir, SyncOptions{})
	if _, ok := bSig(); ok {
		t.Fatal("a signature deleted on A is still on B")
	}
}

// Two different edits of one signature are a conflict, settled like any
// other.
func TestSync_ASignatureEditedOnBothSidesIsAConflict(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	a.put("accounts/work/signature.txt", "one\n")
	a.sync(syncDir, SyncOptions{})
	b.sync(syncDir, SyncOptions{})
	a.put("accounts/work/signature.txt", "two\n")
	a.sync(syncDir, SyncOptions{})
	b.put("accounts/work/signature.txt", "three\n")
	rep := b.sync(syncDir, SyncOptions{})
	if len(rep.Conflicts) != 1 || rep.Conflicts[0].Path != "accounts/work/signature.txt" {
		t.Fatalf("conflicts = %+v; want the signature", rep.Conflicts)
	}
	if got, _, _ := ReadSignature(b.dir, "work"); got != "three\n" {
		t.Fatalf("an open conflict changed B's signature to %q", got)
	}
	remote := SyncRemote
	b.sync(syncDir, SyncOptions{TakeAll: &remote})
	if got, _, _ := ReadSignature(b.dir, "work"); got != "two\n" {
		t.Fatalf("--take remote: B's signature = %q; want A's", got)
	}
}
