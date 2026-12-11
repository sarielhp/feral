package cfg_g

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// col is one column of a fixture view.
func col(kind string) ListViewColumn { return ListViewColumn{Kind: kind} }

// hasWarning reports whether any warning holds part.
func hasWarning(warnings []string, part string) bool {
	return slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(w, part) })
}

// Every problem CheckListViews names, and its wording: the TUI logs these
// at start and `config check` prints them, so each is pinned here.
func TestCheckListViews(t *testing.T) {
	cases := []struct {
		name  string
		views []ListView
		want  []string
	}{
		{"valid", []ListView{{Name: "triage", Columns: []ListViewColumn{
			col("flags"), {Kind: "date", Width: 6}, {Kind: "sender", Width: 12, Form: "short"}, col("subject"),
		}}}, nil},
		{"empty name", []ListView{{Name: "", Columns: []ListViewColumn{col("subject")}}},
			[]string{"list_views[0]: name is empty; view skipped"}},
		{"bad characters", []ListView{{Name: "bad name!", Columns: []ListViewColumn{col("subject")}}},
			[]string{"may hold only letters, digits, '-' and '_'"}},
		{"built-in name in any case", []ListView{{Name: "Classic", Columns: []ListViewColumn{col("subject")}}},
			[]string{`list view "Classic": a built-in view has that name`}},
		{"repeated name", []ListView{
			{Name: "triage", Columns: []ListViewColumn{col("subject")}},
			{Name: "Triage", Columns: []ListViewColumn{col("subject")}},
		}, []string{`list view "Triage": repeated name`}},
		{"unknown kind", []ListView{{Name: "triage", Columns: []ListViewColumn{col("bogus"), col("subject")}}},
			[]string{`unknown column kind "bogus"; column skipped`}},
		{"no subject", []ListView{{Name: "triage", Columns: []ListViewColumn{col("sender")}}},
			[]string{`list view "triage": no subject column`}},
		{"widths outside their ranges", []ListView{{Name: "triage", Columns: []ListViewColumn{
			{Kind: "date", Width: 99}, {Kind: "sender", Width: 2}, {Kind: "flags", Width: 9}, col("subject"),
		}}}, []string{
			"date column width 99 is outside its 5-10",
			"sender column width 2 is outside its 8-40",
			"flags column width 9 is outside its fixed width 4",
		}},
		{"subject width below its minimum", []ListView{{Name: "triage", Columns: []ListViewColumn{{Kind: "subject", Width: 3}}}},
			[]string{"subject column width 3 is outside its at least 16"}},
		{"unknown sender form", []ListView{{Name: "triage", Columns: []ListViewColumn{{Kind: "sender", Form: "wide"}, col("subject")}}},
			[]string{`sender column form "wide" is unknown; treated as "name"`}},
	}
	for _, c := range cases {
		warnings := CheckListViews(c.views)
		if len(c.want) == 0 {
			if len(warnings) != 0 {
				t.Errorf("%s: warnings %v, want none", c.name, warnings)
			}
			continue
		}
		for _, want := range c.want {
			if !hasWarning(warnings, want) {
				t.Errorf("%s: warnings %v lack %q", c.name, warnings, want)
			}
		}
	}
}

