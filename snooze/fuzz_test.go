package snooze

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/sarielhp/feral/fileformat"
)

func FuzzSnoozeLoad(f *testing.F) {
	valid := `{"format":1,"entries":[{"account":"a","id":"1","until":"2026-12-01T00:00:00Z","from_folder":"INBOX","folder":"Snoozed","snoozed_at":"2026-11-01T00:00:00Z"}]}`
	f.Add([]byte(valid))
	f.Add([]byte{})
	f.Add([]byte(`{"format":"damaged`))
	f.Add([]byte(`{"format":2}`))
	f.Add([]byte(`{"format":99,"entries":[]}`))
	f.Add([]byte("null"))
	f.Add([]byte("[]"))

	f.Fuzz(func(t *testing.T, raw []byte) {
		dir := t.TempDir()
		path := Path(dir)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		loaded, err := Load(dir)
		if err == nil && loaded != nil {
			matched, unknown := Select(loaded.Entries, []string{"1"})
			if len(matched)+len(unknown) == 0 {
				t.Fatalf("Select returned neither match nor unknown for non-empty ref")
			}
			return
		}
		if !json.Valid(raw) {
			if err == nil {
				t.Fatalf("Load accepted invalid snooze JSON %q", raw)
			}
			if got, readErr := os.ReadFile(path); readErr != nil || !bytes.Equal(got, raw) {
				t.Fatalf("damaged snooze file changed: err=%v got=%q", readErr, got)
			}
		}
		var probe File
		if json.Unmarshal(raw, &probe) == nil && probe.Format > fileformat.Current {
			var tooNew *fileformat.TooNewError
			if !errors.As(err, &tooNew) {
				t.Fatalf("snooze format %d error = %v, want TooNewError", probe.Format, err)
			}
		}
	})
}
