package jmap

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
)

// TestCreateJMAPDraftEmailReportsMethodError: an Email/set method-level error (serverFail) on
// the draft create is not "failed to retrieve created draft email ID" --
// the server refused the create as a whole and created no draft.
// createJMAPDraftEmail, the one response loop in this package without a
// MethodError case, reports the generic retrieval failure instead of the
// server's own error, unlike every sibling handler (setOutcomeError,
// methodOutcomeError, submissionOutcome).
func TestCreateJMAPDraftEmailReportsMethodError(t *testing.T) {
	server := newFakeJMAP()
	server.methodError = "serverFail"
	c := faultedClient(t, server, &backendtest.FaultTransport{}, clientTimeout(backendtest.FaultNone))

	_, err := c.createJMAPDraftEmail("mb-drafts", "b@example.com", "subject", []byte("body"))
	if err == nil {
		t.Fatal("createJMAPDraftEmail returned nil after Email/set answered serverFail")
	}
	if !strings.Contains(err.Error(), "serverFail") {
		t.Fatalf("createJMAPDraftEmail error = %v, want it to name the serverFail, not a generic ID-retrieval failure", err)
	}
}
