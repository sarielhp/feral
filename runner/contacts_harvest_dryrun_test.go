package runner

import (
	"os"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/report"
)

// --dry-run promises no writes at all. Harvest rebuilds and saves the
// suggested-recipients history, so under --dry-run it must report without
// saving that file.
func TestContactService_HarvestDryRunWritesNothing(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := &cfg_g.Config{ReadOnly: true, DryRun: true}
	cfg.ConfigDir = tmpDir
	cfg.CacheRoot = tmpDir

	svc := ContactService{Rep: report.Discard()}
	_ = svc.Harvest(cfg)

	historyPath := contacts.DefaultHistoryPath(cfg)
	if _, err := os.Stat(historyPath); !os.IsNotExist(err) {
		t.Errorf("dry-run harvest wrote the history file %s (stat err %v); want no file written", historyPath, err)
	}
}
