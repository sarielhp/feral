package cfg_g

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A damaged sync_dir config.json must stop the sync, as the loader refuses
// it (readSyncDoc): accounts written as a string, not the list every build
// writes, is damaged. Reading it as a config with no accounts removes every
// live account from this machine's config.json.
func TestSyncAccounts(t *testing.T) {
	ForbidConfigWrites(false)
	t.Cleanup(func() { ForbidConfigWrites(false) })
	_, b, syncDir := twoMachines(t)

	p := filepath.Join(syncDir, "config.json")
	if err := os.WriteFile(p, []byte(`{"format":1,"limit":50,"accounts":"junk"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	liveBefore, _ := os.ReadFile(filepath.Join(b.dir, "config.json"))
	_, err := SyncConfig(b.dir, syncDir, SyncOptions{})
	if err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("SyncConfig with a damaged sync_dir config.json = %v, want a refusal naming it damaged", err)
	}
	if got, _ := os.ReadFile(filepath.Join(b.dir, "config.json")); string(got) != string(liveBefore) {
		t.Errorf("a refused sync changed the live config.json:\n%s", got)
	}
}