// ValidListViews drops and repairs exactly what CheckListViews reports:
// unnamed, malformed, built-in-named and repeated views go, unknown
// columns go, an unknown sender form becomes "name", a missing subject is
// appended -- and widths stay as written for render to clamp.
func TestValidListViewsSkipsAndRepairs(t *testing.T) {
	views := []ListView{
		{Name: "", Columns: []ListViewColumn{col("subject")}},
		{Name: "Classic", Columns: []ListViewColumn{col("subject")}},
		{Name: "bad name", Columns: []ListViewColumn{col("subject")}},
		{Name: "triage", Columns: []ListViewColumn{
			col("bogus"), {Kind: "sender", Form: "wide"}, {Kind: "date", Width: 99},
		}},
		{Name: "triage", Columns: []ListViewColumn{col("subject")}},
		{Name: "other", Columns: []ListViewColumn{col("subject")}},
	}
	valid := ValidListViews(views)
	if len(valid) != 2 || valid[0].Name != "triage" || valid[1].Name != "other" {
		t.Fatalf("valid views = %+v, want triage then other", valid)
	}
	cols := valid[0].Columns
	wantKinds := []string{"sender", "date", "subject"}
	if len(cols) != len(wantKinds) {
		t.Fatalf("triage columns = %+v, want kinds %v", cols, wantKinds)
	}
	for i, want := range wantKinds {
		if cols[i].Kind != want {
			t.Errorf("column %d kind %q, want %q", i, cols[i].Kind, want)
		}
	}
	if cols[0].Form != "name" {
		t.Errorf("unknown sender form repaired to %q, want name", cols[0].Form)
	}
	if cols[1].Width != 99 {
		t.Errorf("out-of-range width kept as %d for render to clamp, want 99", cols[1].Width)
	}
	if views[3].Columns[0].Kind != "bogus" || views[3].Columns[1].Form != "wide" {
		t.Errorf("the input views were changed in place: %+v", views[3])
	}
}

// list_views round-trips through a load and save in the canonical layout,
// an unknown column kind kept as written, and keys this build does not
// know on a view and on a column kept too.
func TestListViewsRoundTripKeepsUnknownKeys(t *testing.T) {
	ForbidConfigWrites(false)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	writeTestFile(t, configPath, `{"username": "u", "accounts": [{"name": "work", "type": "jmap"}],
		"list_views": [{"name": "triage", "future_view": true, "columns": [
			{"kind": "bogus", "width": 3, "future_col": 7},
			{"kind": "flags"}, {"kind": "sender", "width": 12, "form": "short"}, {"kind": "subject"}]}]}`)

	loadAndSave(t, configPath)
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"list_views"`, `"future_view": true`, `"future_col": 7`, `"kind": "bogus"`, `"form": "short"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("saved config.json lacks %s:\n%s", want, data)
		}
	}

	fc, err := LoadConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(fc.ListViews) != 1 {
		t.Fatalf("list_views = %+v, want the one triage view", fc.ListViews)
	}
	view := fc.ListViews[0]
	if string(view.Extra["future_view"]) != "true" {
		t.Errorf("view's unknown key = %s, want true", view.Extra["future_view"])
	}
	if got := view.Columns[0]; got.Kind != "bogus" || got.Width != 3 || string(got.Extra["future_col"]) != "7" {
		t.Errorf("unknown column round-tripped as %+v, want bogus/3 with future_col 7", got)
	}
	if got := view.Columns[2]; got.Kind != "sender" || got.Width != 12 || got.Form != "short" {
		t.Errorf("sender column = %+v, want sender/12/short", got)
	}

	// A second load and save writes the same bytes.
	loadAndSave(t, configPath)
	again, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(again) {
		t.Errorf("a load and save changed the canonical bytes:\nbefore:\n%s\nafter:\n%s", data, again)
	}
}

// The file's list_views land on the runtime Config's Prefs, beside
// tui_key_hints, where the TUI reads them.
func TestListViewsLandOnTheConfig(t *testing.T) {
	config := newDefaultConfig(t.TempDir())
	fc := &FileConfig{ListViews: []ListView{{Name: "triage", Columns: []ListViewColumn{col("subject")}}}}
	applyFileFilterAndToolConfig(config, fc)
	if len(config.ListViews) != 1 || config.ListViews[0].Name != "triage" {
		t.Fatalf("config views = %+v, want the file's triage", config.ListViews)
	}
}

// docView is one list view as generic JSON, for the sync tests' edits.
func docView(name string, cols ...any) map[string]any {
	return map[string]any{"name": name, "columns": cols}
}

// docColumn is one column as generic JSON.
func docColumn(kind string) map[string]any { return map[string]any{"kind": kind} }

// docListViewNames are the names of doc's list_views, in order.
func docListViewNames(doc map[string]any) []string {
	list, _ := doc["list_views"].([]any)
	names := make([]string, 0, len(list))
	for _, e := range list {
		names = append(names, entryName(e))
	}
	return names
}

