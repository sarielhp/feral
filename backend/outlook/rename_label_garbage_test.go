package outlook

import (
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/label"
)

// TestRenameLabelRejectsGarbage200: RenameLabel must not take a 200 that is
// not Graph's answer as a renamed folder. decodeGraphAnswer exists for
// exactly this -- a captive portal's 200 page "used to be taken as success
// on the status alone" for move/delete/mark/send -- and
// graphActionAnswer accepts a 200 only with Graph's JSON.
// RenameLabel checks the status alone, invalidates the folder cache and
// reports the rename done although Graph never answered.
func TestRenameLabelRejectsGarbage200(t *testing.T) {
	ft := &backendtest.FaultTransport{Fault: backendtest.FaultGarbage, Match: requestTo("PATCH /mailFolders/f-archive")}
	c, _ := faultClient(t, ft, faultTestTimeout)
	err := c.RenameLabel(archive, label.FromServer("Renamed"))
	if err == nil {
		t.Fatal("RenameLabel returned nil after Graph answered 200 with an HTML page instead of the folder; want an error")
	}
}
