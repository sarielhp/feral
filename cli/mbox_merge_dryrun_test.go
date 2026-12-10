package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_g"
)

// --dry-run promises no writes at all (AGENTS.md: "Under --dry-run --
// which promises no writes at all"), and every other file-writing command
// reports instead of acting under it. `mbox merge` must take the session
// for the same reason, so under --dry-run it reports what would be merged
// instead of rewriting the destination archive.
func TestMboxMergeDryRunWritesNothing(t *testing.T) {
	app.FlagReadOnly, app.FlagDryRun = false, false
	t.Cleanup(func() { app.FlagReadOnly, app.FlagDryRun = false, false })

	dir := t.TempDir()
	src := filepath.Join(dir, "src.mbox")
	dst := filepath.Join(dir, "dst.mbox")
	emA := makeTestEmail("<merge-a@test.example>", "Email A", "Wed, 02 Sep 2026 10:00:00 +0000", "u@test.com", "Body A")
	emB := makeTestEmail("<merge-b@test.example>", "Email B", "Wed, 02 Sep 2026 10:00:00 +0000", "u@test.com", "Body B")
	createMboxFile(t, src, []string{emB})
	createMboxFile(t, dst, []string{emA})
	before, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}

	session := &Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: dir, CacheRoot: dir}}}
	_, _ = captureOutput(func() error {
		return InitCLI(session).Execute([]string{"--dry-run", "mbox", "merge", src, dst})
	})

	after, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("--dry-run mbox merge rewrote the destination archive (%d bytes before, %d after); want no writes at all", len(before), len(after))
	}
}
