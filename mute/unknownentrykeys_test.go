package mute

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An entry in a scheme this build does not know is documented as kept as it
// is (SchemeHeaderRoot), so a later build can add an entry without a format
// change. A save through Update must therefore keep the whole entry,
// including fields this build does not declare, instead of marshalling only
// the Thread struct's known fields back over it.
func TestUnknownEntryKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	initial := []byte(`{"format":1,"threads":[` +
		`{"key":"<a@x>","scheme":"header-root","muted_at":"2026-01-01T00:00:00Z"},` +
		`{"key":"thread-123","scheme":"gmail-thread","muted_at":"2026-01-01T00:00:00Z","future_field":"keepme"}` +
		`]}` + "\n")
	if err := os.WriteFile(path, initial, 0o600); err != nil {
		t.Fatal(err)
	}

	when := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	changed, err := Update(path, false, func(list *List) bool {
		return list.Add(Thread{Key: "<b@x>", Scheme: SchemeHeaderRoot, MutedAt: when})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("Update reported no change for an added thread")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Threads []map[string]any `json:"threads"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	var other map[string]any
	for _, entry := range doc.Threads {
		if entry["scheme"] == "gmail-thread" {
			other = entry
		}
	}
	if other == nil {
		t.Fatalf("the gmail-thread entry was dropped by the save; file:\n%s", data)
	}
	if other["key"] != "thread-123" {
		t.Fatalf("gmail-thread entry key = %v, want thread-123; file:\n%s", other["key"], data)
	}
	if other["future_field"] != "keepme" {
		t.Fatalf("unknown field future_field of a kept-as-is entry was dropped by the save; entry=%v file:\n%s", other, data)
	}
}
