package jmap

import (
	"strings"
	"testing"

	"git.sr.ht/~rockorager/go-jmap"
)

// TestExtractCreatedMailboxIDReportsMethodError: a Mailbox/set method-level error (serverFail) is not
// "the created mailbox's ID could not be retrieved" -- the server refused
// the create as a whole and created nothing. extractCreatedMailboxID, the
// one response loop in this package without a MethodError case, reports the
// generic retrieval failure instead of the server's own error, unlike every
// sibling handler (setOutcomeError, methodOutcomeError, submissionOutcome).
func TestExtractCreatedMailboxIDReportsMethodError(t *testing.T) {
	desc := "boom"
	resp := &jmap.Response{Responses: []*jmap.Invocation{
		{Name: "error", Args: &jmap.MethodError{Type: "serverFail", Description: &desc}},
	}}
	_, err := extractCreatedMailboxID(resp, "keep")
	if err == nil {
		t.Fatal("extractCreatedMailboxID returned nil after Mailbox/set answered serverFail")
	}
	if !strings.Contains(err.Error(), "serverFail") {
		t.Fatalf("extractCreatedMailboxID error = %v, want it to name the serverFail, not a generic ID-retrieval failure", err)
	}
}
