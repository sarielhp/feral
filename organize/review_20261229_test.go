package organize

import (
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

func TestReviewDec29GraphMove(t *testing.T) {
	cfg := &cfg_g.Config{AccountCache: cachedir.At(t.TempDir())}
	m := &mailclient.MockMailClient{Cfg: cfg, Labels: []string{"Receipts", "Archive"}, DownloadedIDs: map[string][]email.ID{"Receipts": {"old"}}}
	m.CapabilitiesVal.IDsChangeOnMove = true
	c := mailclient.NewCheckingMailClient(m, "test", nil)
	if err := All(report.Discard(), cfg, c, "Receipts", label.FromServer("Archive")); err != nil {
		t.Fatal(err)
	}
	ids, _ := folderindex.IDs(cfg.AccountCache, "Archive")
	if slices.Contains(ids, "old") {
		t.Fatalf("stale destination IDs %v", ids)
	}
}
