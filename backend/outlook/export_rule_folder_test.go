package outlook

import (
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cfg_acc"
)

// TestExportSingleRuleReportsUnresolvableFolder: exportSingleRule must fail when the rule's
// destination folder cannot be resolved or created -- its other failures
// (marshal, POST) are returned and ExportRules stops on them. It currently
// discards both the EnsureLabelExists error and the second lookup error
// and returns nil for an empty folder ID, so the rule is silently not
// exported while ExportRules goes on to report success.
func TestExportSingleRuleReportsUnresolvableFolder(t *testing.T) {
	ft := &backendtest.FaultTransport{Fault: backendtest.FaultServerError, Match: requestTo("GET /mailFolders")}
	c, _ := faultClient(t, ft, faultTestTimeout)
	err := c.exportSingleRule(cfg_acc.Rule{Label: "Archive", Sender: "spam@example.com"}, 0)
	if err == nil {
		t.Fatal("exportSingleRule returned nil although the destination folder could not be listed or created; want the failure reported")
	}
}
