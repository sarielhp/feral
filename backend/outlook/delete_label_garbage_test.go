package outlook

import (
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/label"
)

// TestDeleteLabelRejectsGarbage200: DeleteLabel must not take a 200 that is
// not Graph's answer as a deleted folder. As in DeleteFilter, a 200 is
// accepted only with Graph's JSON (graphActionAnswer, in this
// package); a captive portal's HTML page must be an error, not a folder
// reported deleted that is still on the server.
func TestDeleteLabelRejectsGarbage200(t *testing.T) {
	ft := &backendtest.FaultTransport{Fault: backendtest.FaultGarbage, Match: requestTo("DELETE /mailFolders/f-archive")}
	c, _ := faultClient(t, ft, faultTestTimeout)
	if err := c.DeleteLabel(label.FromServer("Archive")); err == nil {
		t.Fatal("DeleteLabel returned nil after Graph answered 200 with an HTML page instead of deleting the folder; want an error")
	}
}
