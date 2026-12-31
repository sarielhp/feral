package keymap

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzKeymapParse(f *testing.F) {
	seeds := []string{
		`{"format":1,"list":{"archive":"A"}}`,
		`{"list":{"archive":"d","delete":"E"}}`,
		`{"list":{"archive":"e"}}`,
		`{"list":{"archive":["A","A"]}}`,
		`{"list":{"archive":"q"}}`,
		`{"list":{"archive":"alt+x"}}`,
		`{"unknown":{"a":"b"}}`,
		`{"list":{"nope":"x"}}`,
		`{"format":2}`,
		`{"list":{"archive":"A","archive":"B"}}`,
		`{"list":{"archive":[]}}`,
		`{}`,
		`[]`,
		`not json`,
		``,
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		tbl := testTable()
		km, err := Parse(tbl, FileName, data)
		if err == nil {
			checkKeymapInvariants(t, tbl, km)
		}
		checkLoadAgrees(t, tbl, data, err == nil)
	})
}

func checkKeymapInvariants(t *testing.T, tbl *Table, km *Keymap) {
	t.Helper()
	for _, g := range tbl.Groups {
		owner := map[string]string{}
		for _, b := range g.Bindings {
			checkActionKeys(t, tbl, km, g.Name, b, owner)
		}
	}
}

func checkActionKeys(t *testing.T, tbl *Table, km *Keymap, group string, b Binding, owner map[string]string) {
	t.Helper()
	for _, k := range km.Keys(group, b.Action) {
		if r := tbl.reserved(k); r != "" {
			t.Errorf("%s.%s: key %q is reserved: %s", group, b.Action, k, r)
		}
		if got := km.Action(group, k); got != b.Action {
			t.Errorf("%s key %q maps to %q, want %q", group, k, got, b.Action)
		}
		prev, seen := owner[k]
		if seen && prev != b.Action {
			t.Errorf("%s key %q shared by %q and %q", group, k, prev, b.Action)
		}
		owner[k] = b.Action
	}
}

func checkLoadAgrees(t *testing.T, tbl *Table, data []byte, parseOK bool) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), data, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(tbl, dir)
	if (err == nil) != parseOK {
		t.Errorf("Load error = %v, Parse success = %v", err, parseOK)
	}
}

func FuzzKeymapNormalize(f *testing.F) {
	seeds := []string{
		"a", "A", " ", "space", "ctrl+f", "alt+x", "shift+left",
		"f1", "enter", "", "ctrl+", "\x1b[A", "日本", "CTRL+A",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		_ = Display(raw)
		_ = DisplayKeys([]string{raw})
		norm, err := Normalize(raw)
		if err != nil {
			return
		}
		norm2, err2 := Normalize(norm)
		if err2 != nil || norm2 != norm {
			t.Errorf("Normalize(%q) = %q; Normalize(%q) = %q, %v", raw, norm, norm, norm2, err2)
		}
	})
}
