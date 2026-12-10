package jmap

import (
	"strings"
	"testing"

	"git.sr.ht/~rockorager/go-jmap"
)

// TestImportedEmailIDReportsMethodError: an Email/import method-level error (serverFail)
// is not "import completed without assigned ID" -- the server refused the
// import as a whole. importedEmailID, the one response loop in this package
// without a MethodError case, skips the error invocation and reports the
// generic missing-ID failure instead of the server's own error, unlike
// every sibling handler (setOutcomeError, methodOutcomeError,
// submissionOutcome). UploadRawEmail and SendEmail surface that wrong
// failure to their callers.
func TestImportedEmailIDReportsMethodError(t *testing.T) {
	desc := "boom"
	resp := &jmap.Response{Responses: []*jmap.Invocation{
		{Name: "error", Args: &jmap.MethodError{Type: "serverFail", Description: &desc}},
	}}
	c := &client{}
	_, _, err := c.importedEmailID(resp, []byte("From: a@example.com\r\n\r\nbody\r\n"), "mb-archive")
	if err == nil {
		t.Fatal("importedEmailID returned nil after Email/import answered serverFail")
	}
	if !strings.Contains(err.Error(), "serverFail") {
		t.Fatalf("importedEmailID error = %v, want it to name the serverFail, not a generic missing-ID failure", err)
	}
}
