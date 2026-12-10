package outlook

import (
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
)

// TestFixLabelsReportsEnsureFailure: FixLabels ensures the standard folders exist and
// must report it when that fails. It currently discards every
// EnsureLabelExists error and returns nil, so a server that refuses every
// folder listing is reported as fixed.
func TestFixLabelsReportsEnsureFailure(t *testing.T) {
	ft := &backendtest.FaultTransport{Fault: backendtest.FaultServerError, Match: requestTo("GET /mailFolders")}
	c, _ := faultClient(t, ft, faultTestTimeout)
	if err := c.FixLabels(); err == nil {
		t.Fatal("FixLabels returned nil although every folder listing failed with 500; want the EnsureLabelExists failure reported")
	}
}
