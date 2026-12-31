package outbox

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/fileformat"
)

func FuzzOutboxListAndGet(f *testing.F) {
	const id = "fuzzid"
	eml := []byte("Subject: hi\r\n\r\nbody")
	valid1 := `{"id":"fuzzid","account":"a","to":["x@example.com"],"subject":"s","created_at":"2026-12-01T00:00:00Z","attempts":0}`
	valid2 := `{"id":"fuzzid","account":"a","to":["x@example.com"],"subject":"s","created_at":"2026-12-01T00:00:00Z","attempts":0,"format":2,"send_after":"2026-12-02T00:00:00Z"}`
	f.Add([]byte(valid1), eml, false)
	f.Add([]byte(valid2), eml, true)
	f.Add([]byte(`{"format":99}`), eml, false)
	f.Add([]byte(`{"id":"fuzzid","subject":`), eml, false)
	f.Add([]byte{}, eml, false)
	f.Add([]byte("null"), eml, false)
	f.Add([]byte("[]"), eml, false)

	f.Fuzz(func(t *testing.T, metaRaw, emlRaw []byte, scheduled bool) {
		dir := t.TempDir()
		home := dir
		if scheduled {
			home = filepath.Join(dir, scheduledSubdir)
			if err := os.MkdirAll(home, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(home, id+".json"), metaRaw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, id+".eml"), emlRaw, 0o600); err != nil {
			t.Fatal(err)
		}
		entries, listErr := List(dir)
		_, _, getErr := Get(dir, id)
		if !json.Valid(metaRaw) {
			if getErr == nil {
				t.Fatalf("Get returned nil error for invalid JSON %q", metaRaw)
			}
			if listErr == nil {
				t.Fatalf("List returned nil error for invalid JSON %q", metaRaw)
			}
			assertDamagedOutboxEntry(t, entries, id)
		}
		var probe struct {
			Format int `json:"format"`
		}
		if json.Valid(metaRaw) && json.Unmarshal(metaRaw, &probe) == nil && probe.Format > EntryFormat {
			var tooNew *fileformat.TooNewError
			if !errors.As(getErr, &tooNew) {
				t.Fatalf("Get error = %v, want *fileformat.TooNewError for format %d", getErr, probe.Format)
			}
		}
	})
}

func assertDamagedOutboxEntry(t *testing.T, entries []Entry, id string) {
	t.Helper()
	for _, e := range entries {
		if e.ID != id {
			continue
		}
		if !e.Damaged {
			t.Fatalf("entry %q not marked Damaged: %+v", id, e)
		}
		return
	}
	t.Fatalf("List did not list damaged entry %q (entries: %+v)", id, entries)
}
