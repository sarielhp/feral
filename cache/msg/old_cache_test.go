package msg

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
)

// A pre-message_info.bin cache -- message_index.json plus bodies under
// messages/YYYY/MM/DD, and no message_info.bin at all -- is exactly the layout
// migrateOldCache exists to migrate. It must load as that old cache (migrated
// to the index), never silently as an empty one.
func TestOldCacheMigration(t *testing.T) {
	dir := t.TempDir()
	acc := cachedir.At(dir)

	emlDir := filepath.Join(dir, "messages", "2025", "04", "04")
	if err := os.MkdirAll(emlDir, 0700); err != nil {
		t.Fatalf("mkdir messages: %v", err)
	}
	if err := os.WriteFile(filepath.Join(emlDir, "old1.eml"), []byte(sampleRaw), 0600); err != nil {
		t.Fatalf("writing old body: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "message_index.json"), []byte(`{"old1":"20250404"}`), 0600); err != nil {
		t.Fatalf("writing old index: %v", err)
	}
	// Deliberately no message_info.bin: this is the old layout.

	exists, err := Exists(acc, "old1")
	if err != nil {
		t.Fatalf("Exists on an old-format cache: %v", err)
	}
	if !exists {
		t.Fatalf("Exists(old1) = false on an old-format cache; the pre-bin layout loaded as empty instead of migrating")
	}
	info, err := GetInfo(acc, "old1")
	if err != nil {
		t.Fatalf("GetInfo on an old-format cache: %v", err)
	}
	if !info.Date.Equal(time.Date(2025, 4, 4, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("migrated record has date %v, want 2025-04-04", info.Date)
	}
	if _, err := Read(acc, "old1"); err != nil {
		t.Errorf("migrated body is unreadable: %v", err)
	}
}
