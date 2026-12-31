package jmap

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
)

func TestPoliticalAuditDoesNotAct(t *testing.T) {
	changes := []string{"Email/set", "Email/import", "EmailSubmission/set", "Mailbox/set"}
	ft := &backendtest.FaultTransport{Match: func(r *http.Request) bool {
		return strings.HasPrefix(r.URL.Path, "/upload/") ||
			slices.ContainsFunc(changes, func(method string) bool { return callsMethod(method)(r) })
	}}
	c := faultedClient(t, newFakeJMAP(), ft, 0)
	c.mailboxID["Drafts"] = "mb-drafts"
	c.config = backendtest.AuditConfig(t, "jmap", "m1", "m2")
	backendtest.AuditMustNotAct(t, c.config, c.ShowPoliticalSpam, ft.Matched)
}
