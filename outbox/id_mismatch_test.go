package outbox

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// An entry file whose internal id does not match its filename is damaged:
// readMeta accepts it unchecked, and writeMeta then writes the updated
// metadata to the internal id's filename, overwriting a different entry
// that was never read. Recording an attempt must either fail closed or
// update the file that was actually read -- never destroy its neighbour.
func TestIDMismatchWrite(t *testing.T) {
	dir := t.TempDir()
	write := func(id, meta string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte(meta), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id+".eml"), []byte("body-"+id), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("ida", `{"id":"idb","account":"work","subject":"AAA","created_at":"2026-01-01T00:00:00Z"}`)
	write("idb", `{"id":"idb","account":"other","subject":"BBB","created_at":"2026-01-02T00:00:00Z"}`)
	before, err := os.ReadFile(filepath.Join(dir, "idb.json"))
	if err != nil {
		t.Fatal(err)
	}
	recErr := RecordAttempt(dir, "ida", errors.New("boom"))
	after, err := os.ReadFile(filepath.Join(dir, "idb.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("RecordAttempt(ida) overwrote the never-read entry idb.json (err=%v):\nbefore: %s\nafter:  %s", recErr, before, after)
	}
	if recErr == nil {
		data, err := os.ReadFile(filepath.Join(dir, "ida.json"))
		if err != nil {
			t.Fatal(err)
		}
		var got Entry
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if got.Attempts != 1 {
			t.Errorf("RecordAttempt(ida) reported success but ida.json still has attempts=%d; the update went to the wrong file", got.Attempts)
		}
	}
}
