package runner

import (
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/report"
)

// --dry-run promises no writes at all. Purge removes an address from the
// suggested-recipients history, so under --dry-run the history must be left
// unchanged.
func TestContactService_PurgeDryRunKeepsHistory(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := &cfg_g.Config{ReadOnly: true, DryRun: true}
	cfg.ConfigDir = tmpDir
	cfg.CacheRoot = tmpDir

	hist := contacts.NewHistoryBook()
	hist.Entries = append(hist.Entries, contacts.ScoredContact{
		Contact:   contacts.Contact{Name: "Bob", Emails: []string{"bob@example.com"}},
		Frequency: 3,
	})
	historyPath := contacts.DefaultHistoryPath(cfg)
	if err := contacts.SaveHistory(historyPath, hist); err != nil {
		t.Fatal(err)
	}

	_ = (ContactService{Rep: report.Discard()}).Purge(cfg, "bob@example.com")

	hb, err := contacts.LoadHistory(historyPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(hb.Entries) != 1 {
		t.Errorf("dry-run purge changed the history: %+v; want bob@example.com kept", hb.Entries)
	}
}
