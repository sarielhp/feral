package outlook

import (
	"net/http"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/report"
)

// TestExportRuleRejectsGarbage200: exporting a rule must not take a 200
// that is not Graph's answer as a created rule. exportSingleRule checks
// the POST status alone, so a captive portal's HTML page is reported --
// through ExportRules' "Successfully exported local rules" -- as a rule
// Graph created, when no rule was created at all.
func TestExportRuleRejectsGarbage200(t *testing.T) {
	ft := &backendtest.FaultTransport{}
	c, _ := faultClient(t, ft, 5*time.Second)
	c.rep = report.Discard()
	c.config.Rules = []cfg_acc.Rule{{Label: "Inbox", Sender: "spam@example.com"}}
	ft.Next = routeGraph(
		graphRoute{route: "GET /messagerules", code: http.StatusOK, body: `{"value":[]}`},
		graphRoute{route: "POST /messagerules", code: http.StatusOK, body: "<html><body>Sign in to the hotel Wi-Fi</body></html>"},
	)
	if err := c.ExportRules(); err == nil {
		t.Fatal("ExportRules returned nil although Graph answered the rule creation with an HTML page; want an error")
	}
}