// setDocViews replaces doc's list_views.
func setDocViews(views ...any) func(map[string]any) {
	return func(v map[string]any) { v["list_views"] = views }
}

// Two machines that each add a different view since the last sync merge
// by name: each takes the other's, neither loses its own.
func TestSync_ListViewsMergeByName(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	a.edit("config.json", setDocViews(docView("from-a", docColumn("flags"), docColumn("subject"))))
	a.sync(syncDir, SyncOptions{})
	b.edit("config.json", setDocViews(docView("from-b", docColumn("date"), docColumn("subject"))))
	rep := b.sync(syncDir, SyncOptions{})
	if len(rep.Conflicts) != 0 {
		t.Fatalf("conflicts = %+v, want the different views merged", rep.Conflicts)
	}
	if got := docListViewNames(b.doc("config.json")); !slices.Equal(got, []string{"from-a", "from-b"}) {
		t.Fatalf("B's views = %v, want from-a (theirs) then from-b (its addition)", got)
	}
	a.sync(syncDir, SyncOptions{})
	if got := docListViewNames(a.doc("config.json")); !slices.Equal(got, []string{"from-a", "from-b"}) {
		t.Errorf("A's views = %v, want both after its next sync", got)
	}
}

// A list view is one layout and merges whole, as a link does: two
// machines changing the same view differently conflict on the view,
// never blend one side's columns with the other's.
func TestSync_AListViewMergesWhole(t *testing.T) {
	a, b, syncDir := twoMachines(t)
	a.edit("config.json", setDocViews(docView("shared", docColumn("flags"), docColumn("subject"))))
	a.sync(syncDir, SyncOptions{})
	b.sync(syncDir, SyncOptions{})
	a.edit("config.json", setDocViews(docView("shared",
		map[string]any{"kind": "date", "width": 6}, docColumn("subject"))))
	a.sync(syncDir, SyncOptions{})
	b.edit("config.json", setDocViews(docView("shared",
		map[string]any{"kind": "sender", "width": 12}, docColumn("subject"))))
	rep := b.sync(syncDir, SyncOptions{})
	if len(rep.Conflicts) != 1 || rep.Conflicts[0].Path != "list_views.shared" {
		t.Fatalf("conflicts = %+v, want the view shared whole", rep.Conflicts)
	}
}

// A pull adds a view this machine lacks, and keeps this machine's view
// where both have one under the same name, differently.
func TestPullConfigListViews(t *testing.T) {
	local := pullFixture(t, `{"accounts": [{"name": "work", "type": "jmap"}],
		"list_views": [
			{"name": "triage", "columns": [{"kind": "flags"}, {"kind": "subject"}]},
			{"name": "same", "columns": [{"kind": "subject"}]}]}`)
	remote := pullFixture(t, `{"accounts": [{"name": "work", "type": "jmap"}],
		"list_views": [
			{"name": "triage", "columns": [{"kind": "date", "width": 6}, {"kind": "subject"}]},
			{"name": "same", "columns": [{"kind": "subject"}]},
			{"name": "extra", "columns": [{"kind": "sender", "width": 9}, {"kind": "subject"}]}]}`)
	rep, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	if len(local.ListViews) != 3 {
		t.Fatalf("list_views = %+v, want triage, same and the pulled extra", local.ListViews)
	}
	if got := local.ListViews[0].Columns[0].Kind; got != "flags" {
		t.Errorf("a view both have became the other machine's: columns %+v, want flags first", local.ListViews[0].Columns)
	}
	if got := local.ListViews[2]; got.Name != "extra" || got.Columns[0].Kind != "sender" {
		t.Errorf("the view only remote had was not added whole: %+v", got)
	}
	if !hasLine(rep.Added, "list_views.extra") {
		t.Errorf("added = %v, want list_views.extra", rep.Added)
	}
	if !hasLine(rep.Kept, "list_views.triage") {
		t.Errorf("kept = %v, want list_views.triage", rep.Kept)
	}
	if again, _ := PullConfig(local, remote); len(again.Added) != 0 {
		t.Errorf("a second pull added %v", again.Added)
	}
}
