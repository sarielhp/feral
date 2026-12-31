package gmail

import (
	"net/http"
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/report"
)

func TestPoliticalAuditDoesNotAct(t *testing.T) {
	ft := &backendtest.FaultTransport{Match: func(r *http.Request) bool { return r.Method != http.MethodGet }}
	srv := faultService(t, ft, 0)
	config := backendtest.AuditConfig(t, "gmail", "m1", "m2")
	// Blacklisted by an earlier sweep: a sweep sees that Gmail blocks it.
	config.Rules = []rule{{Sender: "old@campaign.example", Label: "LearnSpam", Internal: true}}
	backendtest.AuditMustNotAct(t, config, func(act bool) error {
		return showPoliticalSpam(report.Discard(), srv, config, act)
	}, ft.Matched)
}
