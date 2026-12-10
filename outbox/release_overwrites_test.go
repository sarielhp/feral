package outbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// moveEntry (used by Hold and Release) renames an entry's files over
// whatever sits at the destination name, without reading or checking the
// destination file. Released onto an existing entry with the same ID, it
// silently destroys that entry instead of refusing.
func TestReleaseOverwrites(t *testing.T) {
	dir := t.TempDir()
	write := func(home, subject string) {
		t.Helper()
		if err := os.MkdirAll(home, 0700); err != nil {
			t.Fatal(err)
		}
		meta := `{"id":"dup","account":"work","subject":"` + subject + `","created_at":"2026-01-01T00:00:00Z"}`
		if err := os.WriteFile(filepath.Join(home, "dup.json"), []byte(meta), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "dup.eml"), []byte("body-"+subject), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(heldDir(dir), "HELD")
	write(dir, "MAIN")
	err := Release(dir, "dup")
	if err == nil {
		data, _ := os.ReadFile(filepath.Join(dir, "dup.json"))
		t.Fatalf("Release over an existing destination entry succeeded and main dup.json is now: %s; want a refusal leaving both entries intact", data)
	}
	if data, rerr := os.ReadFile(filepath.Join(dir, "dup.json")); rerr != nil || !strings.Contains(string(data), "MAIN") {
		t.Errorf("destination entry was damaged by the refused Release: %q, %v", data, rerr)
	}
}
