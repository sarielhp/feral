package jmap

import (
	"errors"
	"testing"

	"github.com/sarielhp/feral/mailclient"

	"git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail/emailsubmission"
)

// TestSubmissionOutcomeRequiresCreatedSubmission: submissionOutcome is the check that a submission
// the server created is the only success -- every other create handler in
// this package (mailbox, draft, import) requires a Created entry. An
// EmailSubmission/set answer carrying a SetResponse with no Created and no
// NotCreated entry confirms nothing was submitted, yet it reads as sent:
// SendEmail then returns nil and an outbox flush removes the entry as
// delivered although the server created no submission.
func TestSubmissionOutcomeRequiresCreatedSubmission(t *testing.T) {
	resp := &jmap.Response{Responses: []*jmap.Invocation{
		{Name: "EmailSubmission/set", Args: &emailsubmission.SetResponse{Account: "acc-1"}},
	}}
	err := submissionOutcome(resp)
	if err == nil {
		t.Fatal("submissionOutcome = nil for a SetResponse with no Created entry; a submission the server did not create must be an error, not a sent message")
	}
	if !errors.Is(err, mailclient.ErrSendOutcomeUnknown) {
		t.Fatalf("submissionOutcome = %v; want it marked mailclient.ErrSendOutcomeUnknown, as submitEmail marks an ambiguous send", err)
	}
}
