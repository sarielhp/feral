package train

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/fileformat"
)

func FuzzLedgerOpen(f *testing.F) {
	seeds := []string{
		`[]`, `["a","b"]`, `{"a":true,"b":true}`, `{"format":2,"ids":["a"]}`,
		`{"format":1,"ids":["a"]}`, `{}`, ``, `not json`, `null`, `[""]`,
		`{"a":false}`,
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		path := filepath.Join(t.TempDir(), "trained.json")
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		checkTooNewLedgerUntouched(t, path, raw)
		l, err := Open(path)
		if err == nil {
			checkLedgerRoundTrip(t, path, l)
		}
		if OpenOrEmpty(path) == nil {
			t.Error("OpenOrEmpty returned nil")
		}
	})
}

func checkTooNewLedgerUntouched(t *testing.T, path string, raw []byte) {
	t.Helper()
	if !isWrappedNewerFormat(raw) {
		return
	}
	_, err := Open(path)
	var tooNew *fileformat.TooNewError
	if !errors.As(err, &tooNew) {
		t.Errorf("Open error = %v, want TooNewError", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, raw) {
		t.Error("a newer ledger was changed on disk")
	}
}

func isWrappedNewerFormat(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	var probe struct {
		Format int `json:"format"`
	}
	if json.Unmarshal(trimmed, &probe) != nil {
		return false
	}
	return probe.Format > 1
}

func checkLedgerRoundTrip(t *testing.T, path string, l *Ledger) {
	t.Helper()
	if err := l.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reopened.Len() != l.Len() {
		t.Errorf("Len = %d after reopen, want %d", reopened.Len(), l.Len())
	}
	if !slices.Equal(reopened.IDs(), l.IDs()) {
		t.Errorf("IDs = %v after reopen, want %v", reopened.IDs(), l.IDs())
	}
}

func FuzzLedgerMutations(f *testing.F) {
	seeds := [][3]string{
		{"a", "b", "c"},
		{"a", "a", "b"},
		{"", "b", ""},
		{"日本", "é", "😀"},
		{strings.Repeat("x", 512), "id2", "id3"},
		{`"`, `\`, "\n"},
		{"\x00", "a\x00b", "\x01"},
	}
	for _, seed := range seeds {
		f.Add(seed[0], seed[1], seed[2])
	}
	f.Fuzz(func(t *testing.T, id1, id2, id3 string) {
		path := filepath.Join(t.TempDir(), "trained.json")
		runLedgerMutations(t, path, [3]string{id1, id2, id3})
	})
}

func runLedgerMutations(t *testing.T, path string, ids [3]string) {
	t.Helper()
	l, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := l.Add(ids[0]); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := l.AddAll([]string{ids[0], ids[1]}); err != nil {
		t.Fatalf("AddAll: %v", err)
	}
	if _, err := l.Remove(ids[1]); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := l.RemoveAll([]string{ids[2], ids[1]}); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}
	checkLedgerAfterMutations(t, path, l, ids)
}

func checkLedgerAfterMutations(t *testing.T, path string, l *Ledger, ids [3]string) {
	t.Helper()
	if l.Has("") {
		t.Error("empty ID was recorded")
	}
	wantHas := [3]bool{l.Has(ids[0]), l.Has(ids[1]), l.Has(ids[2])}
	wantLen := l.Len()
	wantIDs := l.IDs()
	if err := l.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reopened.Len() != wantLen {
		t.Errorf("Len = %d after reopen, want %d", reopened.Len(), wantLen)
	}
	if !slices.Equal(reopened.IDs(), wantIDs) {
		t.Errorf("IDs = %v after reopen, want %v", reopened.IDs(), wantIDs)
	}
	for i, id := range ids {
		if reopened.Has(id) != wantHas[i] {
			t.Errorf("Has(%q) = %v after reopen, want %v", id, reopened.Has(id), wantHas[i])
		}
	}
}
