package contacts

import (
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// stampTestPin fixes the package clock and host for one test.
func stampTestPin(t *testing.T, now time.Time, host string) {
	t.Helper()
	oldNow, oldHost := stampNow, stampHost
	stampNow = func() time.Time { return now }
	stampHost = host
	t.Cleanup(func() { stampNow, stampHost = oldNow, oldHost })
}

func stampTestPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "contacts.json")
}

// stampTestSeed saves book and lets Update seed its empty/current table.
func stampTestSeed(t *testing.T, path string, book *Book) *Book {
	t.Helper()
	if err := SaveBook(path, book); err != nil {
		t.Fatal(err)
	}
	saved, err := Update(path, func(*Book) error { return nil })
	if err != nil {
		t.Fatalf("seed Update: %v", err)
	}
	return saved
}

func stampTestStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	defer func() { os.Stderr = old }()
	fn()
	_ = w.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	return string(data)
}

func stampTestContact(id, addr string, aliases ...string) Contact {
	return Contact{ID: id, Name: "Person " + addr, Emails: []string{addr}, Aliases: aliases, Source: SourceManual}
}

func stampTestOnly(t *testing.T, path string) *Book {
	t.Helper()
	book, err := LoadBook(path)
	if err != nil {
		t.Fatal(err)
	}
	if book.AliasStamps == nil {
		t.Fatal("book has no stamp table")
	}
	return book
}

