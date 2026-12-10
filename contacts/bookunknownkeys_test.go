package contacts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A save through Update must keep top-level keys of contacts.json that this
// build does not declare, as cfg_g.keepUnknownKeys does for config.json and
// account.json: a key a newer build added must not vanish on this build's
// unrelated save of the book.
func TestBookUnknownKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "contacts.json")
	initial := []byte(`{
  "contacts": [
    {
      "id": "manual:alice@example.com",
      "name": "Alice",
      "emails": ["alice@example.com"],
      "source": "manual"
    }
  ],
  "updated": "2026-01-01T00:00:00Z",
  "future_top": {"answer": 42}
}
`)
	if err := os.WriteFile(path, initial, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Update(path, func(book *Book) error {
		if len(book.Contacts) != 1 {
			t.Fatalf("loaded %d contacts, want 1", len(book.Contacts))
		}
		book.Contacts[0].Notes = "a note"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	future, ok := doc["future_top"].(map[string]any)
	if !ok {
		t.Fatalf("unknown top-level key future_top was dropped by the save; file:\n%s", data)
	}
	if future["answer"] != float64(42) {
		t.Fatalf("future_top = %v, want answer 42; file:\n%s", future, data)
	}
}
