package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/report"
)

// --dry-run promises no writes at all. Importing a Mutt alias file writes
// the contacts book, so under --dry-run (which sets --read-only with it) it
// must not save anything.
func TestContactService_ImportMuttDryRunWritesNothing(t *testing.T) {
	tmpDir := t.TempDir()
	muttFile := filepath.Join(tmpDir, "aliases")
	if err := os.WriteFile(muttFile, []byte("alias alice Alice Smith <alice@example.com>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{ReadOnly: true, DryRun: true}
	cfg.ConfigDir = tmpDir
	cfg.CacheRoot = tmpDir
	cfg.Paths.MuttAliases = muttFile

	svc := ContactService{Rep: report.Discard()}
	_ = svc.ImportMutt(cfg, muttFile)

	bookPath := contacts.DefaultPath(cfg)
	if _, err := os.Stat(bookPath); !os.IsNotExist(err) {
		t.Errorf("dry-run import-mutt wrote the contacts book %s (stat err %v); want no book written", bookPath, err)
	}
}