func TestAliasStamps_EveryAliasChangePathStamps(t *testing.T) {
	const addr = "ann@paths.example"
	const host = "testhost"
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	stampTestPin(t, now, host)

	t.Run("set add", func(t *testing.T) {
		path := stampTestPath(t)
		book := &Book{Contacts: []Contact{stampTestContact("manual:"+addr, addr)}}
		stampTestSeed(t, path, book)
		if _, err := Update(path, func(b *Book) error {
			_, _, err := SetAlias(b, addr, "Ann Example", "", "annie")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		got := stampTestOnly(t, path).AliasStamps.Entries["annie"]
		if got != (AliasStamp{Alias: "annie", Address: addr, Name: "Person " + addr, Time: now, Host: host}) {
			t.Errorf("add stamp = %+v", got)
		}
	})

	t.Run("set rename", func(t *testing.T) {
		path := stampTestPath(t)
		book := &Book{Contacts: []Contact{stampTestContact("manual:"+addr, addr, "old")}}
		stampTestSeed(t, path, book)
		if _, err := Update(path, func(b *Book) error {
			_, _, err := SetAlias(b, addr, "Ann", "old", "new")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		entries := stampTestOnly(t, path).AliasStamps.Entries
		if old := entries["old"]; !old.Deleted || old.Alias != "old" || old.Address != "" || !old.Time.Equal(now) {
			t.Errorf("old after rename = %+v", old)
		}
		if newer := entries["new"]; newer.Deleted || newer.Address != addr || !newer.Time.Equal(now) {
			t.Errorf("new after rename = %+v", newer)
		}
	})

	t.Run("set remove", func(t *testing.T) {
		path := stampTestPath(t)
		book := &Book{Contacts: []Contact{stampTestContact("manual:"+addr, addr, "old")}}
		stampTestSeed(t, path, book)
		if _, err := Update(path, func(b *Book) error {
			_, _, err := SetAlias(b, addr, "Ann", "old", "")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		got := stampTestOnly(t, path).AliasStamps.Entries["old"]
		if !got.Deleted || got.Alias != "old" || got.Address != "" || got.Name != "" || !got.Time.Equal(now) {
			t.Errorf("remove stamp = %+v", got)
		}
	})

	t.Run("case-only rename", func(t *testing.T) {
		path := stampTestPath(t)
		book := &Book{Contacts: []Contact{stampTestContact("manual:"+addr, addr, "bob")}}
		stampTestSeed(t, path, book)
		if _, err := Update(path, func(b *Book) error {
			_, _, err := SetAlias(b, addr, "Ann", "bob", "Bob")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		entries := stampTestOnly(t, path).AliasStamps.Entries
		got := entries["bob"]
		if got.Deleted || got.Alias != "Bob" || got.Address != addr || !got.Time.Equal(now) {
			t.Errorf("case rename stamp = %+v", got)
		}
		if len(entries) != 1 {
			t.Errorf("case rename stamped extra keys: %v", entries)
		}
	})

	t.Run("edit aliases", func(t *testing.T) {
		path := stampTestPath(t)
		book := &Book{Contacts: []Contact{stampTestContact("manual:"+addr, addr)}}
		stampTestSeed(t, path, book)
		if _, err := Update(path, func(b *Book) error {
			_, err := Edit(b, "manual:"+addr, Change{Name: "Ann", Emails: []string{addr}, Aliases: []string{"edited"}})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		got := stampTestOnly(t, path).AliasStamps.Entries["edited"]
		if got.Deleted || got.Alias != "edited" || got.Address != addr || !got.Time.Equal(now) {
			t.Errorf("edit stamp = %+v", got)
		}
	})

	t.Run("remove contact", func(t *testing.T) {
		path := stampTestPath(t)
		book := &Book{Contacts: []Contact{stampTestContact("manual:"+addr, addr, "gone")}}
		stampTestSeed(t, path, book)
		if _, err := Update(path, func(b *Book) error {
			_, err := Remove(b, "manual:"+addr)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		got := stampTestOnly(t, path).AliasStamps.Entries["gone"]
		if !got.Deleted || got.Alias != "gone" || !got.Time.Equal(now) {
			t.Errorf("remove contact stamp = %+v", got)
		}
	})

	t.Run("merge", func(t *testing.T) {
		path := stampTestPath(t)
		const keepAddr, dropAddr = "keep@paths.example", "drop@paths.example"
		book := &Book{Contacts: []Contact{
			stampTestContact("manual:"+keepAddr, keepAddr),
			stampTestContact("manual:"+dropAddr, dropAddr, "merged"),
		}}
		stampTestSeed(t, path, book)
		if _, err := Update(path, func(b *Book) error {
			_, err := Merge(b, "manual:"+keepAddr, "manual:"+dropAddr)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		got := stampTestOnly(t, path).AliasStamps.Entries["merged"]
		if got.Deleted || got.Alias != "merged" || got.Address != keepAddr || !got.Time.Equal(now) {
			t.Errorf("merge stamp = %+v", got)
		}
	})

	t.Run("displace alias", func(t *testing.T) {
		path := stampTestPath(t)
		book := &Book{Contacts: []Contact{stampTestContact("manual:"+addr, addr, "nick")}}
		stampTestSeed(t, path, book)
		if _, err := Update(path, func(b *Book) error {
			_, _, err := DisplaceAlias(b, "nick")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		entries := stampTestOnly(t, path).AliasStamps.Entries
		if old := entries["nick"]; !old.Deleted || old.Alias != "nick" || !old.Time.Equal(now) {
			t.Errorf("displaced old = %+v", old)
		}
		if renamed := entries["nick_old"]; renamed.Deleted || renamed.Address != addr || !renamed.Time.Equal(now) {
			t.Errorf("displaced new = %+v", renamed)
		}
	})
}

func TestAliasStamps_UnrelatedUpdateStampsNothing(t *testing.T) {
	path := stampTestPath(t)
	const addr = "idle@stamps.example"
	book := &Book{Contacts: []Contact{stampTestContact("manual:"+addr, addr, "idle")}}
	seed := stampTestSeed(t, path, book)
	before := seed.AliasStamps.Entries["idle"]
	if !before.Time.IsZero() || before.Host != "" {
		t.Fatalf("seed = %+v; want zero time and no host", before)
	}
	if _, err := Update(path, func(b *Book) error {
		b.Contacts = append(b.Contacts, stampTestContact("manual:other@stamps.example", "other@stamps.example"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	after := stampTestOnly(t, path).AliasStamps
	if !reflect.DeepEqual(after.Entries, seed.AliasStamps.Entries) || len(after.Pending) != 0 {
		t.Errorf("unrelated update changed stamps: %+v, pending %+v", after.Entries, after.Pending)
	}
}

func TestAliasStamps_UpdateNoStampParksDroppedAliases(t *testing.T) {
	t.Run("source nickname takes alias", func(t *testing.T) {
		path := stampTestPath(t)
		const addr = "dana@stamp.example"
		const id = "google:people/1"
		book := &Book{Contacts: []Contact{{ID: id, Name: "Dana", Emails: []string{addr}, Aliases: []string{"dee"}, Source: "google:work"}}}
		stampTestSeed(t, path, book)
		if _, err := UpdateNoStamp(path, func(b *Book) error {
			UpdateSource(b, "google:work", []Contact{{ID: id, Name: "Dana", Emails: []string{addr}, Nicknames: []string{"dee"}, Source: "google:work"}})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		got := stampTestOnly(t, path)
		entry := got.AliasStamps.Entries["dee"]
		if !entry.Time.IsZero() || entry.Deleted || entry.Address != addr {
			t.Errorf("entry changed on re-import: %+v", entry)
		}
		pending := got.AliasStamps.Pending["dee"]
		if pending != entry {
			t.Errorf("pending = %+v; want copy of live entry %+v", pending, entry)
		}
		if c := FindByID(got, id); c == nil || len(c.Aliases) != 0 || len(c.Nicknames) != 1 {
			t.Errorf("contact after re-import = %+v", c)
		}
	})

	t.Run("primary address changes", func(t *testing.T) {
		path := stampTestPath(t)
		const oldAddr, newAddr = "old@stamp.example", "new@stamp.example"
		const id = "google:people/2"
		book := &Book{Contacts: []Contact{{ID: id, Name: "Carl", Emails: []string{oldAddr}, Aliases: []string{"carl"}, Source: "google:work"}}}
		stampTestSeed(t, path, book)
		if _, err := UpdateNoStamp(path, func(b *Book) error {
			UpdateSource(b, "google:work", []Contact{{ID: id, Name: "Carl", Emails: []string{newAddr}, Source: "google:work"}})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		got := stampTestOnly(t, path)
		entry := got.AliasStamps.Entries["carl"]
		if !entry.Time.IsZero() || entry.Address != oldAddr {
			t.Errorf("entry stamped/changed: %+v", entry)
		}
		if pending := got.AliasStamps.Pending["carl"]; pending.Address != oldAddr || !pending.Time.IsZero() {
			t.Errorf("pending = %+v; want old live entry", pending)
		}
	})
}

func TestAliasStamps_PendingWaitsThenApplies(t *testing.T) {
	const addr = "ann@pending.example"
	const host = "host-a"
	older := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	stampTestPin(t, now, host)
	entry := AliasStamp{Alias: "bob", Address: addr, Name: "Ann", Time: older, Host: "remote"}
	table := func() *AliasStamps {
		return &AliasStamps{
			Format:  AliasStampsFormat,
			Entries: map[string]AliasStamp{"bob": entry},
			Pending: map[string]AliasStamp{"bob": entry},
		}
	}

	t.Run("not stamped while refused", func(t *testing.T) {
		path := stampTestPath(t)
		book := &Book{
			Contacts:    []Contact{{ID: "google:people/9", Name: "Đurđica", Emails: []string{"durdica@pending.example"}, Nicknames: []string{"bob"}, Source: "google"}},
			AliasStamps: table(),
		}
		if err := SaveBook(path, book); err != nil {
			t.Fatal(err)
		}
		if _, err := Update(path, func(*Book) error { return nil }); err != nil {
			t.Fatal(err)
		}
		got := stampTestOnly(t, path)
		if got.AliasStamps.Entries["bob"] != entry || len(got.AliasStamps.Pending) != 1 {
			t.Errorf("unrelated update touched pending: entries %+v pending %+v", got.AliasStamps.Entries, got.AliasStamps.Pending)
		}
	})

	t.Run("retry never drops another contact alias", func(t *testing.T) {
		path := stampTestPath(t)
		book := &Book{
			Contacts:    []Contact{stampTestContact("manual:other@pending.example", "other@pending.example", "bob")},
			AliasStamps: table(),
		}
		if err := SaveBook(path, book); err != nil {
			t.Fatal(err)
		}
		if _, err := Update(path, func(*Book) error { return nil }); err != nil {
			t.Fatal(err)
		}
		got := stampTestOnly(t, path)
		holder := FindByAddress(got, "other@pending.example")
		if holder == nil || !reflect.DeepEqual(holder.Aliases, []string{"bob"}) {
			t.Errorf("holder lost its alias on retry: %+v", holder)
		}
		if len(got.AliasStamps.Pending) != 1 {
			t.Errorf("refused pending was dropped: %+v", got.AliasStamps.Pending)
		}
	})

	t.Run("applies once blocker gone without restamp", func(t *testing.T) {
		path := stampTestPath(t)
		const blockerAddr = "blocker@pending.example"
		book := &Book{
			Contacts:    []Contact{{ID: "google:people/9", Name: "Đurđica", Emails: []string{blockerAddr}, Nicknames: []string{"bob"}, Source: "google"}},
			AliasStamps: table(),
		}
		if err := SaveBook(path, book); err != nil {
			t.Fatal(err)
		}
		if _, err := Update(path, func(b *Book) error {
			if c := FindByID(b, "google:people/9"); c != nil {
				c.Nicknames = nil
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		got := stampTestOnly(t, path)
		if len(got.AliasStamps.Pending) != 0 {
			t.Errorf("pending not cleared: %+v", got.AliasStamps.Pending)
		}
		if got.AliasStamps.Entries["bob"] != entry {
			t.Errorf("retry restamped key: %+v", got.AliasStamps.Entries["bob"])
		}
		c := FindByAddress(got, addr)
		if c == nil || !reflect.DeepEqual(c.Aliases, []string{"bob"}) {
			t.Errorf("pending alias was not applied: %+v", c)
		}
	})
}

func TestAliasStamps_FirstRunSeedLosesToTombstone(t *testing.T) {
	path := stampTestPath(t)
	const addr = "x@seed.example"
	book := &Book{Contacts: []Contact{stampTestContact("manual:"+addr, addr, "x")}}
	if err := SaveBook(path, book); err != nil {
		t.Fatal(err)
	}
	t1 := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	changed, refused, err := UpdateWithStamps(path, map[string]AliasStamp{
		"x": {Alias: "x", Deleted: true, Time: t1, Host: "other"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(changed, []string{"x"}) || len(refused) != 0 {
		t.Errorf("changed %v refused %v", changed, refused)
	}
	got := stampTestOnly(t, path)
	if c := FindByAddress(got, addr); c == nil || len(c.Aliases) != 0 {
		t.Errorf("x was not removed: %+v", c)
	}
	entry := got.AliasStamps.Entries["x"]
	if !entry.Deleted || !entry.Time.Equal(t1) || entry.Host != "other" {
		t.Errorf("winner = %+v; want incoming tombstone", entry)
	}
}

func TestAliasStamps_ReconcileStampsOutsideChangeAndWarns(t *testing.T) {
	path := stampTestPath(t)
	const addr = "hand@reconcile.example"
	now := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)
	stampTestPin(t, now, "reconciler")
	book := &Book{
		Contacts:    []Contact{stampTestContact("manual:"+addr, addr, "hand")},
		AliasStamps: &AliasStamps{Format: AliasStampsFormat, Entries: map[string]AliasStamp{}},
	}
	if err := SaveBook(path, book); err != nil {
		t.Fatal(err)
	}
	warning := stampTestStderr(t, func() {
		if _, err := Update(path, func(*Book) error { return nil }); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(warning, "aliases changed outside feral: hand") {
		t.Errorf("warning = %q", warning)
	}
	got := stampTestOnly(t, path).AliasStamps.Entries["hand"]
	if got.Deleted || got.Address != addr || !got.Time.Equal(now) || got.Host != "reconciler" {
		t.Errorf("reconciled stamp = %+v", got)
	}
}

func TestAliasStamps_ClockFollowsPreviousStamp(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	const addr = "clock@stamp.example"
	cases := []struct {
		name string
		prev time.Time
		want time.Time
	}{
		{"far future resets to now", now.Add(10 * 24 * time.Hour), now},
		{"near future advances by a microsecond", now.Add(time.Second), now.Add(time.Second + time.Microsecond)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stampTestPin(t, now, "clockhost")
			path := stampTestPath(t)
			book := &Book{
				Contacts: []Contact{stampTestContact("manual:"+addr, addr, "bob")},
				AliasStamps: &AliasStamps{
					Format: AliasStampsFormat,
					Entries: map[string]AliasStamp{
						"bob": {Alias: "bob", Address: addr, Name: "Person " + addr, Time: tc.prev, Host: "oldhost"},
					},
				},
			}
			if err := SaveBook(path, book); err != nil {
				t.Fatal(err)
			}
			if _, err := Update(path, func(b *Book) error {
				_, _, err := SetAlias(b, addr, "Person "+addr, "bob", "Bob")
				return err
			}); err != nil {
				t.Fatal(err)
			}
			got := stampTestOnly(t, path).AliasStamps.Entries["bob"]
			if !got.Time.Equal(tc.want) {
				t.Errorf("stamp time = %v; want %v", got.Time, tc.want)
			}
		})
	}
}

func TestMergeStamps_CommutativeAssociativeIdempotent(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	times := []time.Time{base, base.Add(time.Second), base.Add(2 * time.Second)}
	aliases := []string{"a", "A", "b", "B"}
	addrs := []string{"", "one@merge.example", "two@merge.example"}
	names := []string{"", "Ann", "Bob"}
	hosts := []string{"", "h1", "h2"}
	randomMap := func() map[string]AliasStamp {
		out := map[string]AliasStamp{}
		for i := range 5 {
			key := string(rune('a' + rng.Intn(4)))
			e := AliasStamp{
				Alias:   aliases[rng.Intn(len(aliases))],
				Address: addrs[rng.Intn(len(addrs))],
				Name:    names[rng.Intn(len(names))],
				Deleted: rng.Intn(2) == 0,
				Time:    times[rng.Intn(len(times))],
				Host:    hosts[rng.Intn(len(hosts))],
			}
			if rng.Intn(2) == 0 || i == 0 {
				out[key] = e
			}
		}
		return out
	}
	for i := range 200 {
		a, b, c := randomMap(), randomMap(), randomMap()
		if got := MergeStamps(a, b); !reflect.DeepEqual(got, MergeStamps(b, a)) {
			t.Fatalf("iteration %d: merge is not commutative: %+v vs %+v", i, got, MergeStamps(b, a))
		}
		l := MergeStamps(MergeStamps(a, b), c)
		r := MergeStamps(a, MergeStamps(b, c))
		if !reflect.DeepEqual(l, r) {
			t.Fatalf("iteration %d: merge is not associative: %+v vs %+v", i, l, r)
		}
		if got := MergeStamps(a, a); !reflect.DeepEqual(got, a) {
			t.Fatalf("iteration %d: merge is not idempotent: %+v vs %+v", i, got, a)
		}
	}
}

func TestValidateStamps_RefusesBadEntries(t *testing.T) {
	now := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	long := strings.Repeat("a", 257)
	m := map[string]AliasStamp{
		"good":        {Alias: "Good", Address: "good@valid.example", Time: now},
		"gone":        {Alias: "Gone", Address: "", Deleted: true, Time: now},
		"namecontrol": {Alias: "namecontrol", Address: "nc@valid.example", Name: "A\x00B\u0085C\x7f", Time: now},
		"edgefuture":  {Alias: "edgefuture", Address: "ef@valid.example", Time: now.Add(24 * time.Hour)},
		"wrong":       {Alias: "Right", Address: "r@valid.example", Time: now},
		"livebadaddr": {Alias: "livebadaddr", Address: "not an address", Time: now},
		"bad\x07":     {Alias: "bad\x07", Address: "c@valid.example", Time: now},
		"addrcontrol": {Alias: "addrcontrol", Address: "a@valid.example\x00", Time: now},
		long:          {Alias: long, Address: "la@valid.example", Time: now},
		"longname":    {Alias: "longname", Address: "ln@valid.example", Name: long, Time: now},
		"longaddr":    {Alias: "longaddr", Address: long + "@valid.example", Time: now},
		"future":      {Alias: "future", Address: "f@valid.example", Time: now.Add(24*time.Hour + time.Second)},
	}
	ok, refused := ValidateStamps(m, now)
	for _, want := range []string{"good", "gone", "namecontrol", "edgefuture"} {
		if _, present := ok[want]; !present {
			t.Errorf("valid entry %q was refused: %v", want, refused)
		}
	}
	if ok["namecontrol"].Name != "ABC" {
		t.Errorf("name controls not stripped: %q", ok["namecontrol"].Name)
	}
	refusedSet := map[string]bool{}
	for _, k := range refused {
		refusedSet[k] = true
	}
	for _, bad := range []string{"wrong", "livebadaddr", "bad\x07", "addrcontrol", long, "longname", "longaddr", "future"} {
		if !refusedSet[bad] {
			t.Errorf("bad entry %q was accepted: ok %+v refused %v", bad, ok, refused)
		}
		if _, present := ok[bad]; present {
			t.Errorf("bad entry %q is in ok", bad)
		}
	}
}

func TestValidateStamps_RefusesWholeMapOverLimit(t *testing.T) {
	now := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	m := make(map[string]AliasStamp, stampMaxEntries+1)
	for i := range stampMaxEntries + 1 {
		key := "k" + strings.Repeat("x", 0) + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676))
		m[key] = AliasStamp{Alias: key, Address: "over@limit.example", Time: now}
	}
	ok, refused := ValidateStamps(m, now)
	if len(ok) != 0 || len(refused) != len(m) {
		t.Errorf("over-limit map: ok %d, refused %d", len(ok), len(refused))
	}
}
