package mute

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/email"
)

// Remove unmutes the thread named key. When the record on disk holds that
// thread twice (the same key, in different case, which Same folds), removing
// it must leave it unmuted: deleting only the first entry and reporting the
// unmute while the duplicate still matches leaves the thread muted.
func TestRemoveDuplicate(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	initial := []byte(`{"format":1,"threads":[` +
		`{"key":"<a@x>","scheme":"header-root","muted_at":"2026-01-01T00:00:00Z"},` +
		`{"key":"<A@x>","scheme":"header-root","muted_at":"2026-01-01T00:00:00Z"}` +
		`]}` + "\n")
	if err := os.WriteFile(path, initial, 0o600); err != nil {
		t.Fatal(err)
	}

	changed, err := Update(path, false, func(list *List) bool {
		return list.Remove("<a@x>")
	})
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatalf("Remove of a muted thread reported no change")
	}

	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Threads) != 0 {
		t.Errorf("unmute left %d entr(ies) for the thread: %+v", len(back.Threads), back.Threads)
	}
	if _, muted := back.Match(&email.Email{MessageID: "<a@x>"}); muted {
		t.Error("thread still matches as muted after a reported unmute")
	}
}
