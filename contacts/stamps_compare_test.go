package contacts

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func compareTestStamp(alias, addr, host string, at time.Time) AliasStamp {
	return AliasStamp{Alias: alias, Address: addr, Name: "N " + alias, Time: at, Host: host}
}

func TestTableChangesClassifiesEachKind(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)
	from := map[string]AliasStamp{
		"same":        compareTestStamp("Same", "same@table.example", "a", t0),
		"gone":        compareTestStamp("gone", "gone@table.example", "a", t0),
		"moved":       compareTestStamp("moved", "old@table.example", "a", t0),
		"movedspell":  compareTestStamp("mix", "old@table.example", "a", t0),
		"respell":     compareTestStamp("bob", "bob@table.example", "a", t0),
		"reborn":      {Alias: "reborn", Deleted: true, Time: t0, Host: "a"},
		"deadchanged": {Alias: "dead", Deleted: true, Time: t0, Host: "a"},
	}
	to := map[string]AliasStamp{
		"same":        {Alias: "Same", Address: "same@table.example", Name: "Other", Time: t0.Add(time.Hour), Host: "b"},
		"gone":        {Alias: "gone", Deleted: true, Time: t0.Add(time.Hour), Host: "b"},
		"moved":       compareTestStamp("moved", "new@table.example", "b", t0.Add(time.Hour)),
		"movedspell":  compareTestStamp("Mix", "new@table.example", "b", t0.Add(time.Hour)),
		"respell":     compareTestStamp("Bob", "bob@table.example", "b", t0.Add(time.Hour)),
		"reborn":      compareTestStamp("reborn", "reborn@table.example", "b", t0.Add(time.Hour)),
		"added":       compareTestStamp("added", "added@table.example", "b", t0.Add(time.Hour)),
		"deadchanged": {Alias: "DEAD", Deleted: true, Time: t0.Add(time.Hour), Host: "b"},
	}
	got := TableChanges(from, to)
	var keys []string
	kinds := map[string]string{}
	for _, ch := range got {
		keys = append(keys, ch.Key)
		kinds[ch.Key] = ch.Kind
	}
	wantKeys := []string{"added", "gone", "moved", "movedspell", "reborn", "respell"}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Fatalf("changed keys = %v, want %v; kinds %v", keys, wantKeys, kinds)
	}
	want := map[string]string{
		"added": "add", "gone": "delete", "moved": "repoint",
		"movedspell": "repoint", "reborn": "add", "respell": "respell",
	}
	for key, kind := range want {
		if kinds[key] != kind {
			t.Errorf("%s kind = %q, want %q", key, kinds[key], kind)
		}
	}
	for _, ch := range got {
		if ch.Key == "moved" && (ch.Old.Address != "old@table.example" || ch.New.Address != "new@table.example") {
			t.Errorf("moved old/new = %+v / %+v", ch.Old, ch.New)
		}
	}
}

func compareTestBook(stamps map[string]AliasStamp) *Book {
	return &Book{
		Contacts: []Contact{
			{ID: "manual:stay@table.example", Name: "Stay", Emails: []string{"stay@table.example"}, Aliases: []string{"Stay"}, Source: SourceManual},
			{ID: "manual:gone@table.example", Name: "Gone", Emails: []string{"gone@table.example"}, Aliases: []string{"gone"}, Source: SourceManual},
			{ID: "manual:old@table.example", Name: "Moved", Emails: []string{"old@table.example"}, Aliases: []string{"moved", "mix"}, Source: SourceManual},
			{ID: "manual:bob@table.example", Name: "Bob", Emails: []string{"bob@table.example"}, Aliases: []string{"bob"}, Source: SourceManual},
		},
		AliasStamps: &AliasStamps{Format: AliasStampsFormat, Entries: stamps},
	}
}

