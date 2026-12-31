package outlook

import (
	"net/http"
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/report"
)

func TestPoliticalAuditDoesNotAct(t *testing.T) {
	ft := &backendtest.FaultTransport{Match: func(r *http.Request) bool { return r.Method != http.MethodGet }}
	c, _ := faultClient(t, ft, faultTestTimeout)
	c.rep = report.Discard()
	c.config = backendtest.AuditConfig(t, "outlook", "m1")
	backendtest.AuditMustNotAct(t, c.config, c.ShowPoliticalSpam, ft.Matched)
}
