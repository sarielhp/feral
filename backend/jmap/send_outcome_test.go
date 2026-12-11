package jmap

import (
	"errors"
	"testing"

	"git.sr.ht/~rockorager/go-jmap/mail/emailsubmission"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/mailclient"
)

// TestSubmitEmail_FailureIsNeverSuccess: the submission is the step that
// sends. A method-level error on it used to return nil -- a message reported
// sent that never left -- and a 500 may follow a submission the server made,
// so it is marked mailclient.ErrSendOutcomeUnknown for the outbox to hold.
// A 503 says the server did nothing and is not marked.
func TestSubmitEmail_FailureIsNeverSuccess(t *testing.T) {
	noRetryDelay(t)
	rcpt := []*emailsubmission.Address{{Email: "b@example.com"}}
	cases := []struct {
		name      string
		submitErr string
		fault     backendtest.Fault
		wantErr   bool
		unknown   bool
	}{
		{"accepted", "", backendtest.FaultNone, false, false},
		{"method error", "serverFail", backendtest.FaultNone, true, false},
		{"answered 500", "", backendtest.FaultServerError, true, true},
		{"answered 503", "", backendtest.FaultUnavailable, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newFakeJMAP()
			server.submitError = tc.submitErr
			ft := &backendtest.FaultTransport{Fault: tc.fault, Match: callsMethod("EmailSubmission/set")}
			c := faultedClient(t, server, ft, clientTimeout(tc.fault))
			err := c.submitEmail("m1", "id-1", rcpt, "me@example.com")
			if (err != nil) != tc.wantErr {
				t.Fatalf("submitEmail = %v, want error %v", err, tc.wantErr)
			}
			if got := errors.Is(err, mailclient.ErrSendOutcomeUnknown); got != tc.unknown {
				t.Errorf("outcome unknown = %v, want %v (err %v)", got, tc.unknown, err)
			}
		})
	}
}