func TestPreviewStampsClassifiesAndWritesNothing(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	stampTestPin(t, now, "here")
	t0 := now.Add(-time.Hour)
	path := stampTestPath(t)
	current := map[string]AliasStamp{
		"stay":  compareTestStamp("Stay", "stay@table.example", "old", t0),
		"gone":  compareTestStamp("gone", "gone@table.example", "old", t0),
		"moved": compareTestStamp("moved", "old@table.example", "old", t0),
		"mix":   compareTestStamp("mix", "old@table.example", "old", t0),
		"bob":   compareTestStamp("bob", "bob@table.example", "old", t0),
		"dead":  {Alias: "dead", Deleted: true, Time: t0, Host: "old"},
	}
	if err := SaveBook(path, compareTestBook(current)); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t1 := now.Add(-time.Minute)
	incoming := map[string]AliasStamp{
		"stay":  {Alias: "Stay", Address: "stay@table.example", Name: "Renamed", Time: t1, Host: "new"},
		"gone":  {Alias: "gone", Deleted: true, Time: t1, Host: "new"},
		"moved": compareTestStamp("moved", "new@table.example", "new", t1),
		"mix":   compareTestStamp("Mix", "old@table.example", "new", t1),
		"bob":   compareTestStamp("Bob", "bob@table.example", "new", t1),
		"dead":  compareTestStamp("dead", "dead@table.example", "new", t1),
		"fresh": compareTestStamp("fresh", "fresh@table.example", "new", t1),
	}
	changes, err := PreviewStamps(path, incoming)
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := []string{"bob", "dead", "fresh", "gone", "mix", "moved"}
	if len(changes) != len(wantOrder) {
		t.Fatalf("changes = %+v, want keys %v", changes, wantOrder)
	}
	for i, key := range wantOrder {
		if changes[i].Key != key {
			t.Errorf("change %d key = %q, want %q", i, changes[i].Key, key)
		}
	}
	wantKinds := map[string]string{
		"dead": "add", "fresh": "add", "gone": "delete",
		"mix": "respell", "moved": "repoint", "bob": "respell",
	}
	for _, ch := range changes {
		if ch.Kind != wantKinds[ch.Key] {
			t.Errorf("%s kind = %q, want %q", ch.Key, ch.Kind, wantKinds[ch.Key])
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("PreviewStamps rewrote contacts.json")
	}
}

func TestPreviewStampsSeedsMissingTableInMemory(t *testing.T) {
	path := stampTestPath(t)
	book := &Book{Contacts: []Contact{
		{ID: "manual:seed@table.example", Name: "Seed", Emails: []string{"seed@table.example"}, Aliases: []string{"seed"}, Source: SourceManual},
	}}
	if err := SaveBook(path, book); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := PreviewStamps(path, map[string]AliasStamp{})
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 0 {
		t.Errorf("seeding changes = %+v, want none", changes)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("seeding PreviewStamps rewrote contacts.json")
	}
}

func TestExportStampsSeedsAndReconcilesWithoutWriting(t *testing.T) {
	t.Run("missing table seeds at zero time", func(t *testing.T) {
		path := stampTestPath(t)
		book := &Book{Contacts: []Contact{
			{ID: "manual:seed@table.example", Name: "Seed", Emails: []string{"seed@table.example"}, Aliases: []string{"seed"}, Source: SourceManual},
		}}
		if err := SaveBook(path, book); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := ExportStamps(path)
		if err != nil {
			t.Fatal(err)
		}
		want := AliasStamp{Alias: "seed", Address: "seed@table.example", Name: "Seed"}
		if entries["seed"] != want {
			t.Errorf("seeded entry = %+v, want %+v", entries["seed"], want)
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatal("ExportStamps rewrote contacts.json")
		}
	})

	t.Run("outside change reconciles in memory", func(t *testing.T) {
		now := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)
		stampTestPin(t, now, "here")
		path := stampTestPath(t)
		book := &Book{
			Contacts: []Contact{
				{ID: "manual:out@table.example", Name: "Out", Emails: []string{"out@table.example"}, Aliases: []string{"outside"}, Source: SourceManual},
			},
			AliasStamps: &AliasStamps{Format: AliasStampsFormat, Entries: map[string]AliasStamp{}},
		}
		if err := SaveBook(path, book); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var entries map[string]AliasStamp
		var exportErr error
		stderr := stampTestStderr(t, func() { entries, exportErr = ExportStamps(path) })
		if exportErr != nil {
			t.Fatal(exportErr)
		}
		got := entries["outside"]
		if got.Address != "out@table.example" || !got.Time.Equal(now) || got.Host != "here" {
			t.Errorf("reconciled entry = %+v", got)
		}
		if !strings.Contains(stderr, "outside") {
			t.Errorf("reconcile warning = %q, want the alias named", stderr)
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatal("reconciling ExportStamps rewrote contacts.json")
		}
	})
}
