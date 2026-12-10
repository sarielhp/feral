package outlook

import (
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
)

// TestDeleteFilterRejectsGarbage200: DeleteFilter must not take a 200 that
// is not Graph's answer as a deleted rule. A 200 is accepted for
// compatibility only with Graph's JSON (graphActionAnswer, in this
// package); a captive portal's HTML page must be an error, not a deleted
// filter that is still on the server.
func TestDeleteFilterRejectsGarbage200(t *testing.T) {
	ft := &backendtest.FaultTransport{Fault: backendtest.FaultGarbage, Match: requestTo("DELETE /messagerules/r1")}
	c, _ := faultClient(t, ft, faultTestTimeout)
	if err := c.DeleteFilter("r1"); err == nil {
		t.Fatal("DeleteFilter returned nil after Graph answered 200 with an HTML page instead of deleting the rule; want an error")
	}
}
